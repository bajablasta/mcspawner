package fetch

import (
	"archive/zip"
	"bytes"
	"context"
	"crypto/sha512"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"mcspawner/internal/store"
)

func sum512(s string) string {
	h := sha512.Sum512([]byte(s))
	return hex.EncodeToString(h[:])
}

// fakePack serves one modpack. Modrinth knows every mod whose content is its
// project's name, and which of those need another.
func fakePack(t *testing.T, index map[string]any, files map[string]string) store.Store {
	var b bytes.Buffer
	zw := zip.NewWriter(&b)
	text, _ := json.Marshal(index)
	for name, body := range files {
		w, _ := zw.Create(name)
		w.Write([]byte(body))
	}
	w, _ := zw.Create("modrinth.index.json")
	w.Write(text)
	zw.Close()

	server := map[string]string{"mon": "required", "api": "unsupported", "sodium": "unsupported", "forgot": "unsupported", "inside": "optional", "insideclient": "unsupported"}
	reply := func(w http.ResponseWriter, v any) { json.NewEncoder(w).Encode(v) }
	mux := http.NewServeMux()
	srv := httptest.NewServer(mux)
	mux.HandleFunc("/project/pack", func(w http.ResponseWriter, r *http.Request) {
		reply(w, map[string]any{"id": "pack", "title": "Pack"})
	})
	mux.HandleFunc("/project/pack/version", func(w http.ResponseWriter, r *http.Request) {
		reply(w, []any{map[string]any{"id": "v1", "project_id": "pack", "version_number": "1.0", "version_type": "release", "game_versions": []string{"1.21.1"}, "loaders": []string{"fabric"},
			"files": []any{map[string]any{"filename": "Pack 1.0.mrpack", "primary": true, "url": srv.URL + "/pack.mrpack", "hashes": map[string]string{"sha512": sum512(b.String())}}}}})
	})
	mux.HandleFunc("/pack.mrpack", func(w http.ResponseWriter, r *http.Request) { w.Write(b.Bytes()) })
	mux.HandleFunc("POST /version_files", func(w http.ResponseWriter, r *http.Request) {
		var q struct{ Hashes []string }
		json.NewDecoder(r.Body).Decode(&q)
		out := map[string]any{}
		for id := range server {
			for _, h := range q.Hashes {
				if h == sum512(id) {
					v := map[string]any{"id": id + "-1", "project_id": id, "version_number": "1", "files": []any{map[string]any{"url": "https://cdn.modrinth.com/" + id, "hashes": map[string]string{"sha512": h}}}}
					if id == "mon" {
						v["dependencies"] = []any{map[string]any{"project_id": "api", "dependency_type": "required"}}
					}
					out[h] = v
				}
			}
		}
		reply(w, out)
	})
	mux.HandleFunc("/projects", func(w http.ResponseWriter, r *http.Request) {
		var ids []string
		json.Unmarshal([]byte(r.FormValue("ids")), &ids)
		var out []any
		for _, id := range ids {
			out = append(out, map[string]any{"id": id, "title": strings.ToUpper(id), "server_side": server[id]})
		}
		reply(w, out)
	})
	was := modrinth
	modrinth = srv.URL
	t.Cleanup(func() { srv.Close(); modrinth = was })
	return store.Store{Root: t.TempDir()}
}

func packIndexOf(files ...any) map[string]any {
	return map[string]any{"game": "minecraft", "files": files, "dependencies": map[string]string{"minecraft": "1.21.1", "fabric-loader": "0.20.1"}}
}

func packed(path, content, server string) map[string]any {
	return map[string]any{"path": path, "hashes": map[string]string{"sha512": sum512(content)}, "downloads": []string{"https://cdn.modrinth.com/x"}, "fileSize": 5, "env": map[string]string{"server": server, "client": "required"}}
}

