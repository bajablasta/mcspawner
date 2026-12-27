package store

import (
	"image"
	"image/color"
	"image/jpeg"
	"os"
	"path/filepath"
	"testing"
)

func TestCustomIcon(t *testing.T) {
	s := Store{Root: t.TempDir()}
	if err := s.CreateWorld("A", "1.21"); err != nil {
		t.Fatal(err)
	}
	// A wide picture: red in the middle, with blue sides to be cut off.
	wide := image.NewNRGBA(image.Rect(0, 0, 600, 200))
	for y := range 200 {
		for x := range 600 {
			c := color.NRGBA{0, 0, 255, 255}
			if x >= 200 && x < 400 {
				c = color.NRGBA{255, 0, 0, 255}
			}
			wide.Set(x, y, c)
		}
	}
	path := filepath.Join(t.TempDir(), "my picture.jpg")
	f, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	err = jpeg.Encode(f, wide, nil)
	f.Close()
	if err != nil {
		t.Fatal(err)
	}
	if err := s.SetCustomIcon("A", path); err != nil {
		t.Fatal(err)
	}
	img := s.IconImage("A")
	if img == nil || s.HasEggIcon("A") || s.IconBlock("A") != "" {
		t.Fatal("not a custom icon")
	}
	for _, x := range []int{2, 61} {
		if r, _, b, _ := img.At(x, 32).RGBA(); r < 0xc000 || b > 0x4000 {
			t.Fatal("not the middle square:", img.At(x, 32))
		}
	}

	text := filepath.Join(t.TempDir(), "notes.png")
	os.WriteFile(text, []byte("hello"), 0o644)
	for _, bad := range []string{text, text + ".missing"} {
		if s.SetCustomIcon("A", bad) == nil {
			t.Error("accepted", bad)
		}
	}
}
