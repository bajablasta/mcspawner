package store

import (
	"bytes"
	"image"
	"image/color"
	"math"
	"math/rand/v2"
	"os"
	"slices"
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

// Egg draws an egg with random colours and spots.
func Egg() image.Image {
	return drawEgg(rand.Float64()*360, rand.Float64(), rand.Float64())
}

// HasEggIcon reports whether a world's icon is an egg that SetEggIcon drew.
func (s Store) HasEggIcon(name string) bool {
	data, _ := os.ReadFile(s.iconFile(name))
	return bytes.Contains(data, []byte("tEXt"+iconMark+EggIcon+"\x00"))
}

// drawEgg draws a 16 pixel egg with spots in random places. The shell has the
// given hue, and the other two numbers, from 0 to 1, choose how far the spots
// and background are from it.
func drawEgg(hue, spotTurn, backTurn float64) image.Image {
	shell, shade := hsl(hue, .65, .78), hsl(hue, .5, .66)
	spotHue := hue + 90 + 180*spotTurn
	spots, spotShade := hsl(spotHue, .6, .45), hsl(spotHue, .55, .35)
	back := hsl(hue+180+60*backTurn, .35, .22)
	const size = 16
	egg := image.NewNRGBA(image.Rect(0, 0, size, size))
	for y := range size {
		for x := range size {
			c := back
			if inEgg(x, y) {
				if c = shell; x > shadowFrom {
					c = shade
				}
			}
			egg.SetNRGBA(x, y, c)
		}
	}
	for _, p := range eggSpots() {
		for _, d := range spotPixels {
			x, c := p.X+d.X, spots
			if x > shadowFrom {
				c = spotShade
			}
			egg.SetNRGBA(x, p.Y+d.Y, c)
		}
	}
	icon, _ := enlarge(egg) // it can't fail for a square
	return icon
}

// inEgg reports whether a pixel is part of the egg, which is wider towards the
// bottom. Each row has one more pixel on the left than a rounded shape would.
func inEgg(x, y int) bool {
	t := float64(y-8) / 6.6
	inShape := func(x int) bool {
		return math.Abs(t) <= 1 && math.Abs(float64(x)-7.5) <= 5.4*math.Sqrt(1-t*t)*(1+.16*t)
	}
	return inShape(x) || inShape(x+1)
}

// shadowFrom is the last column of the egg that is in the light.
const shadowFrom = 9

// spotPixels are the pixels of a spot, from its top left one.
var spotPixels = []image.Point{{0, 0}, {1, 0}, {0, 1}, {1, 1}}

// eggSpots chooses up to five places for spots, wholly on the egg and with a
// gap between them.
func eggSpots() []image.Point {
	var places []image.Point
	for y := range 15 {
		for x := range 15 {
			if !slices.ContainsFunc(spotPixels, func(d image.Point) bool { return !inEgg(x+d.X, y+d.Y) }) {
				places = append(places, image.Pt(x, y))
			}
		}
	}
	rand.Shuffle(len(places), func(i, j int) { places[i], places[j] = places[j], places[i] })
	var spots []image.Point
	for _, p := range places {
		near := func(q image.Point) bool { return max(p.X-q.X, q.X-p.X) < 3 && max(p.Y-q.Y, q.Y-p.Y) < 3 }
		if len(spots) < 5 && !slices.ContainsFunc(spots, near) {
			spots = append(spots, p)
		}
	}
	return spots
}

// hsl makes a colour from a hue in degrees, a saturation and a lightness.
func hsl(h, s, l float64) color.NRGBA {
	part := func(n float64) uint8 {
		k := math.Mod(n+h/30, 12)
		return uint8(math.Round(255 * (l - s*min(l, 1-l)*max(-1, min(k-3, 9-k, 1)))))
	}
	return color.NRGBA{part(0), part(8), part(4), 255}
}