func TestOpenPack(t *testing.T) {
	s := fakePack(t, packIndexOf(
		packed("mods/mon.jar", "mon", "required"),
		packed("mods/api.jar", "api", "required"), // Modrinth says no, but mon needs it
		packed("mods/sodium.jar", "sodium", "unsupported"),
		packed("mods/forgot.jar", "forgot", "required"), // not marked, but Modrinth knows
		packed("mods/other.jar", "somewhere else", "required"),
		packed("shaderpacks/x.zip", "x", "required"),
		packed("config/a.json", "replaced", "required"), // would fail if it was downloaded
		packed("mods/homemade.jar", "original", "required"),
	), map[string]string{
		"overrides/config/a.json":          "both",
		"server-overrides/config/a.json":   "server",
		"client-overrides/config/b.json":   "client",
		"overrides/server.properties":      "white-list=false",
		"overrides/world/level.dat":        "x",
		"overrides/config/../../../up.txt": "x",
		"overrides/mods/inside.jar":        "inside",
		"overrides/mods/insideclient.jar":  "insideclient",
		"overrides/mods/homemade.jar":      "homemade",
	})
	p, err := OpenPack(context.Background(), s, "pack", "1.0", "1.21.1", func(string) {})
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, m := range p.Mods {
		got = append(got, m.Title)
		if m.Pack == nil || m.Pack.Version != "v1" || m.Check() != nil {
			t.Errorf("%+v", m)
		}
		if _, err := os.Stat(s.ModFile(m)); (err == nil) != (m.File == "inside.jar" || m.File == "homemade.jar") {
			t.Errorf("%s: %v", m.File, err)
		}
		if (m.URL == "") != (m.File == "homemade.jar") {
			t.Errorf("%s comes from %q", m.File, m.URL)
		}
	}
	if strings.Join(got, " ") != "API homemade INSIDE MON other" || p.Players != 3 {
		t.Errorf("%v, left out %d", got, p.Players)
	}
	var files []string
	filepath.WalkDir(p.Files, func(path string, d os.DirEntry, err error) error {
		if !d.IsDir() {
			files = append(files, d.Name())
		}
		return nil
	})
	if b, _ := os.ReadFile(filepath.Join(p.Files, "config", "a.json")); len(files) != 1 || string(b) != "server" {
		t.Errorf("%v, %q", files, b)
	}
	p.Close()
	if left, _ := os.ReadDir(s.WorldsDir()); len(left) != 0 {
		t.Errorf("left %v", left)
	}
}

func TestBadPacks(t *testing.T) {
	elsewhere := packed("mods/a.jar", "a", "required")
	elsewhere["downloads"] = []string{"https://example.com/a.jar", "http://cdn.modrinth.com/a.jar"}
	quilt := packIndexOf(packed("mods/mon.jar", "mon", "required"))
	quilt["dependencies"] = map[string]string{"minecraft": "1.21.1", "quilt-loader": "1"}
	sneaky := packIndexOf(packed("mods/mon.jar", "mon", "required"))
	sneaky["dependencies"] = map[string]string{"minecraft": "1.21.1", "fabric-loader": "../../x"}
	old := packIndexOf(packed("mods/mon.jar", "mon", "required"))
	old["dependencies"] = map[string]string{"minecraft": "1.20.1", "fabric-loader": "0.20.1"}
	bad := packed("mods/a.jar", "a", "required")
	bad["hashes"] = map[string]string{"sha512": "short"}
	for want, index := range map[string]map[string]any{
		"somewhere modpacks aren't allowed": packIndexOf(elsewhere),
		"isn't made for Fabric":             quilt,
		"isn't made for  Fabric":            sneaky,
		"is for Minecraft 1.20.1":           old,
		"unusable file":                     packIndexOf(bad),
		"only has mods for players":         packIndexOf(packed("mods/sodium.jar", "sodium", "unsupported")),
		"has no mods":                       packIndexOf(),
	} {
		s := fakePack(t, index, nil)
		_, err := OpenPack(context.Background(), s, "pack", "", "1.21.1", func(string) {})
		if err == nil || !strings.Contains(err.Error(), strings.ReplaceAll(want, "  ", " ")) {
			t.Errorf("wanted %q: %v", want, err)
		}
		if left, _ := os.ReadDir(s.WorldsDir()); len(left) != 0 {
			t.Errorf("%s: left %v", want, left)
		}
	}
}

func TestNewerPack(t *testing.T) {
	fakeModrinth(t) // mon has 3b (beta), 2, then 1
	for have, want := range map[string]string{"mon-1": "mon-2", "mon-2": "", "mon-3b": "", "gone": ""} {
		v, ok, err := NewerPack(context.Background(), "mon", have, "1.21.1")
		if err != nil || v.ID != want || ok != (want != "") {
			t.Errorf("%s: %q %v", have, v.ID, err)
		}
	}
}

