// Package store owns the files on disk: app config and one folder per world.
package store

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"
)

// App is the name people see and type. Renaming the app means changing this,
// the module path and the README.
const App = "mcspawner"

// worldInfo is saved inside every world and backup, so it stays the same
// whatever the app is called.
const worldInfo = "mcsm.json"

const DefaultMemoryMB = 4096

// PackMemoryMB is what a world made from a modpack starts with instead.
const PackMemoryMB = 6144

// EntryName is what this folder's autostart entry is called. A trial folder has
// its own, so that it can't replace or remove the real one.
func (s Store) EntryName() string {
	root, usual := filepath.Clean(s.Root), filepath.Clean(defaultRoot())
	if runtime.GOOS == "windows" {
		root, usual = strings.ToLower(root), strings.ToLower(usual)
	}
	if root == usual {
		return App
	}
	sum := sha256.Sum256([]byte(root))
	return App + "-" + hex.EncodeToString(sum[:6])
}

// Store is rooted at one folder holding worlds, server versions and Java.
type Store struct{ Root string }

// Open uses MCSPAWNER_ROOT when set, so tests and trials can use their own folder.
func Open() Store {
	key := strings.ToUpper(App) + "_ROOT"
	if r := os.Getenv(key); r != "" {
		if abs, err := filepath.Abs(r); err == nil {
			r = abs
			os.Setenv(key, r) // the supervisor starts in another folder
		}
		return Store{Root: r}
	}
	return Store{Root: defaultRoot()}
}

type Player struct {
	UUID string `json:"uuid"`
	Name string `json:"name"`
}

type Config struct {
	EULAAccepted bool   `json:"eulaAccepted"`
	Owner        Player `json:"owner"`
	ActiveWorld  string `json:"activeWorld"` // the last one started
	// Resume starts the worlds in Up again after the computer has restarted.
	Resume bool `json:"resume,omitempty"`
}

type World struct {
	Name     string `json:"name"`
	Version  string `json:"version"`
	MemoryMB int    `json:"memoryMB"`
	Fabric   string `json:"-"` // Fabric's version, or empty for vanilla; see MarshalJSON
	// Owner is the account id that Prepare last made the operator, so that it
	// notices when the username has been changed since.
	Owner string `json:"owner,omitempty"`
	// BackupFolder is where automatic backups go, or empty for none.
	BackupFolder string `json:"backupFolder,omitempty"`
	BackupHours  int    `json:"backupHours,omitempty"`
	BackupKeep   int    `json:"backupKeep,omitempty"`
	// These are only filled in by Worlds. LastPlayed is zero before the first start.
	LastPlayed time.Time `json:"-"`
	Port       int       `json:"-"`
	AutoError  string    `json:"-"` // why the last automatic backup failed
	// Damaged is set by Find when only the name is certain. All that such a
	// world can do is go back to a backup.
	Damaged bool `json:"-"`
}

func (s Store) WorldsDir() string            { return filepath.Join(s.Root, "worlds") }
func (s Store) WorldDir(name string) string  { return filepath.Join(s.WorldsDir(), name) }
func (s Store) VersionDir(id string) string  { return filepath.Join(s.Root, "versions", id) }
func (s Store) JavaDir(major int) string     { return filepath.Join(s.Root, "java", fmt.Sprint(major)) }
func (s Store) SupervisorLog() string        { return filepath.Join(s.Root, "supervisor.log") }
func (s Store) configFile() string           { return filepath.Join(s.Root, "config.json") }
func (s Store) worldFile(name string) string { return filepath.Join(s.WorldDir(name), worldInfo) }

func (s Store) LoadConfig() (Config, error) {
	var c Config
	err := ReadJSON(s.configFile(), &c)
	if errors.Is(err, os.ErrNotExist) {
		err = nil
	}
	return c, err
}

func (s Store) SaveConfig(c Config) error { return WriteJSON(s.configFile(), c) }

var (
	nameRe   = regexp.MustCompile(`^[A-Za-z0-9](?:[A-Za-z0-9 _-]{0,30}[A-Za-z0-9_-])?$`)
	deviceRe = regexp.MustCompile(`(?i)^(con|prn|aux|nul|com[0-9]|lpt[0-9])$`)
)

// ValidName keeps world names safe to use as Windows folder names.
func ValidName(name string) error {
	if !nameRe.MatchString(name) || deviceRe.MatchString(name) {
		return errors.New("use 1-32 letters, numbers, spaces, - or _")
	}
	return nil
}

func (s Store) Worlds() ([]World, error) {
	entries, err := os.ReadDir(s.WorldsDir())
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var out []World
	for _, e := range entries {
		if !e.IsDir() {
			continue
		}
		if w, err := s.Find(e.Name()); err == nil {
			if info, err := ReadLevel(filepath.Join(s.WorldDir(w.Name), "world")); err == nil {
				w.LastPlayed = info.LastPlayed
			}
			w.Port = s.Port(w.Name)
			w.AutoError = s.Auto(w.Name).Error
			out = append(out, w)
		}
	}
	sort.Slice(out, func(i, j int) bool {
		return strings.ToLower(out[i].Name) < strings.ToLower(out[j].Name)
	})
	return out, nil
}

func (s Store) World(name string) (World, error) {
	var w World
	if err := ValidName(name); err != nil {
		return w, fmt.Errorf("invalid world name %q: %w", name, err)
	}
	if real := s.findWorld(name); real != "" {
		name = real
	}
	if err := ReadJSON(s.worldFile(name), &w); err != nil {
		switch {
		case s.holdsWorld(name):
			return w, fmt.Errorf("%s is damaged, so restore one of its backups (%w)", name, err)
		case errors.Is(err, os.ErrNotExist):
			return w, fmt.Errorf("no world called %q", name)
		}
		return w, err
	}
	w.Name = name
	if w.MemoryMB <= 0 {
		w.MemoryMB = DefaultMemoryMB
	}
	if w.BackupHours <= 0 {
		w.BackupHours = DefaultBackupHours
	}
	if w.BackupKeep <= 0 {
		w.BackupKeep = DefaultBackupKeep
	}
	return w, nil
}

