package store

import (
	"archive/zip"
	"bytes"
	"errors"
	"image"
	"image/color"
	"image/png"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func must(b []byte, _ error) []byte { return b }

// gameFile makes a jar with a texture for each block, red on the left.
func gameFile(t *testing.T, blocks ...string) string {
	path := filepath.Join(t.TempDir(), "game.jar")
	f, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	z := zip.NewWriter(f)
	for _, b := range blocks {
		img := image.NewNRGBA(image.Rect(0, 0, 16, 48)) // animated
		for y := range 16 {
			for x := range 8 {
				img.Set(x, y, color.NRGBA{255, 0, 0, 255})
			}
		}
		file := "block/" + b
		if strings.HasPrefix(b, "entity/") {
			file = b
		}
		w, err := z.Create("assets/minecraft/textures/" + file + ".png")
		if err != nil {
			t.Fatal(err)
		}
		png.Encode(w, img)
	}
	if err := z.Close(); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestBlockIcon(t *testing.T) {
	s := Store{Root: t.TempDir()}
	if err := s.CreateWorld("A", "1.21"); err != nil {
		t.Fatal(err)
	}
	if s.HasIcon("A") {
		t.Fatal("new world has an icon")
	}
	got, err := s.SetBlockIcon("A", gameFile(t, "tnt_side"), "", "")
	if err != nil || got != "tnt side" || !s.HasIcon("A") {
		t.Fatal(got, err)
	}
	f, err := os.Open(s.iconFile("A"))
	if err != nil {
		t.Fatal(err)
	}
	img, err := png.Decode(f)
	f.Close() // Windows can't replace an open file
	if err != nil || img.Bounds().Dx() != 64 || img.Bounds().Dy() != 64 {
		t.Fatal(err)
	}
	if r, _, _, a := img.At(31, 63).RGBA(); r != 0xffff || a != 0xffff {
		t.Fatal("left half isn't red")
	}
	if _, _, _, a := img.At(32, 0).RGBA(); a != 0 {
		t.Fatal("right half isn't clear")
	}
	if _, err := s.SetBlockIcon("A", gameFile(t, "unknown"), "", ""); !errors.Is(err, ErrNoTextures) {
		t.Fatal(err)
	}
	if got := s.IconBlock("A"); got != "tnt_side" {
		t.Fatal(got)
	}
	// A face goes in the middle, and choosing another block keeps it.
	mobs := gameFile(t, "tnt_side", "sponge", "entity/creeper/creeper", "entity/zombie/zombie")
	made, err := s.SetBlockIcon("A", mobs, "", "")
	mob := s.IconMob("A")
	if err != nil || mob == "" || !strings.HasPrefix(made, mob+" on ") {
		t.Fatal(made, mob, err)
	}
	for _, block := range []string{"tnt_side", "sponge"} {
		if _, err := s.SetBlockIcon("A", mobs, block, ""); err != nil || s.IconMob("A") != mob || s.IconBlock("A") != block {
			t.Fatal(s.IconMob("A"), s.IconBlock("A"), err)
		}
	}
	// Choosing a mob keeps the block.
	for _, want := range []string{"zombie", "creeper"} {
		if _, err := s.SetBlockIcon("A", mobs, "", want); err != nil || s.IconMob("A") != want || s.IconBlock("A") != "sponge" {
			t.Fatal(s.IconMob("A"), s.IconBlock("A"), err)
		}
	}
	if _, err := s.SetBlockIcon("A", mobs, "", "pig"); !errors.Is(err, ErrNoTextures) {
		t.Fatal(err)
	}
	// Without the mob that would be kept, a game file is passed over.
	if _, err := s.SetBlockIcon("A", gameFile(t, "sponge", "entity/zombie/zombie"), "sponge", ""); !errors.Is(err, ErrNoTextures) || s.IconMob("A") != "creeper" {
		t.Fatal("changed the mob", s.IconMob("A"), err)
	}
	// A chosen block is used even if it's the one already there.
	jar := gameFile(t, "tnt_side", "sponge", "entity/creeper/creeper")
	for range 2 {
		if got, err := s.SetBlockIcon("A", jar, "sponge", ""); err != nil || got != "creeper on sponge" {
			t.Fatal(got, err)
		}
	}
	// Older games name a mob's texture for the mob alone.
	if _, err := s.SetBlockIcon("A", gameFile(t, "sponge", "entity/cow/cow"), "", "cow"); err != nil || s.IconMob("A") != "cow" {
		t.Fatal(s.IconMob("A"), err)
	}
	if _, err := png.DecodeConfig(bytes.NewReader(must(os.ReadFile(s.iconFile("A"))))); err != nil || s.IconBlock("A") != "sponge" {
		t.Fatal(s.IconBlock("A"), err)
	}
	if err := os.WriteFile(s.iconFile("A"), []byte("own picture"), 0o644); err != nil || s.IconBlock("A") != "" {
		t.Fatal("still says it's a block", err)
	}
	if _, err := s.SetBlockIcon("A", jar, "../x", ""); err == nil {
		t.Fatal("accepted an unknown block")
	}
}
