package store

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
)

// Pack is the modpack a mod came with.
type Pack struct {
	Project string `json:"project"` // Modrinth's id
	Title   string `json:"title"`
	Version string `json:"version"` // Modrinth's id for this version
	Number  string `json:"number"`  // the version as people know it
}

// notFromPacks are folders in a world that a modpack has no business in: the
// saved world itself, what the server and Fabric make, and what only a
// player's game uses. Mods are handled one by one.
var notFromPacks = []string{"world", "mods", "logs", "crash-reports", "libraries", "versions", "saves", "resourcepacks", "shaderpacks", "screenshots"}

// PackPath checks where a modpack wants to put a file, and returns its place
// in the world's folder. Loose files are refused too: that's where the
// server's settings and player lists are.
func PackPath(name string) (string, bool) {
	parts := strings.Split(name, "/")
	if len(parts) < 2 || strings.ContainsAny(name, "\\:\x00") || !filepath.IsLocal(filepath.FromSlash(name)) {
		return "", false
	}
	for _, p := range parts {
		// Windows drops dots and spaces at the end, so "world." is "world".
		if p == "" || p == "." || p == ".." || strings.TrimRight(p, ". ") != p {
			return "", false
		}
	}
	if strings.HasPrefix(parts[0], ".") || slices.Contains(notFromPacks, strings.ToLower(parts[0])) {
		return "", false
	}
	return filepath.Join(parts...), true
}

// PackDir makes a folder to unpack a modpack in. Recover removes it if
// nothing else does.
func (s Store) PackDir() (string, error) {
	if err := os.MkdirAll(s.WorldsDir(), 0o755); err != nil {
		return "", err
	}
	return os.MkdirTemp(s.WorldsDir(), ".import-pack-")
}

// AddPackFiles copies a modpack's own files, such as its mods' settings, over
// a world's.
func (s Store) AddPackFiles(name, dir string) error {
	return copyTree(dir, s.WorldDir(name), func(int) {})
}

// KeepMod puts a mod that came inside a modpack where downloaded ones are.
func (s Store) KeepMod(m Mod, file string) error {
	dest := s.ModFile(m)
	if _, err := os.Stat(dest); err == nil {
		return nil
	}
	if err := os.MkdirAll(filepath.Dir(dest), 0o755); err != nil {
		return err
	}
	return rename(file, dest)
}

// CreatePackWorld makes a Fabric world with a modpack in it, or nothing.
func (s Store) CreatePackWorld(w World, props map[string]string, mods []Mod, dir string) error {
	if err := s.CreateWorldWith(w, props); err != nil {
		return err
	}
	err := s.AddPackFiles(w.Name, dir)
	if err == nil {
		err = s.SaveMods(w.Name, mods)
	}
	if err != nil {
		os.RemoveAll(s.WorldDir(w.Name)) // it was made just now, so there's nothing in it to lose
	}
	return err
}

// SetFabric records which Fabric a world starts with.
func (s Store) SetFabric(name, loader string) error {
	w, err := s.World(name)
	if err != nil {
		return err
	}
	w.Fabric = loader
	return WriteJSON(s.worldFile(w.Name), w)
}
