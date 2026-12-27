package store

import (
	"image"
	"testing"
)

func TestEggIcon(t *testing.T) {
	s := Store{Root: t.TempDir()}
	if err := s.CreateWorld("A", "1.21"); err != nil {
		t.Fatal(err)
	}
	if err := s.SetEggIcon("A"); err != nil {
		t.Fatal(err)
	}
	img := s.IconImage("A")
	if img == nil || !s.HasEggIcon("A") || s.IconBlock("A") != "" || s.IconMob("A") != "" {
		t.Fatal("not an egg icon")
	}
	if img.At(0, 0) == img.At(32, 20) {
		t.Fatal("no egg on the background")
	}
}

func TestEggSpots(t *testing.T) {
	seen := map[image.Point]bool{}
	for range 100 {
		spots := eggSpots()
		if len(spots) < 3 || len(spots) > 5 {
			t.Fatal("spots:", spots)
		}
		for _, p := range spots {
			seen[p] = true
		}
	}
	if len(seen) < 20 {
		t.Error("spots hardly move:", len(seen))
	}
}
