package store

import (
	"errors"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
)

// Settings for a world's automatic backups. Like Memory, they're kept outside
// server.properties.
const (
	BackupFolder = "backup-folder" // such as one that a cloud storage app syncs
	BackupHours  = "backup-hours"  // the least time between them
	BackupKeep   = "backup-keep"   // how many stay in the folder
)

const (
	DefaultBackupHours = 3
	DefaultBackupKeep  = 1
)

// IsBackup reports whether a setting is about automatic backups.
func IsBackup(key string) bool { return key == BackupFolder || key == BackupHours || key == BackupKeep }

// AutoBackup is how a world's automatic backups have been going.
type AutoBackup struct {
	Folder string    `json:"folder,omitempty"` // where the last one that worked went
	Time   time.Time `json:"time,omitzero"`
	Saved  time.Time `json:"saved,omitzero"` // when the world in it was last saved
	Error  string    `json:"error,omitempty"`
	// Dirs is which part of each folder is this world's own, since worlds can
	// share a folder, and a world can have the name of an older one.
	Dirs map[string]string `json:"dirs,omitempty"`
	// Chosen repeats the settings, for when the world's own file is damaged.
	Chosen *AutoSettings `json:"chosen,omitempty"`
}

type AutoSettings struct {
	Folder string `json:"folder"`
	Hours  int    `json:"hours"`
	Keep   int    `json:"keep"`
}

func (s Store) autoFile() string { return filepath.Join(s.Root, "auto.json") }

func (s Store) autos() map[string]AutoBackup {
	all := map[string]AutoBackup{}
	if ReadJSON(s.autoFile(), &all) != nil || all == nil {
		return map[string]AutoBackup{} // at worst, there's one backup too many
	}
	return all
}

func (s Store) Auto(name string) AutoBackup { return s.autos()[strings.ToLower(name)] }

// autoLock is held while the file is changed.
var autoLock sync.Mutex

func (s Store) changeAuto(name string, change func(*AutoBackup)) error {
	autoLock.Lock()
	defer autoLock.Unlock()
	all := s.autos()
	d := all[strings.ToLower(name)]
	change(&d)
	all[strings.ToLower(name)] = d
	return WriteJSON(s.autoFile(), all)
}

// moveAuto goes along with a world's backups when they're moved. Whatever was
// known under the new name is forgotten.
func (s Store) moveAuto(from, to string) error {
	autoLock.Lock()
	defer autoLock.Unlock()
	from, to = strings.ToLower(from), strings.ToLower(to)
	all := s.autos()
	d, ok := all[from]
	if _, had := all[to]; !ok && !had || from == to {
		return nil
	}
	delete(all, from)
	delete(all, to)
	if ok {
		all[to] = d
	}
	return WriteJSON(s.autoFile(), all)
}

// forgetAuto is for a new world, which may have the name of an older one.
func (s Store) forgetAuto(name string) error { return s.moveAuto("", name) }

// autoPlaces are the folders a world's automatic backups may be in, with its
// own part of each. The last one that worked stays in when another is chosen,
// when they're turned off, and when the world is damaged.
func (s Store) autoPlaces(name string) map[string]string {
	d := s.Auto(name)
	out := map[string]string{}
	add := func(folder string) {
		if dir := d.Dirs[folder]; dir != "" {
			out[folder] = dir
		}
	}
	add(d.Folder)
	if w, err := s.World(name); err == nil {
		add(w.BackupFolder)
	}
	return out
}

// AutoBackups lists a world's automatic backups. The folder may be on a drive
// that takes long to answer, or that isn't there. With an error, the list has
// what could be found.
func (s Store) AutoBackups(name string) (list []Backup, err error) {
	for folder, dir := range s.autoPlaces(name) {
		if e := checkFolder(folder); e != nil {
			err = errors.Join(err, e)
			continue
		}
		found, e := listAutos(dir)
		list, err = append(list, found...), errors.Join(err, e)
	}
	return list, err
}

func listAutos(dir string) ([]Backup, error) {
	list, err := listBackups(dir)
	return slices.DeleteFunc(list, func(b Backup) bool { return b.Kind != Auto && b.Kind != ManualCopy }), err
}

