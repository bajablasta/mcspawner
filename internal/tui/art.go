package tui

import (
	"image"
	"image/color"
	"slices"
	"strings"

	"charm.land/lipgloss/v2"
)

// artSize is the picture's width in characters, and twice its height. It's the
// size of a block's texture.
const artSize = 16

// drawArt turns a world's picture into text. Each character is two pixels, one
// above the other.
func drawArt(img image.Image) []string {
	b := img.Bounds()
	// pixel is nil where the picture is see-through.
	pixel := func(x, y int) color.Color {
		c := img.At(b.Min.X+x*b.Dx()/artSize, b.Min.Y+y*b.Dy()/artSize)
		if _, _, _, a := c.RGBA(); a < 0x8000 {
			return nil
		}
		return c
	}
	var lines []string
	for y := 0; y < artSize; y += 2 {
		var line strings.Builder
		for x := range artSize {
			top, bottom := pixel(x, y), pixel(x, y+1)
			switch {
			case top == nil && bottom == nil:
				line.WriteString(" ")
			case top == nil:
				line.WriteString(lipgloss.NewStyle().Foreground(bottom).Render("▄"))
			case bottom == nil:
				line.WriteString(lipgloss.NewStyle().Foreground(top).Render("▀"))
			default:
				line.WriteString(lipgloss.NewStyle().Foreground(top).Background(bottom).Render("▀"))
			}
		}
		lines = append(lines, line.String())
	}
	return lines
}

// loadArt draws the worlds' pictures ahead, since drawing the screen happens
// all the time and shouldn't read files.
func (m *model) loadArt() {
	m.art = map[string][]string{}
	for _, w := range m.worlds {
		if img := m.store.IconImage(w.Name); img != nil {
			m.art[w.Name] = drawArt(img)
		}
	}
}

// withArt puts the selected world's picture beside the home screen if there's
// room, or else above the keys. A window too small for either goes without.
func (m *model) withArt(body, keys string) string {
	var art []string
	if len(m.worlds) > 0 {
		art = m.art[m.worlds[m.selected].Name]
	}
	lines := strings.Split(body, "\n")
	left := m.inner() + 2
	switch {
	case art == nil:
	case m.width-2 >= left+artSize:
		for len(lines) < len(art) {
			lines = append(lines, "")
		}
		for i, row := range art {
			lines[i] += strings.Repeat(" ", max(2, left-lipgloss.Width(lines[i]))) + row
		}
		return strings.Join(lines, "\n") + keys
	case m.width-2 >= artSize && m.height >= len(lines)+len(art)+lipgloss.Height(keys):
		lines = slices.Insert(lines, len(lines)-1, append(slices.Clone(art), "")...)
	}
	return strings.Join(lines, "\n") + keys
}
