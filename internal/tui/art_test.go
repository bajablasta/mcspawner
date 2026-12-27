package tui

import (
	"image"
	"image/color"
	"slices"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
)

func TestArt(t *testing.T) {
	img := image.NewNRGBA(image.Rect(0, 0, 64, 64))
	for y := range 64 {
		for x := range 32 { // the right half is see-through
			img.Set(x, y, color.NRGBA{255, 0, 0, 255})
		}
	}
	art := drawArt(img)
	if len(art) != 8 || lipgloss.Width(art[0]) != 16 || strings.Count(art[0], "▀") != 8 {
		t.Fatalf("%q", art)
	}

	m := phone(t)
	m.art = map[string][]string{"Shaolin": art}
	for _, size := range []tea.WindowSizeMsg{{Width: 100, Height: 24}, {Width: 40, Height: 60}, {Width: 36, Height: 12}} {
		m.Update(size)
		view := m.View().Content
		if got, want := strings.Contains(view, "▀"), size.Height > 12; got != want {
			t.Errorf("%v: picture shown: %v", size, got)
		}
		lines := strings.Split(view, "\n")
		if size.Height > 12 {
			// Under the status, and ending in the same column.
			first := slices.IndexFunc(lines, func(l string) bool { return strings.Contains(l, "▀") })
			if first != 2 || lipgloss.Width(lines[first]) != lipgloss.Width(lines[0]) {
				t.Errorf("%v: picture at line %d:\n%s", size, first, view)
			}
		}
		for _, l := range lines {
			if lipgloss.Width(l) > size.Width {
				t.Errorf("%v: too wide: %q", size, l)
			}
		}
		if !strings.Contains(view, "quit") {
			t.Errorf("%v: lost the keys", size)
		}
	}
}
