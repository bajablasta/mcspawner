package store

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
)

// DeletedWorld is a set of backups whose world is gone.
type DeletedWorld struct {
	Name string
	Dir  string // folder within backups; differs from Name once that is reused
	Last Backup
}

// Delete backs a world up one last time, then removes it. Its backups stay.
func (s Store) Delete(name string, progress func(int)) error {
	_, err := s.Backup(name, BeforeDelete, progress, nil)
	if err != nil {
		return fmt.Errorf("couldn't make a final backup, so nothing was deleted: %w", err)
	}
	gone := s.staging("deleted", name)
	if err := os.RemoveAll(gone); err != nil {
		return err
	}
	// Moving it first means a file that's in use can't leave half a world.
	if err := Rename(s.WorldDir(name), gone); err != nil {
		return fmt.Errorf("the world's files are in use, so nothing was deleted: %w", err)
	}
	os.RemoveAll(gone) // anything left over goes at the next start
	return nil
}

// DeletedWorlds lists what can be brought back, most recent first.
func (s Store) DeletedWorlds() []DeletedWorld {
	entries, _ := os.ReadDir(filepath.Join(s.Root, "backups"))
	var out []DeletedWorld
	for _, e := range entries {
		// "~" can't be part of a world's name; see setAside.
		name, _, aside := strings.Cut(e.Name(), "~")
		if !e.IsDir() || ValidName(name) != nil || !aside && s.findWorld(name) != "" {
			continue
		}
		if list, err := s.Backups(e.Name()); err == nil && len(list) > 0 {
			out = append(out, DeletedWorld{Name: name, Dir: e.Name(), Last: list[0]})
		}
	}
	slices.SortFunc(out, func(a, b DeletedWorld) int { return b.Last.Time.Compare(a.Last.Time) })
	return out
}

// Undelete brings a world back from its newest backup, under any free name.
// Its other backups come along.
func (s Store) Undelete(dir, name string, progress func(int)) error {
	if err := s.checkFree(name); err != nil {
		return err
	}
	list := s.DeletedWorlds()
	i := slices.IndexFunc(list, func(d DeletedWorld) bool { return d.Dir == dir })
	if i < 0 {
		return fmt.Errorf("no deleted world called %q", dir)
	}
	tmp := s.staging("restore", name)
	defer os.RemoveAll(tmp)
	if err := s.unpackBackup(dir, list[i].Last.File, tmp, progress); err != nil {
		return err
	}
	placing.Lock()
	defer placing.Unlock()
	// Unpacking takes a while, so make sure nothing else has used them since.
	if !slices.Contains(s.DeletedWorlds(), list[i]) {
		return fmt.Errorf("the backups of %s have changed; try again", dir)
	}
	if err := s.checkFree(name); err != nil {
		return err
	}
	// Its port has been kept free, unless it was deleted by an older build.
	if err := s.keepPort(name, tmp); err != nil {
		return err
	}
	if dir != name {
		if !strings.EqualFold(dir, name) {
			if err := s.setAside(name); err != nil {
				return err
			}
		}
		if err := Rename(s.BackupDir(dir), s.BackupDir(name)); err != nil {
			return err
		}
		if err := s.moveAuto(dir, name); err != nil {
			return err
		}
	}
	return Rename(tmp, s.WorldDir(name))
}

// unpackBackup unpacks into a fresh folder and checks that a world is in it.
func (s Store) unpackBackup(dir, file, dest string, progress func(int)) error {
	if err := os.RemoveAll(dest); err != nil {
		return err
	}
	if err := unpack(s.backupFile(dir, file), dest, progress); err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return fmt.Errorf("no backup called %q", file)
		}
		return fmt.Errorf("that backup can't be read, so nothing was changed: %w", err)
	}
	if err := ReadJSON(filepath.Join(dest, worldInfo), &World{}); err != nil {
		return fmt.Errorf("that backup is incomplete, so nothing was changed: %w", err)
	}
	return nil
}

// setAside moves a deleted world's backups out of the way when a new world is
// about to take its name, so the two never mix.
func (s Store) setAside(name string) error {
	entries, err := os.ReadDir(filepath.Join(s.Root, "backups"))
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	for _, e := range entries {
		if !strings.EqualFold(e.Name(), name) {
			continue
		}
		from := s.BackupDir(e.Name()) // keeps the old world's own capitals
		for i := 2; ; i++ {
			to := fmt.Sprintf("%s~%d", from, i)
			if _, err := os.Stat(to); errors.Is(err, os.ErrNotExist) {
				if err := Rename(from, to); err != nil {
					return err
				}
				if err := s.moveAuto(e.Name(), filepath.Base(to)); err != nil {
					return err
				}
				break
			}
		}
	}
	return nil
}
