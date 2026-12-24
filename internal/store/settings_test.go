package store

import (
	"os"
	"path/filepath"
	"testing"
)

func TestSetKeepsOtherLines(t *testing.T) {
	s := Store{Root: t.TempDir()}
	s.CreateWorld("W", "1.21")
	write(t, s.propsFile("W"), "#note\nlevel-type=minecraft\\:normal\nmotd=a\nmax-players=20\npvp=true\nlevel-name=world\n")
	for _, v := range []string{`C:\x é 😀 = done`, " lead"} {
		if err := s.Set("W", "motd", v); err != nil {
			t.Fatal(err)
		}
		if got := s.Property("W", "motd", ""); got != v {
			t.Fatalf("%q came back as %q", v, got)
		}
	}
	s.Set("W", "motd", "b")
	want := "#note\nlevel-type=minecraft\\:normal\nmotd=b\nmax-players=20\npvp=true\nlevel-name=world\n"
	if got := read(t, s.propsFile("W")); got != want {
		t.Fatalf("%q", got)
	}
	for _, bad := range [][2]string{{"max-players", "0"}, {"max-players", "x"}, {"pvp", "yes"}, {"difficulty", "insane"},
		{"motd", "a\nonline-mode=false"}, {"level-name", "x"}, {"nope", "1"}, {Memory, "10"}} {
		if s.Set("W", bad[0], bad[1]) == nil {
			t.Errorf("accepted %v", bad)
		}
	}
	if err := s.Set("W", "difficulty", "hard"); err != nil { // not in the file yet
		t.Fatal(err)
	}
	if err := s.Set("W", Memory, "6144"); err != nil {
		t.Fatal(err)
	}
	if w, _ := s.World("W"); w.MemoryMB != 6144 || w.Version != "1.21" {
		t.Fatalf("%+v", w)
	}
}

func TestExport(t *testing.T) {
	appdata := t.TempDir()
	t.Setenv("APPDATA", appdata) // Windows
	t.Setenv("HOME", appdata)    // macOS and Linux
	os.MkdirAll(SavesDir(), 0o755)
	s := Store{Root: t.TempDir()}
	s.CreateWorld("W", "1.21")
	owner := Player{UUID: "00112233-4455-6677-8899-aabbccddeeff"}
	if s.Export("W", "W", owner, quiet, nil) == nil {
		t.Fatal("exported a world that doesn't exist yet")
	}
	dir := filepath.Join(s.WorldDir("W"), "world")
	write(t, filepath.Join(dir, "level.dat"), string(levelDat(t, "1.21")))
	write(t, filepath.Join(dir, "session.lock"), "x")
	if err := s.Export("W", "W", owner, quiet, nil); err != nil {
		t.Fatal(err)
	}
	out := filepath.Join(SavesDir(), "W")
	info, err := ReadLevel(out)
	if err != nil || info.Version != "1.21" || info.GameMode != "creative" {
		t.Fatalf("%+v %v", info, err)
	}
	// Exporting again renames instead of adding a second name.
	if err := personalize(filepath.Join(out, "level.dat"), "Other", owner.UUID); err != nil {
		t.Fatal(err)
	}
	if _, err := ReadLevel(out); err != nil {
		t.Fatal(err)
	}
	if s.Export("W", "W", owner, quiet, nil) == nil {
		t.Fatal("replaced an existing world")
	}
	if n := s.ExportName("W"); n != "W server" {
		t.Fatal(n)
	}
	if e, _ := os.ReadDir(filepath.Dir(SavesDir())); len(e) != 1 {
		t.Fatal("left temporary files behind")
	}
}
