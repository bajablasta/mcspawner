package store

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestPackPath(t *testing.T) {
	for _, ok := range []string{"config/a.json", "config/openloader/data/x.zip", "defaultconfigs/b.toml", "kubejs/world/x.js"} {
		if p, good := PackPath(ok); !good || p != filepath.FromSlash(ok) {
			t.Errorf("%s: %q", ok, p)
		}
	}
	for _, bad := range []string{"server.properties", "ops.json", "mcsm-mods.json", "world/level.dat", "World/level.dat", "world./level.dat", "world /x", "mods/a.jar",
		"../x/y", "config/../../x", "config/../ops.json", "./ops.json", "/etc/passwd", "C:/x/y", `config\..\ops.json`, "config//x", ".fabric/x", "config/a:b", "resourcepacks/x.zip", ""} {
		if p, good := PackPath(bad); good {
			t.Errorf("%s was allowed as %q", bad, p)
		}
	}
}

func TestPackSettingsKept(t *testing.T) {
	s := Store{Root: t.TempDir()}
	s.CreateWorld("P", "1.21.1")
	write := func(dir, name, text string) {
		os.MkdirAll(filepath.Join(dir, "config"), 0o755)
		if err := os.WriteFile(filepath.Join(dir, "config", name), []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	one, two, world := t.TempDir(), t.TempDir(), s.WorldDir("P")
	for name, text := range map[string]string{"untouched": "1", "mine": "1", "both": "1", "same": "1", "gone": "1"} {
		write(one, name, text)
	}
	if s.KnowsPackFiles("P", "pack") {
		t.Error("knew too early")
	}
	if err := s.AddPackFiles("P", "pack", one, nil); err != nil || !s.KnowsPackFiles("P", "pack") {
		t.Fatal(err)
	}
	for name, text := range map[string]string{"mine": "edited", "both": "edited", "same": "2", "own": "x"} {
		write(world, name, text)
	}
	os.Remove(filepath.Join(world, "config", "gone"))
	for name, text := range map[string]string{"untouched": "2", "mine": "1", "both": "2", "same": "2", "gone": "2", "own": "y", "new": "2"} {
		write(two, name, text)
	}
	mine, clash, err := s.ComparePackFiles("P", "pack", two)
	if err != nil || strings.Join(mine, " ") != "config/mine" || strings.Join(clash, " ") != "config/both config/own" {
		t.Fatal(mine, clash, err)
	}
	if err := s.AddPackFiles("P", "pack", two, append(mine, clash...)); err != nil {
		t.Fatal(err)
	}
	for name, want := range map[string]string{"untouched": "2", "mine": "edited", "both": "edited", "same": "2", "gone": "2", "own": "x", "new": "2"} {
		if b, _ := os.ReadFile(filepath.Join(world, "config", name)); string(b) != want {
			t.Errorf("%s: %q", name, b)
		}
	}
	// The next time, what was kept only matters if the modpack changes it again.
	if mine, clash, _ = s.ComparePackFiles("P", "pack", two); len(mine) != 3 || len(clash) != 0 {
		t.Error(mine, clash)
	}
}

func TestPackWorld(t *testing.T) {
	s := Store{Root: t.TempDir()}
	dir, err := s.PackDir()
	if err != nil {
		t.Fatal(err)
	}
	os.MkdirAll(filepath.Join(dir, "config"), 0o755)
	os.WriteFile(filepath.Join(dir, "config", "a.json"), []byte("new"), 0o644)
	mods := []Mod{{Project: "mon", Pack: &Pack{Project: "pack", Number: "1"}}}
	if err := s.CreatePackWorld(World{Name: "P", Version: "1.21.1", Fabric: "0.20.1"}, map[string]string{"max-players": "lots"}, mods, dir); err == nil {
		t.Error("took a bad setting")
	}
	if err := s.CreatePackWorld(World{Name: "P", Version: "1.21.1", Fabric: "0.20.1"}, nil, mods, dir); err != nil {
		t.Fatal(err)
	}
	if err := s.CreatePackWorld(World{Name: "P", Version: "1.21.1", Fabric: "0.20.1"}, nil, nil, dir); err == nil {
		t.Error("replaced a world")
	}
	got, _ := s.Mods("P")
	if len(got) != 1 || got[0].Pack == nil || got[0].Pack.Number != "1" {
		t.Errorf("%+v", got)
	}
	file := filepath.Join(s.WorldDir("P"), "config", "a.json")
	os.WriteFile(file, []byte("old"), 0o644)
	if err := s.AddPackFiles("P", "pack", dir, nil); err != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(file); string(b) != "new" {
		t.Errorf("%q", b)
	}
	if err := s.SetFabric("P", "0.21.0"); err != nil {
		t.Fatal(err)
	}
	if w, _ := s.World("P"); w.Fabric != "0.21.0" || w.Version != "1.21.1" {
		t.Errorf("%+v", w)
	}
	if err := s.Recover(); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(dir); err == nil {
		t.Error("left the unpacked modpack behind")
	}
}
