package store

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"
)

const (
	modsInfo = "mcsm-mods.json" // which mods a world has, next to worldInfo
	modsList = ".mods-on.txt"   // the files Fabric loads, written at every start
	// Fabric keeps files here that it makes again whenever they're missing.
	fabricCache = ".fabric"
)

// Mod is one mod a world has. The file itself is shared between worlds, and
// can always be downloaded again.
type Mod struct {
	Project string   `json:"project"` // Modrinth's id
	Title   string   `json:"title"`
	Version string   `json:"version"` // Modrinth's id for this file
	Number  string   `json:"number"`  // the version as people know it
	File    string   `json:"file"`
	URL     string   `json:"url"` // empty if it only comes inside a modpack
	SHA512  string   `json:"sha512"`
	Size    int64    `json:"size"`
	Client  string   `json:"client,omitempty"` // whether players need it, see fetch.ModInfo
	Needs   []string `json:"needs,omitempty"`  // projects it can't do without
	Breaks  []string `json:"breaks,omitempty"` // and those it doesn't work with
	Auto    bool     `json:"auto,omitempty"`   // only here because another mod needs it
	Off     bool     `json:"off,omitempty"`
	Pack    *Pack    `json:"pack,omitempty"`  // the modpack it came with, if any
	Also    []Pack   `json:"also,omitempty"`  // other modpacks that have it too
	Mine    bool     `json:"mine,omitempty"`  // somebody added it by itself before a modpack brought it
	Moved   bool     `json:"moved,omitempty"` // its version was changed from the modpack's
}

// Packs lists every modpack that has this mod.
func (m Mod) Packs() []Pack {
	if m.Pack == nil {
		return nil
	}
	return append([]Pack{*m.Pack}, m.Also...)
}

// InPack reports whether a modpack has this mod.
func (m Mod) InPack(project string) bool {
	return slices.ContainsFunc(m.Packs(), func(p Pack) bool { return p.Project == project })
}

// PacksIn lists the modpacks that a world's mods came with.
func PacksIn(mods []Mod) (packs []Pack) {
	for _, m := range mods {
		for _, p := range m.Packs() {
			if !slices.ContainsFunc(packs, func(o Pack) bool { return o.Project == p.Project }) {
				packs = append(packs, p)
			}
		}
	}
	return packs
}

var sha512Re = regexp.MustCompile(`^[0-9a-f]{128}$`)

// Check makes sure that a mod's file name and folder can't point anywhere else.
func (m Mod) Check() error {
	if !sha512Re.MatchString(m.SHA512) || !strings.HasSuffix(strings.ToLower(m.File), ".jar") || strings.ContainsAny(m.File, "/\\:\n\r") || !filepath.IsLocal(m.File) {
		return fmt.Errorf("%s has an unusable file (%q)", m.Title, m.File)
	}
	return nil
}

func (s Store) ModFile(m Mod) string {
	return filepath.Join(s.Root, "mods", m.SHA512[:20], m.File)
}

func (s Store) FabricDir() string { return filepath.Join(s.Root, "fabric") }

func (s Store) Mods(name string) ([]Mod, error) {
	var mods []Mod
	err := ReadJSON(filepath.Join(s.WorldDir(name), modsInfo), &mods)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	return mods, err
}

func (s Store) SaveMods(name string, mods []Mod) error { return saveMods(s.WorldDir(name), mods) }

func saveMods(world string, mods []Mod) error {
	return WriteJSON(filepath.Join(world, modsInfo), mods)
}

// HandMods lists the files somebody put in a world's own mods folder. Fabric
// loads those by itself.
func (s Store) HandMods(name string) []string {
	entries, _ := os.ReadDir(filepath.Join(s.WorldDir(name), "mods"))
	var out []string
	for _, e := range entries {
		if !e.IsDir() && strings.HasSuffix(strings.ToLower(e.Name()), ".jar") {
			out = append(out, e.Name())
		}
	}
	return out
}

// WriteModList saves which files to load and returns the list's name, which is
// relative to the world's folder.
func (s Store) WriteModList(name string, mods []Mod) (string, error) {
	var b strings.Builder
	for _, m := range mods {
		if !m.Off {
			b.WriteString(s.ModFile(m) + "\n")
		}
	}
	return modsList, writeFile(filepath.Join(s.WorldDir(name), modsList), b.String())
}

// PlayedSinceModBackup reports whether changing a world's mods now could lose
// something that no backup has. Without it, adding mods one by one would push
// out every other backup.
func (s Store) PlayedSinceModBackup(name string) (bool, error) {
	info, err := os.Stat(filepath.Join(s.WorldDir(name), "world", "level.dat"))
	if errors.Is(err, os.ErrNotExist) {
		return false, nil // never started
	}
	if err != nil {
		return false, err
	}
	list, err := s.Backups(name)
	if err != nil {
		return false, err
	}
	for _, b := range list {
		if b.Kind == BeforeMods && b.Time.After(info.ModTime().Truncate(time.Second)) {
			return false, nil
		}
	}
	return true, nil
}

// On disk, a Fabric world's version reads "fabric-loader-0.20.1-1.21.1". Builds
// from before mods then refuse to start it, rather than opening it without its
// mods and losing everything they added.
const fabricPrefix = "fabric-loader-"

func (w World) MarshalJSON() ([]byte, error) {
	type plain World
	if w.Fabric != "" {
		w.Version = fabricPrefix + w.Fabric + "-" + w.Version
	}
	return json.Marshal(plain(w))
}

func (w *World) UnmarshalJSON(b []byte) error {
	type plain World
	if err := json.Unmarshal(b, (*plain)(w)); err != nil {
		return err
	}
	w.Fabric = ""
	if rest, ok := strings.CutPrefix(w.Version, fabricPrefix); ok {
		loader, version, ok := strings.Cut(rest, "-")
		if !ok {
			return fmt.Errorf("unknown version %q", w.Version)
		}
		w.Fabric, w.Version = loader, version
	}
	return nil
}
