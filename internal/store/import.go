package store

import (
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"
)

// Save is a singleplayer world that could be imported.
type Save struct {
	Name     string
	Path     string
	Info     LevelInfo
	Modified time.Time
}

func SavesDir() string { return filepath.Join(minecraftDir(), "saves") }

// Saves lists readable singleplayer worlds, most recently played first.
func Saves() []Save {
	entries, _ := os.ReadDir(SavesDir())
	var out []Save
	for _, e := range entries {
		dir := filepath.Join(SavesDir(), e.Name())
		info, err := ReadLevel(dir)
		if err != nil {
			continue
		}
		s := Save{Name: e.Name(), Path: dir, Info: info}
		if st, err := os.Stat(filepath.Join(dir, "level.dat")); err == nil {
			s.Modified = st.ModTime()
		}
		out = append(out, s)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Modified.After(out[j].Modified) })
	return out
}

// CleanName turns a folder name into an allowed world name, or "" if it can't.
func CleanName(s string) string {
	s = strings.Map(func(r rune) rune {
		if r < 128 && (r == ' ' || r == '-' || r == '_' || r >= '0' && r <= '9' || r >= 'A' && r <= 'Z' || r >= 'a' && r <= 'z') {
			return r
		}
		return -1
	}, s)
	s = strings.TrimLeft(s, " -_")
	s = strings.TrimSpace(s[:min(len(s), 32)])
	if ValidName(s) != nil {
		return ""
	}
	return s
}

// Import copies a singleplayer world. The original is only ever read, and is
// locked meanwhile so that Minecraft can't change it halfway through.
func (s Store) Import(src, name, version string, progress func(int)) error {
	if err := s.checkFree(name); err != nil {
		return err
	}
	info, err := ReadLevel(src)
	if err != nil {
		return fmt.Errorf("couldn't read that world: %w", err)
	}
	unlock, err := lockSave(src)
	if err != nil {
		return err
	}
	defer unlock()

	tmp := s.staging("import", name)
	if err := os.RemoveAll(tmp); err != nil {
		return err
	}
	defer os.RemoveAll(tmp)
	if err := copyTree(src, filepath.Join(tmp, "world"), progress); err != nil {
		return err
	}
	// Carry over what the server would otherwise reset from its own settings.
	extra := map[string]string{"gamemode": info.GameMode, "difficulty": info.Difficulty, "hardcore": fmt.Sprint(info.Hardcore)}
	return s.place(tmp, World{Name: name, Version: version}, extra)
}

// lockSave takes the same lock Minecraft holds while a world is open.
func lockSave(dir string) (func(), error) {
	f, err := os.Open(filepath.Join(dir, "session.lock"))
	if errors.Is(err, os.ErrNotExist) {
		return func() {}, nil
	}
	if err != nil {
		return nil, err
	}
	if err := lockFile(f); err != nil {
		f.Close()
		return nil, errors.New("that world is open in Minecraft; save and quit to the title screen first")
	}
	return func() { f.Close() }, nil
}

// worldFile is one file to copy or archive, relative to the walked folder.
type worldFile struct {
	path, rel string
	size      int64
}

// listFiles skips lock files, which are recreated and can't be read while held.
// A running server may delete files meanwhile, so those are skipped as well.
func listFiles(root string, skip func(rel string) bool) (files []worldFile, total int64, err error) {
	err = filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
		if p != root && errors.Is(err, os.ErrNotExist) {
			return nil
		}
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(root, p)
		if err != nil {
			return err
		}
		if skip != nil && skip(rel) {
			if d.IsDir() {
				return fs.SkipDir
			}
			return nil
		}
		if d.IsDir() || d.Name() == "session.lock" {
			return nil
		}
		if !d.Type().IsRegular() {
			return fmt.Errorf("%s is a link, which isn't supported", rel)
		}
		info, err := d.Info()
		if errors.Is(err, os.ErrNotExist) {
			return nil
		}
		if err != nil {
			return err
		}
		files = append(files, worldFile{p, rel, info.Size()})
		total += info.Size()
		return nil
	})
	return files, total, err
}

func copyTree(src, dst string, progress func(int)) error {
	files, total, err := listFiles(src, nil)
	if err != nil {
		return err
	}
	var done int64
	for _, f := range files {
		if err := copyFile(f.path, filepath.Join(dst, f.rel)); err != nil && !gone(f.path) {
			return err
		}
		done += f.size
		progress(percent(done, total))
	}
	return nil
}

func gone(path string) bool {
	_, err := os.Stat(path)
	return errors.Is(err, os.ErrNotExist)
}

func copyFile(src, dst string) error {
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()
	if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
		return err
	}
	out, err := os.Create(dst)
	if err != nil {
		return err
	}
	_, err = io.Copy(out, in)
	return errors.Join(err, out.Close())
}

func percent(done, total int64) int {
	if total == 0 {
		return 100
	}
	return int(done * 100 / total)
}