// MergeBackups puts automatic backups between a world's others, newest first.
func MergeBackups(list, autos []Backup) []Backup {
	out := slices.Clone(list)
	for _, b := range autos {
		file := strings.Replace(b.File, ManualCopy, Manual, 1) // what it's a copy of, if it is one
		if !slices.ContainsFunc(list, func(have Backup) bool { return have.File == b.File || have.File == file }) {
			out = append(out, b)
		}
	}
	slices.SortStableFunc(out, func(a, b Backup) int { return b.Time.Compare(a.Time) })
	return out
}

// backupFile finds one of a world's backups, automatic or not.
func (s Store) backupFile(name, file string) string {
	here := filepath.Join(s.BackupDir(name), file)
	if !strings.HasSuffix(file, "_"+Auto+".zip") || !gone(here) {
		return here
	}
	for _, dir := range s.autoPlaces(name) {
		if path := filepath.Join(dir, file); !gone(path) {
			return path
		}
	}
	return here
}

// AutoFailed remembers why there's no backup yet, for people to see.
func (s Store) AutoFailed(name string, why error) error {
	return s.changeAuto(name, func(d *AutoBackup) { d.Error = why.Error() })
}

// LastSaved is when Minecraft last saved a world.
func (s Store) LastSaved(name string) (time.Time, error) {
	info, err := os.Stat(filepath.Join(s.WorldDir(name), "world", "level.dat"))
	if err != nil {
		return time.Time{}, err
	}
	return info.ModTime(), nil
}

// AutoDue reports whether a world should be backed up to its folder now:
// every few hours at most, and only if it has been saved since the last time.
func (s Store) AutoDue(w World, now time.Time) bool {
	if w.BackupFolder == "" {
		return false
	}
	saved, err := s.LastSaved(w.Name)
	if err != nil {
		return false // never started
	}
	last := s.Auto(w.Name)
	if last.Folder != w.BackupFolder {
		return true
	}
	// Abs, so that a clock that was wrong for a while can't hold it up for long.
	return now.Sub(last.Time).Abs() >= time.Duration(w.BackupHours)*time.Hour && !last.Saved.Equal(saved)
}

// AutoMissing reports whether a world that isn't due has no backup in its
// folder after all, such as when somebody emptied it. Like AutoBackups, it can
// take long.
func (s Store) AutoMissing(w World) bool {
	if _, err := s.LastSaved(w.Name); err != nil || w.BackupFolder == "" {
		return false
	}
	list, err := listAutos(s.Auto(w.Name).Dirs[w.BackupFolder])
	return err != nil || len(list) == 0 // trying again tells what's wrong
}

// PackAuto archives a world into a temporary file, which SendAuto moves on.
// They're separate because a synced folder can be slow, and a running world
// mustn't have to hold off saving for that long. It ends early if check fails.
func (s Store) PackAuto(name string, progress func(int), check func() error) (file string, saved time.Time, err error) {
	if saved, err = s.LastSaved(name); err != nil {
		return "", saved, err
	}
	files, total, err := listFiles(s.WorldDir(name), notBackedUp)
	if err != nil {
		return "", saved, err
	}
	// An earlier one may still be on its way to a slow folder.
	file = s.autoStaging(name)
	err = writeZip(file, files, total, progress, check)
	if err == nil {
		err = check()
	}
	if err != nil {
		os.Remove(file)
		return "", saved, err
	}
	return file, saved, nil
}

func (s Store) autoStaging(name string) string {
	return s.staging("auto-"+strconv.FormatInt(time.Now().UnixNano(), 36), name)
}

// SendAuto puts what PackAuto made in the world's folder, and then removes
// the oldest ones there.
func (s Store) SendAuto(w World, file string, saved time.Time) error {
	defer os.Remove(file)
	now := time.Now().Truncate(time.Second)
	return s.send(w, file, now.Format(stampLayout)+"_"+Auto+".zip", now, saved)
}

// PackCopy gets a manual backup ready for SendCopy. On Windows, reading it where
// it is would keep its folder from being renamed, for as long as sending takes.
func (s Store) PackCopy(name string, b Backup) (file string, err error) {
	file = s.autoStaging(name)
	if err := copyFile(filepath.Join(s.BackupDir(name), b.File), file); err != nil {
		os.Remove(file)
		return "", err
	}
	return file, nil
}

