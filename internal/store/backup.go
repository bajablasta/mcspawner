package store

import (
	"archive/zip"
	"compress/flate"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"
)

const (
	KeepBackups = 10
	stampLayout = "2006-01-02_15-04-05"
)

// Backup kinds say why a backup was made. They are part of the file name.
const (
	Manual        = "manual"
	BeforeSwitch  = "switch"
	BeforeRestore = "before-restore"
	BeforeUpdate  = "before-update"
)

type Backup struct {
	File string // name within the world's backup folder
	Kind string
	Time time.Time
	Size int64
}

func (s Store) BackupDir(name string) string { return filepath.Join(s.Root, "backups", name) }

// Backups lists a world's backups, newest first.
func (s Store) Backups(name string) ([]Backup, error) {
	entries, err := os.ReadDir(s.BackupDir(name))
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var out []Backup
	for _, e := range entries {
		base, ok := strings.CutSuffix(e.Name(), ".zip")
		if !ok || len(base) < len(stampLayout) {
			continue
		}
		t, err := time.ParseInLocation(stampLayout, base[:len(stampLayout)], time.Local)
		info, infoErr := e.Info()
		if err != nil || infoErr != nil {
			continue
		}
		out = append(out, Backup{File: e.Name(), Kind: strings.TrimPrefix(base[len(stampLayout):], "_"), Time: t, Size: info.Size()})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].File > out[j].File })
	return out, nil
}

// Backup archives a world's whole folder except its logs. If check fails once
// the files are read, the archive is thrown away.
func (s Store) Backup(name, kind string, progress func(int), check func() error) (Backup, error) {
	var b Backup
	root := s.WorldDir(name)
	files, total, err := listFiles(root, func(rel string) bool { return rel == "logs" })
	if err != nil {
		return b, err
	}
	if err := os.MkdirAll(s.BackupDir(name), 0o755); err != nil {
		return b, err
	}
	b.Kind = kind
	var dest string
	for t := time.Now(); ; t = t.Add(time.Second) { // never reuse a name
		b.Time = t.Truncate(time.Second)
		b.File = t.Format(stampLayout) + "_" + kind + ".zip"
		dest = filepath.Join(s.BackupDir(name), b.File)
		if _, err := os.Stat(dest); errors.Is(err, os.ErrNotExist) {
			break
		}
	}
	tmp := dest + ".part"
	defer os.Remove(tmp)
	if err := writeZip(tmp, files, total, progress); err != nil {
		return b, err
	}
	if check != nil {
		if err := check(); err != nil {
			return b, err
		}
	}
	if err := os.Rename(tmp, dest); err != nil {
		return b, err
	}
	if st, err := os.Stat(dest); err == nil {
		b.Size = st.Size()
	}
	return b, nil
}

func writeZip(path string, files []worldFile, total int64, progress func(int)) (err error) {
	out, err := os.Create(path)
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, out.Close()) }()
	zw := zip.NewWriter(out)
	zw.RegisterCompressor(zip.Deflate, func(w io.Writer) (io.WriteCloser, error) { return flate.NewWriter(w, flate.BestSpeed) })
	var done int64
	for _, f := range files {
		if err := addFile(zw, f); err != nil {
			return err
		}
		done += f.size
		progress(percent(done, total))
	}
	if err := zw.Close(); err != nil {
		return err
	}
	return out.Sync()
}

func addFile(zw *zip.Writer, f worldFile) error {
	in, err := os.Open(f.path)
	if err != nil {
		return err
	}
	defer in.Close()
	w, err := zw.Create(filepath.ToSlash(f.rel))
	if err != nil {
		return err
	}
	_, err = io.Copy(w, in)
	return err
}

// Prune deletes all but the newest backups, never touching the one named keep.
func (s Store) Prune(name, keep string) error {
	list, err := s.Backups(name)
	if err != nil {
		return err
	}
	for _, b := range list[min(len(list), KeepBackups):] {
		if b.File != keep {
			err = errors.Join(err, os.Remove(filepath.Join(s.BackupDir(name), b.File)))
		}
	}
	return err
}

// Restore replaces a stopped world with a backup. The backup is unpacked in
// full first, then the current state is backed up, and only then do they swap.
func (s Store) Restore(name, file string, progress func(int)) error {
	if filepath.Base(file) != file || !strings.HasSuffix(file, ".zip") {
		return fmt.Errorf("no backup called %q", file)
	}
	tmp := s.staging("restore", name)
	if err := os.RemoveAll(tmp); err != nil {
		return err
	}
	defer os.RemoveAll(tmp)
	if err := unpack(filepath.Join(s.BackupDir(name), file), tmp, func(p int) { progress(p / 2) }); err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return fmt.Errorf("no backup called %q", file)
		}
		return fmt.Errorf("that backup can't be read, so nothing was changed: %w", err)
	}
	if err := ReadJSON(filepath.Join(tmp, worldInfo), &World{}); err != nil {
		return fmt.Errorf("that backup is incomplete, so nothing was changed: %w", err)
	}
	if _, err := s.Backup(name, BeforeRestore, func(p int) { progress(50 + p/2) }, nil); err != nil {
		return fmt.Errorf("couldn't back up the current world, so nothing was changed: %w", err)
	}
	old := s.staging("old", name)
	if err := os.RemoveAll(old); err != nil {
		return err
	}
	if err := os.Rename(s.WorldDir(name), old); err != nil {
		return fmt.Errorf("the world's files are in use, so nothing was changed: %w", err)
	}
	if err := os.Rename(tmp, s.WorldDir(name)); err != nil {
		return errors.Join(err, os.Rename(old, s.WorldDir(name)))
	}
	os.RemoveAll(old)
	return s.Prune(name, file)
}

func unpack(archive, dest string, progress func(int)) error {
	r, err := zip.OpenReader(archive)
	if err != nil {
		return err
	}
	defer r.Close()
	for i, f := range r.File {
		if !filepath.IsLocal(f.Name) {
			return fmt.Errorf("unsafe path %q", f.Name)
		}
		if err := unpackFile(f, filepath.Join(dest, f.Name)); err != nil {
			return err
		}
		progress(percent(int64(i+1), int64(len(r.File))))
	}
	return nil
}

func unpackFile(f *zip.File, path string) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	in, err := f.Open()
	if err != nil {
		return err
	}
	defer in.Close()
	out, err := os.Create(path)
	if err != nil {
		return err
	}
	_, err = io.Copy(out, in) // also checks the file's checksum
	return errors.Join(err, out.Close())
}

// staging folders start with a dot, which world names can't.
func (s Store) staging(step, name string) string {
	return filepath.Join(s.WorldsDir(), "."+step+"-"+name)
}

// Recover tidies up after a crash. A world caught halfway through a restore
// gets its previous files back.
func (s Store) Recover() error {
	entries, err := os.ReadDir(s.WorldsDir())
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	var errs error
	for _, e := range entries {
		path := filepath.Join(s.WorldsDir(), e.Name())
		if name, ok := strings.CutPrefix(e.Name(), ".old-"); ok {
			if _, err := os.Stat(s.WorldDir(name)); errors.Is(err, os.ErrNotExist) {
				errs = errors.Join(errs, os.Rename(path, s.WorldDir(name)))
				continue
			}
		} else if !strings.HasPrefix(e.Name(), ".import-") && !strings.HasPrefix(e.Name(), ".restore-") {
			continue
		}
		errs = errors.Join(errs, os.RemoveAll(path))
	}
	return errors.Join(err, errs)
}
