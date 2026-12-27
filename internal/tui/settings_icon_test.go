package tui

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
)

func TestIconChoices(t *testing.T) {
	// Where the launcher is looked for, on each system.
	home := t.TempDir()
	for _, v := range []string{"APPDATA", "HOME", "USERPROFILE"} {
		t.Setenv(v, home)
	}
	m := modded(t)
	m.Update(tea.WindowSizeMsg{Width: 100, Height: 200})
	labels := func() string {
		var out []string
		for _, it := range m.list.items {
			out = append(out, it.label)
		}
		return strings.Join(out, "|")
	}

	m.settings("Mon")
	if got := labels(); !strings.Contains(got, "|Icon|") {
		t.Errorf("settings: %s", got)
	}
	m.icon("Mon", "1.21.1")
	if got := labels(); got != "Random egg|Custom icon" {
		t.Errorf("choices without Minecraft: %s", got)
	}

	// Any game file will do, under each system's launcher folder.
	for _, dir := range []string{".minecraft", "Library/Application Support/minecraft"} {
		versions := filepath.Join(home, dir, "versions", "1.21.1")
		if err := os.MkdirAll(versions, 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(versions, "1.21.1.jar"), nil, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	m.icon("Mon", "1.21.1")
	if got := labels(); got != "Random egg|Mob and block|Custom icon" {
		t.Errorf("choices with Minecraft: %s", got)
	}
	m.iconMobBlock("Mon", "1.21.1")
	if got := labels(); got != "Random|Block|Mob" {
		t.Errorf("mob and block: %s", got)
	}
}

func TestPicturePath(t *testing.T) {
	want := filepath.Join(t.TempDir(), "my picture.png")
	for _, typed := range []string{want, " \"" + want + "\" ", "'" + want + "'"} {
		if got := picturePath(typed); got != want {
			t.Errorf("%q: %q", typed, got)
		}
	}
	if picturePath("  ") != "" || !filepath.IsAbs(picturePath("a.png")) || !filepath.IsAbs(picturePath("~/a.png")) {
		t.Error("empty or relative paths")
	}
}

func TestUnshell(t *testing.T) {
	for typed, want := range map[string]string{
		`/a/photo\ \(1\).png`:   "/a/photo (1).png",
		`'/a/Sam'\''s cat.png'`: "/a/Sam's cat.png",
		`/a/fish\&chips.png`:    "/a/fish&chips.png",
		`"/a/two words.png"`:    "/a/two words.png",
	} {
		if got := unshell(typed); got != want {
			t.Errorf("%s: %s", typed, got)
		}
	}
}
