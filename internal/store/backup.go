package store

import (
	"archive/zip"
	"compress/flate"
	"errors"
	"fmt"
	"io"
	"log"
	"os"
	"path/filepath"
	"slices"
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
	BeforeSwitch  = "switch" // only made by older builds
	BeforeRestore = "before-restore"
	BeforeUpdate  = "before-update"
	BeforeDelete  = "deleted"
	BeforeMods    = "before-mods"
	Auto          = "auto"              // kept in the world's BackupFolder instead, see AutoBackups
	ManualCopy    = Manual + "_" + Auto // a copy of a manual one, in the same folder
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
	return listBackups(s.BackupDir(name))
}

func listBackups(dir string) ([]Backup, error) {
	entries, err := os.ReadDir(dir)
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
		// The name has the local time, which jumps when the clocks change or the
		// computer travels. The file's own time doesn't, but it's only right
		// if nothing has rewritten the file since.
		if made := info.ModTime().Truncate(time.Second); made.Sub(t).Abs() < 26*time.Hour {
			t = made
		}
		out = append(out, Backup{File: e.Name(), Kind: strings.TrimPrefix(base[len(stampLayout):], "_"), Time: t, Size: info.Size()})
	}
	slices.SortFunc(out, func(a, b Backup) int {
		if c := b.Time.Compare(a.Time); c != 0 {
			return c
		}
		return strings.Compare(b.File, a.File)
	})
	return out, nil
}

func notBackedUp(rel string) bool { return rel == "logs" || rel == fabricCache }

// Backup archives a world's whole folder except its logs and what Fabric can
// make again. If check fails once the files are read, the archive is thrown
// away. Afterwards, the oldest backups make room.
func (s Store) Backup(name, kind string, progress func(int), check func() error) (Backup, error) {
	return s.backup(name, kind, "", progress, check)
}

// backup never removes the older one named keep.
func (s Store) backup(name, kind, keep string, progress func(int), check func() error) (Backup, error) {
	var b Backup
	root := s.WorldDir(name)
	files, total, err := listFiles(root, notBackedUp)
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
	if err := writeZip(tmp, files, total, progress, check); err != nil {
		return b, err
	}
	if check != nil {
		if err := check(); err != nil {
			return b, err
		}
	}
	if err := Rename(tmp, dest); err != nil {
		return b, err
	}
	os.Chtimes(dest, b.Time, b.Time) // see Backups
	if st, err := os.Stat(dest); err == nil {
		b.Size = st.Size()
	}
	// One that's in use, such as by a program that syncs the folder, goes next
	// time. That's no reason to call off whatever this backup was made for.
	if err := s.prune(name, b.File, keep); err != nil {
		log.Printf("old backups of %s: %v", name, err)
	}
	return b, nil
}

func writeZip(path string, files []worldFile, total int64, progress func(int), check func() error) (err error) {
	out, err := os.Create(path)
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, out.Close()) }()
	zw := zip.NewWriter(out)
	zw.RegisterCompressor(zip.Deflate, func(w io.Writer) (io.WriteCloser, error) { return flate.NewWriter(w, flate.BestSpeed) })
	var done int64
	for _, f := range files {
		if check != nil {
			if err := check(); err != nil {
				return err
			}
		}
		if err := addFile(zw, f); err != nil && !gone(f.path) {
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

// prune deletes all but the newest backups, never touching the ones to keep.
func (s Store) prune(name string, keep ...string) error {
	list, err := s.Backups(name)
	if err != nil {
		return err
	}
	for _, b := range list[min(len(list), KeepBackups):] {
		if !slices.Contains(keep, b.File) {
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
	defer os.RemoveAll(tmp)
	if err := s.unpackBackup(name, file, tmp, func(p int) { progress(p / 2) }); err != nil {
		return err
	}
	if _, err := s.backup(name, BeforeRestore, file, func(p int) { progress(50 + p/2) }, nil); err != nil {
		return fmt.Errorf("couldn't back up the current world, so nothing was changed: %w", err)
	}
	old := s.staging("old", name)
	if err := os.RemoveAll(old); err != nil {
		return err
	}
	if err := s.swap(name, tmp, old); err != nil {
		return err
	}
	os.RemoveAll(old) // can take a while, so not while holding the lock
	return nil
}

// swap puts a restored world in place, and the current one in old.
func (s Store) swap(name, tmp, old string) error {
	placing.Lock()
	defer placing.Unlock()
	// Players have the current address saved, so an older one mustn't return.
	var err error
	if s.readProps(name)[serverPort] != "" {
		err = setPort(tmp, s.Port(name))
	} else {
		err = s.keepPort(name, tmp) // the settings file is damaged, so the backup knows best
	}
	if err != nil {
		return err
	}
	// Nor should going back to a backup change the automatic ones.
	keep := s.Auto(name).Chosen
	if now, err := s.World(name); err == nil {
		keep = &AutoSettings{now.BackupFolder, now.BackupHours, now.BackupKeep}
	}
	if keep != nil {
		var w World
		if err := ReadJSON(filepath.Join(tmp, worldInfo), &w); err != nil {
			return err
		}
		w.BackupFolder, w.BackupHours, w.BackupKeep = keep.Folder, keep.Hours, keep.Keep
		if err := WriteJSON(filepath.Join(tmp, worldInfo), w); err != nil {
			return err
		}
	}
	if err := Rename(s.WorldDir(name), old); err != nil {
		return fmt.Errorf("the world's files are in use, so nothing was changed: %w", err)
	}
	if err := Rename(tmp, s.WorldDir(name)); err != nil {
		return errors.Join(err, Rename(old, s.WorldDir(name)))
	}
	return nil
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
				errs = errors.Join(errs, Rename(path, s.WorldDir(name)))
				continue
			}
		} else if !slices.ContainsFunc([]string{".new-", ".import-", ".restore-", ".deleted-", ".auto-"}, func(step string) bool { return strings.HasPrefix(e.Name(), step) }) {
			continue
		}
		errs = errors.Join(errs, os.RemoveAll(path))
	}
	return errors.Join(err, errs)
}
