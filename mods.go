package main

import (
	"context"
	"fmt"
	"strings"

	"mcspawner/internal/fetch"
	"mcspawner/internal/store"
)

func listMods(s store.Store, name string) error {
	w, err := s.World(name)
	if err != nil {
		return err
	}
	mods, err := s.Mods(w.Name)
	for _, m := range mods {
		note := ""
		if m.Pack != nil {
			note += "  (from " + m.Pack.Title + " " + m.Pack.Number + ")"
		}
		if m.Auto {
			note += "  (needed by another mod)"
		}
		if m.Off {
			note += "  (off)"
		}
		fmt.Printf("%s  %s%s\n", m.Title, m.Number, note)
	}
	for _, f := range s.HandMods(w.Name) {
		fmt.Printf("%s  (added by hand)\n", f)
	}
	return err
}

func findMod(s store.Store, name, query string, search func(ctx context.Context, query, game string, offset int) (fetch.Found, error)) error {
	w, err := s.World(name)
	if err != nil {
		return err
	}
	f, err := search(context.Background(), query, w.Version, 0)
	if err != nil {
		return err
	}
	for _, m := range f.Mods {
		note := ""
		if m.Server != fetch.Required && m.Server != fetch.Optional {
			note = "  (may not work on a server)"
		}
		fmt.Printf("%s  %s%s\n", m.ID, m.Title, note)
	}
	for _, m := range f.Players {
		fmt.Printf("%s  %s  (only for players' own games)\n", m.ID, m.Title)
	}
	for _, m := range f.Others {
		fmt.Printf("%s  %s  (%s)\n", m.ID, m.Title, m.Why)
	}
	if f.Next > 0 {
		fmt.Printf("...and %d more\n", f.Total-f.Next)
	}
	if f.Packs > 0 {
		fmt.Printf("%d modpacks match too; see %s find-pack\n", f.Packs, store.App)
	}
	return nil
}

func installedMod(s store.Store, name, mod string) (string, error) {
	w, err := s.World(name)
	if err != nil {
		return "", err
	}
	mods, err := s.Mods(w.Name)
	if err != nil {
		return "", err
	}
	var ids []string
	for _, m := range mods {
		if m.Project == mod {
			return mod, nil
		}
		if strings.EqualFold(m.Title, mod) {
			ids = append(ids, m.Project)
		}
	}
	for _, p := range store.PacksIn(mods) {
		if p.Project == mod {
			return mod, nil
		}
		if strings.EqualFold(p.Title, mod) {
			ids = append(ids, p.Project)
		}
	}
	switch len(ids) {
	case 0:
		return "", fmt.Errorf("%s has no mod called %q", w.Name, mod)
	case 1:
		return ids[0], nil
	}
	return "", fmt.Errorf("%s has more than one %q, so give one of these instead: %s (modpacks come last)", w.Name, mod, strings.Join(ids, ", "))
}
