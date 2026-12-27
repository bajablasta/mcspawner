package store

import (
	"bytes"
	"errors"
	"image"
	"image/color"
	_ "image/gif"
	_ "image/jpeg"
	"io"
	"os"
	"path/filepath"
)

// The largest pictures that are read, so that a huge one can't use up the
// memory that the servers need. 50 million pixels is more than phones take.
const (
	maxSide   = 10000
	maxPixels = 50_000_000
)

// SetCustomIcon gives a world a picture of the user's as its icon. The middle
// square of it is scaled to the size Minecraft wants.
func (s Store) SetCustomIcon(name, path string) error {
	f, err := os.Open(path)
	if errors.Is(err, os.ErrNotExist) {
		return errors.New("there's no file at " + path)
	} else if err != nil {
		return err
	}
	defer f.Close()
	unreadable := errors.New(filepath.Base(path) + " isn't a PNG, JPEG or GIF picture that can be read")
	size, _, err := image.DecodeConfig(f)
	if err != nil {
		return unreadable
	}
	if size.Width > maxSide || size.Height > maxSide || size.Width*size.Height > maxPixels {
		return errors.New(filepath.Base(path) + " is too big to use, so make it smaller first")
	}
	if _, err := f.Seek(0, 0); err != nil {
		return err
	}
	file, err := io.ReadAll(f)
	if err != nil {
		return err
	}
	picture, _, err := image.Decode(bytes.NewReader(file))
	if err != nil {
		return unreadable
	}
	// Turning the middle square gives the middle square of the turned picture.
	data, err := encode(turn(fit(picture), orientation(file)))
	if err != nil {
		return err
	}
	return s.writeIcon(name, data)
}

// fit scales the middle square of a picture to an icon. Each pixel is the
// average of the part it stands for, so a photo stays smooth and a small
// drawing stays sharp.
func fit(picture image.Image) *image.NRGBA {
	b := picture.Bounds()
	side := min(b.Dx(), b.Dy())
	left, top := b.Min.X+(b.Dx()-side)/2, b.Min.Y+(b.Dy()-side)/2
	icon := image.NewNRGBA(image.Rect(0, 0, iconSize, iconSize))
	// span is the source pixels under one of the icon's, at least one.
	span := func(i int) (int, int) {
		from := i * side / iconSize
		return from, max(from+1, (i+1)*side/iconSize)
	}
	for y := range iconSize {
		y0, y1 := span(y)
		for x := range iconSize {
			x0, x1 := span(x)
			var r, g, b, a uint64
			for sy := y0; sy < y1; sy++ {
				for sx := x0; sx < x1; sx++ {
					pr, pg, pb, pa := picture.At(left+sx, top+sy).RGBA()
					r, g, b, a = r+uint64(pr), g+uint64(pg), b+uint64(pb), a+uint64(pa)
				}
			}
			n := uint64((x1 - x0) * (y1 - y0))
			icon.Set(x, y, color.RGBA64{uint16(r / n), uint16(g / n), uint16(b / n), uint16(a / n)})
		}
	}
	return icon
}
