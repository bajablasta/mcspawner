package main

import (
	"strings"
	"testing"

	"mcspawner/internal/store"
)

func TestInstalledMod(t *testing.T) {
	s := store.Store{Root: t.TempDir()}
	s.CreateWorldWith(store.World{Name: "F", Version: "1.21.1", Fabric: "0.20.1"}, nil)
	pack := &store.Pack{Project: "pack", Title: "Cobblemon"}
	s.SaveMods("F", []store.Mod{{Project: "arch", Title: "Architectury", Pack: pack}, {Project: "mon", Title: "Cobblemon", Pack: pack}})
	for mod, want := range map[string]string{"architectury": "arch", "pack": "pack", "mon": "mon", "nope": "no mod called", "cobblemon": "mon, pack"} {
		id, err := installedMod(s, "F", mod)
		if err != nil {
			id = err.Error()
		}
		if !strings.Contains(id, want) {
			t.Errorf("%s: %s", mod, id)
		}
	}
}
