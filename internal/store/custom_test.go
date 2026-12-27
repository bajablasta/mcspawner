package store

import (
	"bytes"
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

func TestOrientation(t *testing.T) {
	var picture bytes.Buffer
	if err := jpeg.Encode(&picture, image.NewNRGBA(image.Rect(0, 0, 8, 8)), nil); err != nil {
		t.Fatal(err)
	}
	plain := picture.Bytes()
	// An Exif segment with one tag, the orientation, set to 6.
	exif := []byte("\xff\xe1\x00\x22Exif\x00\x00MM\x00\x2a\x00\x00\x00\x08\x00\x01\x01\x12\x00\x03\x00\x00\x00\x01\x00\x06\x00\x00\x00\x00\x00\x00")
	turned := append(append(append([]byte{}, plain[:2]...), exif...), plain[2:]...)
	if orientation(plain) != 1 || orientation(turned) != 6 {
		t.Fatal("read", orientation(plain), orientation(turned))
	}
	for end := range turned {
		orientation(turned[:end]) // a cut-off file mustn't crash it
	}

	// Stored on its side, the left edge belongs at the top.
	img := image.NewNRGBA(image.Rect(0, 0, 4, 4))
	red := color.NRGBA{255, 0, 0, 255}
	for y := range 4 {
		img.SetNRGBA(0, y, red)
	}
	for x := range 4 {
		if turn(img, 6).NRGBAAt(x, 0) != red {
			t.Fatal("not turned clockwise")
		}
	}
}
