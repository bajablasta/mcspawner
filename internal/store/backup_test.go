package store

import (
	"bytes"
	"compress/gzip"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func quiet(int) {}

// levelDat builds a small level.dat in the layout used before 26.x.
func levelDat(t *testing.T, version string) []byte {
	t.Helper()
	var b bytes.Buffer
	str := func(s string) { b.Write([]byte{0, byte(len(s))}); b.WriteString(s) }
	tag := func(id byte, name string) { b.WriteByte(id); str(name) }
	tag(10, "")
	tag(10, "Data")
	tag(3, "GameType")
	b.Write([]byte{0, 0, 0, 1})
	tag(1, "Difficulty")
	b.WriteByte(3)
	tag(11, "ints")
	b.Write([]byte{0, 0, 0, 1, 9, 9, 9, 9})
	tag(10, "Version")
	tag(8, "Name")
	str(version)
	b.Write([]byte{0, 0, 0})
	var out bytes.Buffer
	gz := gzip.NewWriter(&out)
	gz.Write(b.Bytes())
	gz.Close()
	return out.Bytes()
}

func write(t *testing.T, path, text string) {
	t.Helper()
	os.MkdirAll(filepath.Dir(path), 0o755)
	if err := os.WriteFile(path, []byte(text), 0o644); err != nil {
		t.Fatal(err)
	}
}

func read(t *testing.T, path string) string {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func TestImport(t *testing.T) {
	s, src := Store{Root: t.TempDir()}, t.TempDir()
	write(t, filepath.Join(src, "level.dat"), string(levelDat(t, "1.21")))
	write(t, filepath.Join(src, "region", "r.0.0.mca"), "chunks")
	write(t, filepath.Join(src, "session.lock"), "x")

	unlock, err := lockSave(src)
	if err != nil {
		t.Fatal(err)
	}
	if s.Import(src, "W", "1.21", quiet) == nil {
		t.Fatal("imported a world that is open elsewhere")
	}
	unlock()
	if err := s.Import(src, "W", "1.21", quiet); err != nil {
		t.Fatal(err)
	}
	if read(t, filepath.Join(s.WorldDir("W"), "world", "region", "r.0.0.mca")) != "chunks" {
		t.Fatal("not copied")
	}
	if g, d := s.Property("W", "gamemode", ""), s.Property("W", "difficulty", ""); g != "creative" || d != "hard" {
		t.Fatalf("gamemode %q, difficulty %q", g, d)
	}
	if s.Import(src, "w", "1.21", quiet) == nil {
		t.Fatal("overwrote an existing world")
	}
}

func TestBackupAndRestore(t *testing.T) {
	s := Store{Root: t.TempDir()}
	s.CreateWorld("W", "1.21")
	f := filepath.Join(s.WorldDir("W"), "world", "data")
	write(t, f, "one")
	write(t, filepath.Join(s.WorldDir("W"), "logs", "latest.log"), "log")
	b, err := s.Backup("W", Manual, quiet, nil)
	if err != nil {
		t.Fatal(err)
	}
	write(t, f, "two")
	write(t, filepath.Join(s.WorldDir("W"), "world", "extra"), "new")
	if err := s.Restore("W", b.File, quiet); err != nil {
		t.Fatal(err)
	}
	if read(t, f) != "one" {
		t.Fatal("not restored")
	}
	if _, err := os.Stat(filepath.Join(s.WorldDir("W"), "world", "extra")); err == nil {
		t.Fatal("newer file survived the restore")
	}
	list, _ := s.Backups("W")
	if len(list) != 2 {
		t.Fatalf("%d backups", len(list))
	}
	for _, x := range list {
		if x.Kind == BeforeRestore {
			if err := s.Restore("W", x.File, quiet); err != nil {
				t.Fatal(err)
			}
		}
	}
	if read(t, f) != "two" {
		t.Fatal("couldn't undo the restore")
	}
}

func TestBadBackupChangesNothing(t *testing.T) {
	s := Store{Root: t.TempDir()}
	s.CreateWorld("W", "1.21")
	f := filepath.Join(s.WorldDir("W"), "world", "data")
	write(t, f, "keep")
	write(t, filepath.Join(s.BackupDir("W"), "2026-01-01_00-00-00_manual.zip"), "not a zip")
	for _, file := range []string{"2026-01-01_00-00-00_manual.zip", "missing.zip", `..\x.zip`} {
		if s.Restore("W", file, quiet) == nil {
			t.Fatalf("%s restored", file)
		}
	}
	if read(t, f) != "keep" {
		t.Fatal("world changed")
	}
}

func TestPruneKeepsNewestAndNamed(t *testing.T) {
	s := Store{Root: t.TempDir()}
	start := time.Date(2026, 1, 1, 0, 0, 0, 0, time.Local)
	var first string
	for i := range 13 {
		n := start.AddDate(0, 0, i).Format(stampLayout) + "_manual.zip"
		if i == 0 {
			first = n
		}
		write(t, filepath.Join(s.BackupDir("W"), n), "z")
	}
	if err := s.Prune("W", first); err != nil {
		t.Fatal(err)
	}
	list, _ := s.Backups("W")
	if len(list) != KeepBackups+1 || list[len(list)-1].File != first {
		t.Fatalf("%d left", len(list))
	}
}

func TestRecover(t *testing.T) {
	s := Store{Root: t.TempDir()}
	write(t, filepath.Join(s.staging("old", "Lost"), "data"), "mine")
	write(t, filepath.Join(s.staging("import", "Half"), "data"), "x")
	if err := s.Recover(); err != nil {
		t.Fatal(err)
	}
	if read(t, filepath.Join(s.WorldDir("Lost"), "data")) != "mine" {
		t.Fatal("world not recovered")
	}
	if _, err := os.Stat(s.staging("import", "Half")); err == nil {
		t.Fatal("leftover import kept")
	}
}