// Find is like World, but also finds a world whose own file can't be read.
func (s Store) Find(name string) (World, error) {
	w, err := s.World(name)
	if err == nil || ValidName(name) != nil {
		return w, err
	}
	if real := s.findWorld(name); real != "" && s.holdsWorld(real) {
		return World{Name: real, Damaged: true}, nil
	}
	return w, err
}

// holdsWorld tells a damaged world from a folder that has nothing to do with
// this app.
func (s Store) holdsWorld(name string) bool {
	for _, f := range []string{worldInfo, "server.properties", filepath.Join("world", "level.dat")} {
		if _, err := os.Stat(filepath.Join(s.WorldDir(name), f)); err == nil {
			return true
		}
	}
	return false
}

// findWorld returns the name as it is on disk, ignoring case on every system
// so that worlds and backups can move between them.
func (s Store) findWorld(name string) string {
	entries, _ := os.ReadDir(s.WorldsDir())
	for _, e := range entries {
		if strings.EqualFold(e.Name(), name) {
			return e.Name()
		}
	}
	return ""
}

// checkFree reports whether a new world can use this name.
func (s Store) checkFree(name string) error {
	if err := ValidName(name); err != nil {
		return err
	}
	if taken := s.findWorld(name); taken != "" {
		return fmt.Errorf("a world called %q already exists", taken)
	}
	return nil
}

// CreateWorld sets up a folder; Minecraft generates the terrain on first start.
func (s Store) CreateWorld(name, version string) error {
	return s.CreateWorldWith(World{Name: name, Version: version}, nil)
}

// CreateWorldWith also takes server.properties values that differ from the
// defaults. Some, such as the seed, only matter before the first start. Fill
// can put more files in the world's folder before anyone sees it.
func (s Store) CreateWorldWith(w World, props map[string]string, fill ...func(dir string) error) error {
	if err := s.checkFree(w.Name); err != nil {
		return err
	}
	for k, v := range props {
		if err := CheckSetting(k, v); err != nil {
			return err
		}
	}
	tmp := s.staging("new", w.Name)
	if err := os.RemoveAll(tmp); err != nil {
		return err
	}
	defer os.RemoveAll(tmp)
	for _, f := range fill {
		if err := f(tmp); err != nil {
			return err
		}
	}
	return s.place(tmp, w, props)
}

// place finishes a new world that was put together in a staging folder, so
// that there's never half of one.
func (s Store) place(tmp string, w World, props map[string]string) error {
	placing.Lock()
	defer placing.Unlock()
	if err := s.checkFree(w.Name); err != nil { // it may have taken a while
		return err
	}
	if err := s.writeWorldFiles(tmp, w, props); err != nil {
		return err
	}
	if err := s.setAside(w.Name); err != nil {
		return err
	}
	if err := s.forgetAuto(w.Name); err != nil {
		return err
	}
	return Rename(tmp, s.WorldDir(w.Name))
}

func (s Store) writeWorldFiles(dir string, w World, extra map[string]string) error {
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	if w.MemoryMB == 0 {
		w.MemoryMB = DefaultMemoryMB
	}
	props := map[string]string{"motd": w.Name, "white-list": "true", "enforce-whitelist": "true", "online-mode": "true", serverPort: strconv.Itoa(s.freePort())}
	maps.Copy(props, extra)
	var b strings.Builder
	for _, k := range slices.Sorted(maps.Keys(props)) {
		b.WriteString(k + "=" + escape(props[k]) + "\n")
	}
	if err := os.WriteFile(filepath.Join(dir, "server.properties"), []byte(b.String()), 0o644); err != nil {
		return err
	}
	return WriteJSON(filepath.Join(dir, worldInfo), w)
}

// Prepare writes the files a server needs before it can start.
func (s Store) Prepare(name string, c Config) error {
	if !c.EULAAccepted {
		return errors.New("the Minecraft EULA has not been accepted yet")
	}
	dir := s.WorldDir(name)
	if err := os.WriteFile(filepath.Join(dir, "eula.txt"), []byte("eula=true\n"), 0o644); err != nil {
		return err
	}
	w, err := s.World(name)
	if err != nil {
		return err
	}
	if err := s.spell(w); err != nil {
		return err
	}
	return s.welcome(w, c.Owner)
}

func ReadJSON(path string, v any) error {
	b, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	if err := json.Unmarshal(b, v); err != nil {
		return fmt.Errorf("%s: %w", path, err)
	}
	return nil
}

// WriteJSON makes the folder too if it isn't there yet.
func WriteJSON(path string, v any) error {
	b, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	return writeFile(path, string(b)+"\n")
}

// writeFile replaces a file in one step so a crash can't leave half of it.
func writeFile(path, text string) error {
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, []byte(text), 0o644); err != nil {
		return err
	}
	return Rename(tmp, path)
}

// Rename keeps trying for a moment on Windows, where it fails while another
// program, such as a virus scanner, has one of the files open.
func Rename(from, to string) error {
	err := os.Rename(from, to)
	for i := 0; i < 30 && err != nil && !errors.Is(err, os.ErrNotExist) && runtime.GOOS == "windows"; i++ {
		time.Sleep(50 * time.Millisecond)
		err = os.Rename(from, to)
	}
	return err
}