func TestNewerLoader(t *testing.T) {
	for _, c := range []struct {
		a, b string
		want bool
	}{{"0.20.1", "0.19.9", true}, {"0.9.1", "0.20.1", false}, {"0.20.1", "0.20.1", false}, {"0.20", "0.20.1", false}, {"0.14.10+build.1", "0.14.9", true}} {
		if NewerLoader(c.a, c.b) != c.want {
			t.Error(c)
		}
	}
}

func TestAtLeast(t *testing.T) {
	for rule, want := range map[string]string{`">=0.16.5"`: "0.16.5", `"*"`: "", `"~0.15"`: "0.15", `[">=0.17", ">=0.16.1"]`: "0.16.1", `[">=0.17", "*"]`: "", `">=0.16.0 <1"`: "0.16.0", "": ""} {
		if got := atLeast(json.RawMessage(rule)); got != want {
			t.Errorf("%s: %q", rule, got)
		}
	}
	s := store.Store{Root: t.TempDir()}
	jar := jarOf(`{"id":"a","depends":{"fabricloader":">=0.17"}}`)
	m := store.Mod{File: "a.jar", SHA512: sum512(jar)}
	file := filepath.Join(t.TempDir(), "a.jar")
	os.WriteFile(file, []byte(jar), 0o644)
	s.KeepMod(m, file)
	if got := NeedsLoader(s, []store.Mod{m}); got != "0.17" {
		t.Error(got)
	}
}

func jarOf(info string, inside ...string) string {
	var b bytes.Buffer
	zw := zip.NewWriter(&b)
	w, _ := zw.Create("fabric.mod.json")
	w.Write([]byte(info))
	for i, jar := range inside {
		w, _ := zw.Create("in" + string(rune('0'+i)) + ".jar")
		w.Write([]byte(jar))
	}
	zw.Close()
	return b.String()
}

// A modpack's marks can be wrong, so what its mods need has to win.
func TestPackMarksWrong(t *testing.T) {
	main := jarOf("{\"id\":\"main\",\"description\":\"two\nlines\",\"depends\":{\"minecraft\":\"*\",\"lib\":\"*\",\"nowhere\":\"*\",\"inner\":\"*\"}}")
	lib := jarOf(`{"id":"other","provides":["lib"],"depends":{"deep":">=1"},"jars":[{"file":"in0.jar"}]}`, jarOf(`{"id":"inner"}`))
	deep, screen, extra := jarOf(`{"id":"deep"}`), jarOf(`{"id":"screen","environment":"client"}`), jarOf(`{"id":"extra"}`)
	p := &Pack{Ref: store.Pack{Project: "pack"}, Players: 4, dir: t.TempDir()}
	s := store.Store{Root: t.TempDir()}
	add := func(name, body string) packMod {
		file := filepath.Join(p.dir, name)
		os.WriteFile(file, []byte(body), 0o644)
		return packMod{file: file, mod: store.Mod{Project: name, Title: name, File: name + ".jar", SHA512: sum512(body)}}
	}
	m := add("main", main)
	if err := s.KeepMod(m.mod, m.file); err != nil {
		t.Fatal(err)
	}
	p.Mods = []store.Mod{m.mod}
	for name, body := range map[string]string{"client": screen, "needs client": jarOf(`{"id":"menu","depends":{"screen":"*"}}`), "needs menu": jarOf(`{"id":"sub","depends":{"menu":"*"}}`)} {
		m := add(name, body)
		if err := s.KeepMod(m.mod, m.file); err != nil {
			t.Fatal(err)
		}
		p.Mods = append(p.Mods, m.mod)
	}
	gone := packMod{mod: store.Mod{Project: "gone", Title: "gone", URL: "http://127.0.0.1:1/gone.jar"}} // mustn't stop the rest
	p.Players++
	p.left = []packMod{gone, add("deep", deep), add("extra", extra), add("lib", lib), add("another", jarOf(`{"id":"more","environment":"client"}`))}
	if err := p.Fetch(context.Background(), s, func(string) {}); err != nil {
		t.Fatal(err)
	}
	got := ""
	for _, m := range p.Mods {
		got += m.Title + " "
		if _, err := os.Stat(s.ModFile(m)); err != nil {
			t.Error(err)
		}
	}
	if got != "deep lib main " || p.Players != 6 {
		t.Errorf("%s, left out %d", got, p.Players)
	}
}
