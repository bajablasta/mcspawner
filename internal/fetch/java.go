package fetch

import (
	"archive/tar"
	"archive/zip"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"os"
	"path"
	"path/filepath"
	"runtime"
	"strings"

	"mcspawner/internal/store"
)

type javaPackage struct{ Checksum, Link string }

// ensureJava keeps one copy per version, inside the app's own folder. It never
// touches a Java that's installed on the computer.
func ensureJava(ctx context.Context, s store.Store, major int, report Progress) (string, error) {
	dir := s.JavaDir(major)
	if exe := findJava(dir); exe != "" {
		return exe, nil
	}
	unlock, err := lock(ctx, fmt.Sprintf("java %d", major), func() { report(fmt.Sprintf("Waiting for Java %d", major)) })
	if err != nil {
		return "", err
	}
	defer unlock()
	if exe := findJava(dir); exe != "" {
		return exe, nil // another world got it meanwhile
	}
	pkg, err := findPackage(ctx, major)
	if err != nil {
		return "", err
	}
	archive := dir + path.Ext(pkg.Link) // .zip, or .gz for .tar.gz
	if err := download(ctx, pkg.Link, archive, sha256.New(), pkg.Checksum, fmt.Sprintf("Downloading Java %d", major), report); err != nil {
		return "", err
	}
	defer os.Remove(archive)
	report(fmt.Sprintf("Unpacking Java %d", major))
	tmp := dir + ".tmp"
	if err := os.RemoveAll(tmp); err != nil {
		return "", err
	}
	unpack := untar
	if strings.HasSuffix(archive, ".zip") {
		unpack = unzip
	}
	if err := unpack(archive, tmp); err != nil {
		return "", err
	}
	if err := os.RemoveAll(dir); err != nil { // an incomplete one would be in the way
		return "", err
	}
	if err := store.Rename(tmp, dir); err != nil {
		return "", err
	}
	if exe := findJava(dir); exe != "" {
		return exe, nil
	}
	return "", errors.New("the Java download didn't contain Java")
}

func findJava(dir string) string {
	for _, p := range []string{"bin/java.exe", "bin/java", "Contents/Home/bin/java"} {
		if p := filepath.Join(dir, filepath.FromSlash(p)); exists(p) {
			return p
		}
	}
	return ""
}

// findPackage prefers an exact match. Failing that, macOS and Windows can run
// Intel builds on ARM, and a slightly newer Java stands in for one that's no
// longer published, as with the Java 16 that Minecraft 1.17 asks for.
func findPackage(ctx context.Context, major int) (javaPackage, error) {
	system, arches, err := javaPlatform(runtime.GOOS, runtime.GOARCH)
	if err != nil {
		return javaPackage{}, err
	}
	majors := []int{major}
	if major == 16 {
		majors = append(majors, 17)
	}
	for _, v := range majors {
		for _, arch := range arches {
			var assets []struct {
				Binary struct{ Package javaPackage }
			}
			u := fmt.Sprintf("https://api.adoptium.net/v3/assets/latest/%d/hotspot?architecture=%s&image_type=jre&os=%s&vendor=eclipse", v, arch, system)
			if err := getJSON(ctx, u, &assets); err != nil && !errors.Is(err, errNotFound) {
				return javaPackage{}, err
			}
			if len(assets) > 0 {
				return assets[0].Binary.Package, nil
			}
		}
	}
	return javaPackage{}, fmt.Errorf("Java %d isn't available for this computer", major)
}

func javaPlatform(goos, goarch string) (system string, arches []string, err error) {
	system = map[string]string{"windows": "windows", "darwin": "mac", "linux": "linux"}[goos]
	arch := map[string]string{"amd64": "x64", "arm64": "aarch64"}[goarch]
	if system == "" || arch == "" {
		return "", nil, fmt.Errorf("%s on %s isn't supported", goos, goarch)
	}
	arches = []string{arch}
	if arch == "aarch64" && system != "linux" {
		arches = append(arches, "x64")
	}
	return system, arches, nil
}

// inside drops the archive's single top-level folder and refuses paths that
// would land outside the destination. It returns "" for entries to skip.
func inside(name string) (string, error) {
	_, rel, _ := strings.Cut(strings.TrimPrefix(name, "./"), "/")
	if rel = strings.TrimSuffix(rel, "/"); rel == "" {
		return "", nil
	}
	if !filepath.IsLocal(filepath.FromSlash(rel)) {
		return "", fmt.Errorf("unsafe path in archive: %s", name)
	}
	return rel, nil
}

func unzip(archive, dest string) error {
	r, err := zip.OpenReader(archive)
	if err != nil {
		return err
	}
	defer r.Close()
	for _, f := range r.File {
		rel, err := inside(f.Name)
		if err != nil {
			return err
		}
		if rel == "" || f.FileInfo().IsDir() {
			continue
		}
		in, err := f.Open()
		if err != nil {
			return err
		}
		err = writeFile(filepath.Join(dest, filepath.FromSlash(rel)), in, 0o755)
		in.Close()
		if err != nil {
			return err
		}
	}
	return nil
}

func untar(archive, dest string) error {
	f, err := os.Open(archive)
	if err != nil {
		return err
	}
	defer f.Close()
	gz, err := gzip.NewReader(f)
	if err != nil {
		return err
	}
	links := map[string]string{}
	for tr := tar.NewReader(gz); ; {
		h, err := tr.Next()
		if err == io.EOF {
			break
		}
		if err != nil {
			return err
		}
		rel, err := inside(h.Name)
		if err != nil {
			return err
		}
		if rel == "" {
			continue
		}
		switch h.Typeflag {
		case tar.TypeReg:
			if err := writeFile(filepath.Join(dest, filepath.FromSlash(rel)), tr, os.FileMode(h.Mode)&0o755|0o600); err != nil {
				return err
			}
		case tar.TypeSymlink:
			if path.IsAbs(h.Linkname) || !filepath.IsLocal(filepath.FromSlash(path.Join(path.Dir(rel), h.Linkname))) {
				return fmt.Errorf("unsafe link in archive: %s", h.Name)
			}
			links[rel] = h.Linkname
		}
	}
	// Links come last, so that no file can be written through one.
	for rel, target := range links {
		p := filepath.Join(dest, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			return err
		}
		if err := os.Symlink(target, p); err != nil {
			return err
		}
	}
	return nil
}

func writeFile(p string, r io.Reader, mode os.FileMode) error {
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		return err
	}
	out, err := os.OpenFile(p, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, mode)
	if err != nil {
		return err
	}
	_, err = io.Copy(out, r)
	return errors.Join(err, out.Close())
}
