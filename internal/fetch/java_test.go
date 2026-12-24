package fetch

import (
	"archive/tar"
	"compress/gzip"
	"os"
	"path/filepath"
	"runtime"
	"testing"
)

func tarball(t *testing.T, entries ...tar.Header) string {
	t.Helper()
	p := filepath.Join(t.TempDir(), "a.gz")
	f, _ := os.Create(p)
	gz := gzip.NewWriter(f)
	tw := tar.NewWriter(gz)
	for _, h := range entries {
		if h.Typeflag == tar.TypeReg {
			h.Size, h.Mode = 1, 0o755
		}
		if err := tw.WriteHeader(&h); err != nil {
			t.Fatal(err)
		}
		if h.Typeflag == tar.TypeReg {
			tw.Write([]byte("x"))
		}
	}
	tw.Close()
	gz.Close()
	f.Close()
	return p
}

func TestUntar(t *testing.T) {
	entries := []tar.Header{
		{Name: "jdk-25-jre/", Typeflag: tar.TypeDir},
		{Name: "jdk-25-jre/Contents/Home/bin/java", Typeflag: tar.TypeReg},
	}
	if runtime.GOOS != "windows" { // creating links needs extra rights there
		entries = append(entries, tar.Header{Name: "jdk-25-jre/Contents/MacOS/lib", Typeflag: tar.TypeSymlink, Linkname: "../Home/bin/java"})
	}
	dest := filepath.Join(t.TempDir(), "25")
	if err := untar(tarball(t, entries...), dest); err != nil {
		t.Fatal(err)
	}
	exe := findJava(dest)
	st, err := os.Stat(exe)
	if err != nil || runtime.GOOS != "windows" && st.Mode()&0o100 == 0 {
		t.Fatalf("%q %v", exe, err)
	}
}

func TestUntarRefusesEscapes(t *testing.T) {
	for _, h := range []tar.Header{
		{Name: "top/../../evil", Typeflag: tar.TypeReg},
		{Name: "top/link", Typeflag: tar.TypeSymlink, Linkname: "/etc/passwd"},
		{Name: "top/a/link", Typeflag: tar.TypeSymlink, Linkname: "../../../x"},
	} {
		if untar(tarball(t, h), filepath.Join(t.TempDir(), "d")) == nil {
			t.Errorf("accepted %s -> %s", h.Name, h.Linkname)
		}
	}
}

func TestJavaPlatform(t *testing.T) {
	for _, c := range [][3]string{{"windows", "amd64", "x64"}, {"darwin", "arm64", "aarch64"}, {"linux", "arm64", "aarch64"}} {
		if _, arches, err := javaPlatform(c[0], c[1]); err != nil || arches[0] != c[2] {
			t.Errorf("%v: %v %v", c, arches, err)
		}
	}
	if _, _, err := javaPlatform("plan9", "amd64"); err == nil {
		t.Error("accepted plan9")
	}
}
