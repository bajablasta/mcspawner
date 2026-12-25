package store

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestFabricWorld(t *testing.T) {
	s := Store{Root: t.TempDir()}
	if err := s.CreateWorldWith(World{Name: "W", Version: "26.4-snapshot-6", Fabric: "0.20.1"}, nil); err != nil {
		t.Fatal(err)
	}
	if err := s.Set("W", Memory, "6144"); err != nil { // rewrites the file
		t.Fatal(err)
	}
	w, err := s.World("W")
	if err != nil || w.Version != "26.4-snapshot-6" || w.Fabric != "0.20.1" || w.MemoryMB != 6144 {
		t.Fatalf("%+v, %v", w, err)
	}
	raw, _ := os.ReadFile(s.worldFile("W"))
	if !strings.Contains(string(raw), `"fabric-loader-0.20.1-26.4-snapshot-6"`) {
		t.Errorf("an older build would open it without mods: %s", raw)
	}
	s.CreateWorld("Plain", "26.4.1")
	if w, _ := s.World("Plain"); w.Fabric != "" || w.Version != "26.4.1" {
		t.Errorf("%+v", w)
	}
}

func TestMods(t *testing.T) {
	s := Store{Root: t.TempDir()}
	s.CreateWorldWith(World{Name: "W", Version: "1.21.1", Fabric: "0.20.1"}, nil)
	sum := strings.Repeat("ab", 64)
	mods := []Mod{{Project: "a", File: "a.jar", SHA512: sum}, {Project: "b", File: "b.jar", SHA512: sum, Off: true}}
	if err := s.SaveMods("W", mods); err != nil {
		t.Fatal(err)
	}
	if got, err := s.Mods("W"); err != nil || len(got) != 2 || !got[1].Off {
		t.Errorf("%+v, %v", got, err)
	}
	list, err := s.WriteModList("W", mods)
	raw, _ := os.ReadFile(filepath.Join(s.WorldDir("W"), list))
	if err != nil || string(raw) != s.ModFile(mods[0])+"\n" {
		t.Errorf("%q, %v", raw, err)
	}
	for _, m := range []Mod{{File: "../a.jar", SHA512: sum}, {File: `x\a.jar`, SHA512: sum}, {File: "a.exe", SHA512: sum}, {File: "a.jar", SHA512: "../.."}, {File: "a.jar\nb.jar", SHA512: sum}, {File: "", SHA512: sum}} {
		if m.Check() == nil {
			t.Errorf("allowed %+v", m)
		}
	}
	if err := mods[0].Check(); err != nil {
		t.Error(err)
	}
}

func TestPlayedSinceModBackup(t *testing.T) {
	s := Store{Root: t.TempDir()}
	s.CreateWorldWith(World{Name: "W", Version: "1.21.1", Fabric: "0.20.1"}, nil)
	check := func(want bool) {
		t.Helper()
		if got, err := s.PlayedSinceModBackup("W"); err != nil || got != want {
			t.Errorf("got %v, %v", got, err)
		}
	}
	check(false) // never started
	level := filepath.Join(s.WorldDir("W"), "world", "level.dat")
	os.MkdirAll(filepath.Dir(level), 0o755)
	os.WriteFile(level, nil, 0o644)
	old := time.Now().Add(-time.Hour)
	os.Chtimes(level, old, old)
	check(true)
	os.MkdirAll(filepath.Join(s.WorldDir("W"), fabricCache), 0o755)
	os.WriteFile(filepath.Join(s.WorldDir("W"), fabricCache, "big.jar"), make([]byte, 100), 0o644)
	b, err := s.Backup("W", BeforeMods, func(int) {}, nil)
	if err != nil {
		t.Fatal(err)
	}
	check(false)
	dest := t.TempDir()
	unpack(filepath.Join(s.BackupDir("W"), b.File), dest, func(int) {})
	if _, err := os.Stat(filepath.Join(dest, fabricCache)); err == nil {
		t.Error("backed up Fabric's own cache")
	}
	later := time.Now().Add(time.Hour)
	os.Chtimes(level, later, later)
	check(true)
}
