package fetch

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"mcspawner/internal/store"
)

// fakeModrinth answers with a few mods that need, or clash with, each other.
func fakeModrinth(t *testing.T) {
	sum := strings.Repeat("0", 128)
	version := func(project, id, kind, date string, deps ...map[string]any) map[string]any {
		return map[string]any{"id": id, "project_id": project, "version_number": strings.TrimPrefix(id, project+"-"), "version_type": kind, "date_published": date + "T00:00:00Z",
			"loaders": []string{"fabric"}, "game_versions": []string{"1.21.1"}, "dependencies": deps,
			"files": []any{map[string]any{"filename": "sources.jar", "hashes": map[string]string{"sha512": sum}}, map[string]any{"filename": id + ".jar", "primary": true, "size": 5, "hashes": map[string]string{"sha512": sum}}}}
	}
	dep := func(project, kind string) map[string]any {
		return map[string]any{"project_id": project, "dependency_type": kind}
	}
	old := version("api", "api-old", "release", "2019-01-01")
	old["game_versions"] = []string{"1.14"}
	versions := map[string][]any{
		"mon": {version("mon", "mon-3b", "beta", "2026-03-01"), version("mon", "mon-1", "release", "2026-01-01"),
			version("mon", "mon-2", "release", "2026-02-01", dep("lib", "required"), dep("map", "optional"), map[string]any{"file_name": "extra\x1b[31m.jar", "dependency_type": "required"})},
		"lib":   {version("lib", "lib-1", "release", "2026-01-01", map[string]any{"version_id": "api-old", "dependency_type": "required"}, dep("mon", "required"))},
		"api":   {version("api", "api-1", "release", "2026-01-01")},
		"clash": {version("clash", "clash-1", "release", "2026-01-01", dep("mon", "incompatible"))},
		"none":  {},
	}
	mux := http.NewServeMux()
	reply := func(w http.ResponseWriter, v any) { json.NewEncoder(w).Encode(v) }
	mux.HandleFunc("/project/{id}", func(w http.ResponseWriter, r *http.Request) {
		if id := r.PathValue("id"); versions[id] != nil {
			reply(w, map[string]any{"id": id, "title": strings.ToUpper(id), "client_side": "required", "server_side": "required"})
			return
		}
		http.NotFound(w, r)
	})
	mux.HandleFunc("/project/{id}/version", func(w http.ResponseWriter, r *http.Request) { reply(w, versions[r.PathValue("id")]) })
	mux.HandleFunc("/version/{id}", func(w http.ResponseWriter, r *http.Request) { reply(w, old) })
	mux.HandleFunc("/search", func(w http.ResponseWriter, r *http.Request) {
		h := func(id, server string, versions, categories []string) map[string]any {
			return map[string]any{"project_id": id, "title": id + "\x1b[2J", "server_side": server, "versions": versions, "categories": categories}
		}
		game, fabric := []string{"1.21.1"}, []string{"fabric"}
		if strings.Contains(r.FormValue("facets"), "categories:fabric") {
			hits := []any{h("yes", "required", game, fabric), h("either", "optional", game, fabric), h("unsaid", "unknown", game, fabric), h("game", "unsupported", game, fabric)}
			if r.FormValue("offset") != "0" {
				hits = []any{h("last", "required", game, fabric)}
			}
			reply(w, map[string]any{"total_hits": 5, "hits": hits})
			return
		}
		reply(w, map[string]any{"total_hits": 3, "hits": []any{h("yes", "required", game, fabric), h("forge", "required", game, []string{"forge"}), h("ancient", "required", []string{"1.12"}, fabric)}})
	})
	srv := httptest.NewServer(mux)
	was := modrinth
	modrinth = srv.URL
	t.Cleanup(func() { srv.Close(); modrinth = was })
}

func TestSearchLeavesNothingOut(t *testing.T) {
	fakeModrinth(t)
	f, err := SearchMods(context.Background(), "x", "1.21.1", 0)
	if err != nil {
		t.Fatal(err)
	}
	if len(f.Mods) != 3 || f.Mods[2].ID != "unsaid" || len(f.Players) != 1 || f.Players[0].ID != "game" || f.Next != 4 || f.Total != 5 {
		t.Errorf("%+v", f)
	}
	if len(f.Others) != 2 || f.Others[0].Why != "not made for Fabric" || f.Others[1].Why != "not made for 1.21.1" {
		t.Errorf("%+v", f.Others)
	}
	if f.Mods[0].Title != "yes [2J" {
		t.Errorf("kept a control character: %q", f.Mods[0].Title)
	}
	f, err = SearchMods(context.Background(), "x", "1.21.1", f.Next)
	if err != nil || len(f.Mods) != 1 || f.Next != 0 || f.Others != nil {
		t.Errorf("second page: %+v, %v", f, err)
	}
}

