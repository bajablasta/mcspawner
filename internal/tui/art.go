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

// PrintArt writes a picture to the terminal, in as many colours as it has.
func PrintArt(img image.Image) error {
	_, err := lipgloss.Println(strings.Join(drawArt(img), "\n"))
	return err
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

// withArt puts the selected world's picture under its status, with their right
// edges in line. Where that would cover text, the text moves down instead, and a
// window too small for that goes without.
func (m *model) withArt(body, keys string) string {
	var art []string
	if len(m.worlds) > 0 {
		art = m.art[m.worlds[m.selected].Name]
	}
	left := m.inner() - artSize // where the picture starts
	if art == nil || left < 0 {
		return body + keys
	}
	const top = 2 // below the name and the line of detail
	lines := strings.Split(body, "\n")
	// A little more room above the list of worlds.
	if at := slices.Index(lines, dim.Render("Worlds")); at >= 0 {
		lines = slices.Insert(lines, at, "")
	}
	last := len(lines) - 1 // the empty line that the keys go on
	covers := slices.ContainsFunc(lines[top:min(last, top+len(art))], func(l string) bool {
		return lipgloss.Width(l) > left-2
	})
	if covers {
		if m.height < len(lines)+len(art)+lipgloss.Height(keys) {
			return body + keys
		}
		lines = slices.Insert(lines, top, make([]string, len(art)+1)...)
	}
	for len(lines) < top+len(art)+2 {
		lines = append(lines, "")
	}
	for i, row := range art {
		l := lines[top+i]
		lines[top+i] = l + strings.Repeat(" ", left-lipgloss.Width(l)) + row
	}
	return strings.Join(lines, "\n") + keys
}
