package fetch

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"net/url"
	"path"
	"path/filepath"
	"strings"

	"mcspawner/internal/store"
)

var fabricMeta = "https://meta.fabricmc.net/v2/versions" // changed by tests

// Fabric is what it takes to start a server with mods.
type Fabric struct {
	Main string
	Args []string // for Java
	Libs []string // full paths
}

// FabricGames lists the Minecraft versions Fabric supports.
func FabricGames(ctx context.Context) (map[string]bool, error) {
	var list []struct{ Version string }
	if err := getJSON(ctx, fabricMeta+"/game", &list); err != nil {
		return nil, err
	}
	out := map[string]bool{}
	for _, v := range list {
		out[v.Version] = true
	}
	return out, nil
}

// LatestFabric finds the newest stable Fabric for a Minecraft version.
func LatestFabric(ctx context.Context, game string) (string, error) {
	var list []struct {
		Loader struct {
			Version string
			Stable  bool
		}
	}
	games, err := FabricGames(ctx)
	if err != nil {
		return "", err
	}
	if !games[game] {
		return "", fmt.Errorf("Fabric doesn't support Minecraft %s", game)
	}
	if err := getJSON(ctx, fabricMeta+"/loader/"+url.PathEscape(game), &list); err != nil {
		return "", err
	}
	for _, v := range list {
		if v.Loader.Stable {
			return v.Loader.Version, nil
		}
	}
	return "", fmt.Errorf("Fabric doesn't have a stable version for Minecraft %s yet", game)
}

type fabricInfo struct {
	MainClass string
	Arguments struct{ JVM []string }
	Libraries []struct{ Name, URL, SHA256 string }
}

// EnsureFabric downloads whatever a Fabric version still needs. Like Ensure, it
// needs the version's lock, and works offline once everything is on disk.
func EnsureFabric(ctx context.Context, s store.Store, game, loader string, report Progress) (Fabric, error) {
	var f Fabric
	infoPath := filepath.Join(s.FabricDir(), game+"-"+loader+".json")
	var info fabricInfo
	if store.ReadJSON(infoPath, &info) != nil {
		report("Looking up Fabric " + loader)
		u := fabricMeta + "/loader/" + url.PathEscape(game) + "/" + url.PathEscape(loader) + "/server/json"
		if err := getJSON(ctx, u, &info); err != nil {
			return f, err
		}
		if info.MainClass == "" || len(info.Libraries) == 0 {
			return f, errors.New("unexpected reply from Fabric")
		}
		for i, l := range info.Libraries {
			p, err := mavenPath(l.Name)
			if err != nil {
				return f, err
			}
			if l.SHA256 == "" { // Fabric's own files don't say here
				if info.Libraries[i].SHA256, err = getChecksum(ctx, strings.TrimSuffix(l.URL, "/")+"/"+p+".sha256"); err != nil {
					return f, err
				}
			}
		}
		if err := store.WriteJSON(infoPath, info); err != nil {
			return f, err
		}
	}
	f.Main = info.MainClass
	for _, a := range info.Arguments.JVM {
		if strings.HasPrefix(a, "-XX:") || strings.HasPrefix(a, "-D") {
			f.Args = append(f.Args, a)
		}
	}
	for _, l := range info.Libraries {
		p, err := mavenPath(l.Name)
		if err != nil {
			return f, err
		}
		dest := filepath.Join(s.FabricDir(), "libraries", filepath.FromSlash(p))
		if err := shared(ctx, dest, report, func() error {
			return download(ctx, strings.TrimSuffix(l.URL, "/")+"/"+p, dest, sha256.New(), l.SHA256, "Downloading Fabric "+loader, report)
		}); err != nil {
			return f, err
		}
		f.Libs = append(f.Libs, dest)
	}
	return f, nil
}

// shared downloads a file that several worlds may want at the same time.
func shared(ctx context.Context, dest string, report Progress, get func() error) error {
	if exists(dest) {
		return nil
	}
	unlock, err := lock(ctx, "file "+dest, func() { report("Waiting for another world's download") })
	if err != nil {
		return err
	}
	defer unlock()
	if exists(dest) {
		return nil
	}
	return get()
}

// mavenPath turns "org.ow2.asm:asm:9.10.1" into where that file is kept.
func mavenPath(name string) (string, error) {
	p := strings.Split(name, ":")
	if len(p) != 3 {
		return "", fmt.Errorf("unexpected Fabric file %q", name)
	}
	out := path.Join(strings.ReplaceAll(p[0], ".", "/"), p[1], p[2], p[1]+"-"+p[2]+".jar")
	if !filepath.IsLocal(filepath.FromSlash(out)) || strings.ContainsAny(name, "/\\;") {
		return "", fmt.Errorf("unsafe Fabric file %q", name)
	}
	return out, nil
}

func getChecksum(ctx context.Context, u string) (string, error) {
	res, err := get(ctx, u)
	if err != nil {
		return "", err
	}
	defer res.Body.Close()
	b, err := io.ReadAll(io.LimitReader(res.Body, 200))
	if err != nil {
		return "", err
	}
	if sum := strings.TrimSpace(string(b)); len(sum) == 64 {
		return sum, nil
	}
	return "", errors.New("Fabric didn't give a checksum")
}