func TestPlanMod(t *testing.T) {
	fakeModrinth(t)
	ctx := context.Background()
	plan := func(project, version string, have ...store.Mod) (Plan, string) {
		p, err := PlanMod(ctx, have, project, version, "1.21.1")
		if err != nil {
			return p, err.Error()
		}
		return p, ""
	}
	ids := func(mods []store.Mod) (out string) {
		for _, m := range mods {
			out += m.Version + " "
		}
		return out
	}
	p, err := plan("mon", "")
	if err != "" || p.Mod.Version != "mon-2" || p.Mod.File != "mon-2.jar" || p.Mod.Auto {
		t.Errorf("newest release: %+v, %s", p.Mod, err)
	}
	// lib asks for a version of api that's for another Minecraft, and for mon itself.
	if ids(p.Extra) != "lib-1 api-1 " || !p.Extra[0].Auto || len(p.Missing) != 1 || strings.Contains(p.Missing[0], "\x1b") {
		t.Errorf("needs: %s, %q", ids(p.Extra), p.Missing)
	}
	if p, _ := plan("mon", "", store.Mod{Project: "lib", Version: "lib-0"}); len(p.Extra) != 0 {
		t.Errorf("replaced one that's already there: %s", ids(p.Extra))
	}
	if p, _ := plan("mon", "", store.Mod{Project: "lib", Version: "lib-0", Off: true}); ids(p.Extra) != "lib-0 " || p.Extra[0].Off {
		t.Errorf("didn't turn it on: %+v", p.Extra)
	}
	// api was only given by version, so its name has to be found out for lib to keep it.
	if len(p.Extra) != 2 || strings.Join(p.Extra[0].Needs, " ") != "mon api" {
		t.Errorf("%+v", p.Extra)
	}
	lib := store.Mod{Project: "lib", Version: "lib-0", Needs: []string{"deep", "lib"}}
	if p, _ := plan("mon", "", lib, store.Mod{Project: "deep", Version: "deep-0", Off: true}); ids(p.Extra) != "deep-0 " {
		t.Errorf("left what lib needs off: %s", ids(p.Extra))
	}
	if p, _ := plan("mon", "1"); p.Mod.Version != "mon-1" || len(p.Extra) != 0 {
		t.Errorf("chosen version: %+v", p.Mod)
	}
	for _, c := range []struct{ project, version, want string }{
		{"mon", "9", "no version 9"}, {"none", "", "no version for Fabric on Minecraft 1.21.1"}, {"nope", "", "no mod called"},
	} {
		if _, err := plan(c.project, c.version); !strings.Contains(err, c.want) {
			t.Errorf("%s: %s", c.project, err)
		}
	}
	mon := store.Mod{Project: "mon", Title: "MON"}
	if _, err := plan("clash", "", mon); err != "CLASH doesn't work together with MON" {
		t.Error(err)
	}
	if _, err := plan("mon", "1", store.Mod{Project: "clash", Title: "CLASH", Breaks: []string{"mon"}}); !strings.Contains(err, "doesn't work together") {
		t.Error("the other way round:", err)
	}
	mon.Off = true
	if _, err := plan("clash", "", mon); err != "" {
		t.Error("clashed with one that's off:", err)
	}
}

func TestMavenPath(t *testing.T) {
	if p, err := mavenPath("org.ow2.asm:asm:9.10.1"); err != nil || p != "org/ow2/asm/asm/9.10.1/asm-9.10.1.jar" {
		t.Error(p, err)
	}
	for _, bad := range []string{"a:b", "a:..:..", "a:../../b:1", `a:b\c:1`, "a:b;c:1"} {
		if p, err := mavenPath(bad); err == nil {
			t.Errorf("%s gave %s", bad, p)
		}
	}
}

// The explanation is extra, so it mustn't cost the results.
func TestSearchWithoutOthers(t *testing.T) {
	fakeModrinth(t)
	real := modrinth
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !strings.Contains(r.FormValue("facets"), "categories:fabric") {
			http.Error(w, "busy", http.StatusServiceUnavailable)
			return
		}
		http.Redirect(w, r, real+r.URL.String(), http.StatusFound)
	}))
	defer srv.Close()
	modrinth = srv.URL
	if f, err := SearchMods(context.Background(), "x", "1.21.1", 0); err != nil || len(f.Mods) != 3 || len(f.Others) != 0 {
		t.Fatalf("%+v %v", f, err)
	}
}
