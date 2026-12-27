package store

import (
	"archive/zip"
	"image"
	"image/color"
	"image/draw"
	"image/png"
	"math/rand/v2"
	"strings"
)

// facePixel is how many of an icon's pixels one of a face's takes up. At four,
// mcspawner's own smaller drawing of the icon shows every one of them.
const facePixel = 4

// facePart is a rectangle of a mob's texture, and where it goes on the face.
type facePart struct {
	texture string // under textures/entity, without ".png"
	from    image.Rectangle
	x, y    int
}

type mobFace struct {
	name  string
	parts []facePart // the first is the head itself
}

func part(texture string, sx, sy, w, h, x, y int) facePart {
	return facePart{texture, image.Rect(sx, sy, sx+w, sy+h), x, y}
}

// head is a face that's the front of an ordinary 8 pixel head.
func head(name, texture string) mobFace {
	return mobFace{name, []facePart{part(texture, 8, 8, 8, 8, 0, 0)}}
}

var mobFaces = []mobFace{
	head("blaze", "blaze/blaze"),
	head("creeper", "creeper/creeper"),
	head("drowned", "zombie/drowned"),
	head("husk", "zombie/husk"),
	head("skeleton", "skeleton/skeleton"),
	head("stray", "skeleton/stray"),
	head("wither_skeleton", "skeleton/wither_skeleton"),
	head("zombie", "zombie/zombie"),
	{"enderman", []facePart{part("enderman/enderman", 8, 8, 8, 8, 0, 0), part("enderman/enderman_eyes", 8, 8, 8, 8, 0, 0)}},
	{"spider", []facePart{part("spider/spider", 40, 12, 8, 8, 0, 0), part("spider/spider_eyes", 40, 12, 8, 8, 0, 0)}},
	{"pig", []facePart{part("pig/pig_temperate", 8, 8, 8, 8, 0, 0), part("pig/pig_temperate", 17, 17, 4, 3, 2, 4)}},
	{"cow", []facePart{part("cow/cow_temperate", 6, 6, 8, 8, 0, 0)}},
	{"sheep", []facePart{part("sheep/sheep", 8, 8, 6, 6, 0, 0)}},
	{"chicken", []facePart{part("chicken/chicken_temperate", 3, 3, 4, 6, 0, 0), part("chicken/chicken_temperate", 16, 2, 4, 2, 0, 2)}},
	{"wolf", []facePart{part("wolf/wolf", 4, 4, 6, 6, 0, 0), part("wolf/wolf", 4, 14, 3, 3, 1, 3)}},
	{"piglin", []facePart{part("piglin/piglin", 8, 8, 10, 8, 0, 0), part("piglin/piglin", 32, 2, 4, 4, 3, 4)}},
	{"villager", []facePart{part("villager/villager", 8, 8, 8, 10, 0, 0), part("villager/villager", 26, 2, 2, 4, 3, 7)}},
}

// drawFace puts a mob's face in the middle of an icon. It reports
// false and draws nothing if the game file doesn't have the mob.
func drawFace(icon draw.Image, z *zip.ReadCloser, face mobFace) bool {
	textures := make([]image.Image, len(face.parts))
	for i, p := range face.parts {
		f, err := z.Open("assets/minecraft/textures/entity/" + p.texture + ".png")
		if err != nil {
			// Before mobs had variants, the file was named for the mob alone.
			f, err = z.Open("assets/minecraft/textures/entity/" + strings.TrimSuffix(p.texture, "_temperate") + ".png")
		}
		if err != nil {
			return false
		}
		textures[i], err = png.Decode(f)
		f.Close()
		if err != nil || !p.from.In(textures[i].Bounds()) {
			return false
		}
	}
	var size image.Point
	for _, p := range face.parts {
		size.X, size.Y = max(size.X, p.x+p.from.Dx()), max(size.Y, p.y+p.from.Dy())
	}
	// The corner stays on the grid that facePixel makes.
	middle := func(n int) int { return (iconSize - n*facePixel) / 2 / facePixel * facePixel }
	corner := image.Pt(middle(size.X), middle(size.Y))
	area := func(p facePart) image.Rectangle {
		at := corner.Add(image.Pt(p.x, p.y).Mul(facePixel))
		return image.Rectangle{at, at.Add(p.from.Size().Mul(facePixel))}
	}
	for i, p := range face.parts {
		r := area(p)
		for y := r.Min.Y; y < r.Max.Y; y++ {
			for x := r.Min.X; x < r.Max.X; x++ {
				c := color.NRGBAModel.Convert(textures[i].At(p.from.Min.X+(x-r.Min.X)/facePixel, p.from.Min.Y+(y-r.Min.Y)/facePixel)).(color.NRGBA)
				if c.A >= 128 {
					c.A = 255
					icon.Set(x, y, c)
				}
			}
		}
	}
	return true
}

// addFace draws the wanted mob's face, or a random one if that's "" or not
// there, and returns whose it drew.
func addFace(icon draw.Image, z *zip.ReadCloser, want string) string {
	for _, f := range mobFaces {
		if f.name == want && drawFace(icon, z, f) {
			return f.name
		}
	}
	for _, i := range rand.Perm(len(mobFaces)) {
		if drawFace(icon, z, mobFaces[i]) {
			return mobFaces[i].name
		}
	}
	return ""
}
