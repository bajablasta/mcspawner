package store

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"maps"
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

// packFiles has what each modpack last brought to a world: a checksum for every
// file, by the modpack's id. It tells which ones have been changed since.
const packFiles = "mcsm-pack-files.json"

type fileSums map[string]string // by path, with forward slashes

func (s Store) packSums(name string) (map[string]fileSums, error) {
	sums := map[string]fileSums{}
	err := ReadJSON(filepath.Join(s.WorldDir(name), packFiles), &sums)
	if errors.Is(err, os.ErrNotExist) {
		err = nil
	}
	return sums, err
}

// KnowsPackFiles reports whether it was written down what a modpack brought.
// Worlds from before that was done don't have it.
func (s Store) KnowsPackFiles(name, project string) bool {
	sums, _ := s.packSums(name)
	return sums[project] != nil
}

// NotePackFiles writes down what a modpack brought, given a folder with the
// same files.
func (s Store) NotePackFiles(name, project, dir string) error {
	sums, err := s.packSums(name)
	if err != nil {
		return err
	}
	now, err := sumFiles(dir)
	if err != nil {
		return err
	}
	sums[project] = now
	return WriteJSON(filepath.Join(s.WorldDir(name), packFiles), sums)
}

func sumFiles(dir string) (fileSums, error) {
	files, _, err := listFiles(dir, nil)
	if err != nil {
		return nil, err
	}
	sums := fileSums{}
	for _, f := range files {
		if sums[filepath.ToSlash(f.rel)], err = sumFile(f.path); err != nil {
			return nil, err
		}
	}
	return sums, nil
}

func sumFile(path string) (string, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer f.Close()
	h := sha256.New()
	_, err = io.Copy(h, f)
	return hex.EncodeToString(h.Sum(nil)), err
}

// ComparePackFiles finds a world's files that differ from what a modpack is
// about to bring and that weren't left as a modpack brought them. Mine are ones
// where the modpack has nothing new, so they can stay as they are. For the ones
// that clash, somebody has to decide.
func (s Store) ComparePackFiles(name, project, dir string) (mine, clash []string, err error) {
	sums, err := s.packSums(name)
	if err != nil {
		return nil, nil, err
	}
	next, err := sumFiles(dir)
	if err != nil {
		return nil, nil, err
	}
	for _, path := range slices.Sorted(maps.Keys(next)) {
		here, err := sumFile(filepath.Join(s.WorldDir(name), filepath.FromSlash(path)))
		if errors.Is(err, os.ErrNotExist) || err == nil && here == next[path] {
			continue
		}
		if err != nil {
			return nil, nil, err
		}
		untouched := false
		for _, brought := range sums {
			untouched = untouched || brought[path] == here
		}
		switch {
		case untouched:
		case sums[project][path] == next[path]:
			mine = append(mine, path)
		default:
			clash = append(clash, path)
		}
	}
	return mine, clash, nil
}

// AddPackFiles copies a modpack's own files, such as its mods' settings, over
// a world's, except for the ones to keep.
func (s Store) AddPackFiles(name, project, dir string, keep []string) error {
	files, _, err := listFiles(dir, nil)
	if err != nil {
		return err
	}
	for _, f := range files {
		if slices.Contains(keep, filepath.ToSlash(f.rel)) {
			continue
		}
		if err := copyFile(f.path, filepath.Join(s.WorldDir(name), f.rel)); err != nil {
			return err
		}
	}
	return s.NotePackFiles(name, project, dir)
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
	var err error
	if len(mods) > 0 {
		err = s.AddPackFiles(w.Name, mods[0].Pack.Project, dir, nil)
	}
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
