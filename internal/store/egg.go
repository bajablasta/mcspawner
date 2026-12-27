package store

import (
	"bytes"
	"image"
	"image/color"
	"math"
	"math/rand/v2"
	"os"
)

// EggIcon stands for the block in an egg icon's label, and asks for an egg
// where a block is named.
const EggIcon = "egg"

// SetEggIcon gives a world a spotted egg in random colours as its icon. It's
// our own drawing, so it works without Minecraft.
func (s Store) SetEggIcon(name string) error {
	data, err := encode(Egg())
	if err != nil {
		return err
	}
	return s.writeIcon(name, mark(data, EggIcon, ""))
}

// Egg draws a spotted egg in random colours.
func Egg() image.Image {
	return drawEgg(rand.Float64()*360, rand.Float64(), rand.Float64())
}

// HasEggIcon reports whether a world's icon is an egg that SetEggIcon drew.
func (s Store) HasEggIcon(name string) bool {
	data, _ := os.ReadFile(s.iconFile(name))
	return bytes.Contains(data, []byte("tEXt"+iconMark+EggIcon+"\x00"))
}

// drawEgg draws a 16 pixel egg. The shell has the given hue, and the other two
// numbers, from 0 to 1, choose how far the spots and background are from it.
func drawEgg(hue, spotTurn, backTurn float64) image.Image {
	shell, shade := hsl(hue, .65, .78), hsl(hue, .5, .66)
	spots := hsl(hue+90+180*spotTurn, .6, .45)
	back := hsl(hue+180+60*backTurn, .35, .22)
	const size = 16
	egg := image.NewNRGBA(image.Rect(0, 0, size, size))
	for y := range size {
		t := float64(y-8) / 6.6
		for x := range size {
			c := back
			// Wider towards the bottom.
			if math.Abs(t) <= 1 && math.Abs(float64(x)-7.5) <= 5.4*math.Sqrt(1-t*t)*(1+.16*t) {
				if c = shell; x > 9 {
					c = shade
				}
			}
			egg.SetNRGBA(x, y, c)
		}
	}
	for _, p := range []image.Point{{6, 4}, {9, 6}, {5, 8}, {8, 10}, {10, 11}} {
		for _, d := range []image.Point{{0, 0}, {1, 0}, {0, 1}, {1, 1}} {
			egg.SetNRGBA(p.X+d.X, p.Y+d.Y, spots)
		}
	}
	icon, _ := enlarge(egg) // it can't fail for a square
	return icon
}

// hsl makes a colour from a hue in degrees, a saturation and a lightness.
func hsl(h, s, l float64) color.NRGBA {
	part := func(n float64) uint8 {
		k := math.Mod(n+h/30, 12)
		return uint8(math.Round(255 * (l - s*min(l, 1-l)*max(-1, min(k-3, 9-k, 1)))))
	}
	return color.NRGBA{part(0), part(8), part(4), 255}
}