// ErrNewer means that a later state of the world is in its folder already.
var ErrNewer = errors.New("a newer backup is already there")

// SendCopy also puts a manual backup in the world's folder. There it counts as
// one of the automatic ones.
func (s Store) SendCopy(w World, file string, b Backup, saved time.Time) error {
	defer os.Remove(file)
	// It may have had to wait, and mustn't take the place of a newer one.
	last := s.Auto(w.Name)
	if last.Folder == w.BackupFolder && last.Saved.After(saved) && !last.Saved.After(time.Now()) {
		return ErrNewer
	}
	return s.send(w, file, strings.Replace(b.File, Manual, ManualCopy, 1), b.Time, saved)
}

func (s Store) send(w World, file, name string, made, saved time.Time) error {
	// Not created if it's missing: the drive may just not be connected.
	if err := checkFolder(w.BackupFolder); err != nil {
		return err
	}
	dir, err := s.ownAutoDir(w)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	dest := filepath.Join(dir, name)
	part := filepath.Join(dir, "unfinished.part")
	defer os.Remove(part)
	if err := copyFile(file, part); err != nil {
		return err
	}
	if err := Rename(part, dest); err != nil {
		return err
	}
	// The world may have been given another folder meanwhile, or deleted.
	if now, err := s.World(w.Name); err != nil || now.BackupFolder != w.BackupFolder || s.Auto(w.Name).Dirs[w.BackupFolder] != dir {
		return nil
	}
	if err := s.changeAuto(w.Name, func(d *AutoBackup) {
		d.Folder, d.Time, d.Saved, d.Error = w.BackupFolder, made, saved, ""
	}); err != nil {
		return err
	}
	// The new one is safe by now, so trouble with old ones can wait.
	if err := pruneAuto(dir, name, w.BackupKeep); err != nil {
		log.Printf("old automatic backups of %s: %v", w.Name, err)
	}
	return nil
}

// ownAutoDir is the world's part of its folder. The first time, that's one
// without backups in it, since those would be another world's.
func (s Store) ownAutoDir(w World) (string, error) {
	if dir := s.Auto(w.Name).Dirs[w.BackupFolder]; dir != "" {
		return dir, nil
	}
	for i := 1; ; i++ {
		dir := filepath.Join(w.BackupFolder, w.Name)
		if i > 1 {
			dir += fmt.Sprintf("~%d", i)
		}
		if list, err := listAutos(dir); err != nil {
			return "", err
		} else if len(list) > 0 {
			continue
		}
		return dir, s.changeAuto(w.Name, func(d *AutoBackup) {
			if d.Dirs == nil {
				d.Dirs = map[string]string{}
			}
			d.Dirs[w.BackupFolder] = dir
		})
	}
}

// pruneAuto keeps the newest backups. The one just made always stays, even if
// a wrong clock gave others a later date.
func pruneAuto(dir, made string, keep int) error {
	list, err := listAutos(dir)
	kept := 1
	for _, b := range list {
		if b.File == made {
			continue
		}
		if kept++; kept > keep {
			err = errors.Join(err, os.Remove(filepath.Join(dir, b.File)))
		}
	}
	return err
}

func checkFolder(path string) error {
	info, err := os.Stat(path)
	if errors.Is(err, os.ErrNotExist) || err == nil && !info.IsDir() {
		return fmt.Errorf("there's no folder at %s", path)
	}
	return err
}

// CheckBackupFolder refuses places where automatic backups would do no good.
// It can take long if the folder is on a network drive.
func (s Store) CheckBackupFolder(path string) error {
	if path == "" {
		return nil // off
	}
	if !filepath.IsAbs(path) {
		return errors.New("the backup folder has to be a full path")
	}
	if err := checkFolder(path); err != nil {
		return err
	}
	// Compared as files, since a path can be spelled in many ways.
	root, err := os.Stat(s.Root)
	if err != nil {
		return err
	}
	for dir := path; ; dir = filepath.Dir(dir) {
		if info, err := os.Stat(dir); err == nil && os.SameFile(info, root) {
			return fmt.Errorf("pick a folder outside %s, which holds the worlds themselves", s.Root)
		}
		if dir == filepath.Dir(dir) {
			return nil
		}
	}
}
