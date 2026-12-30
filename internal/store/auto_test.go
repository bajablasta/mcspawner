package store

import (
	"errors"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"
)

func autoWorld(t *testing.T) (s Store, folder, level string) {
	s, folder = Store{Root: t.TempDir()}, t.TempDir()
	if err := s.CreateWorld("W", "1.21"); err != nil {
		t.Fatal(err)
	}
	if err := s.Set("W", BackupFolder, folder); err != nil {
		t.Fatal(err)
	}
	return s, folder, filepath.Join(s.WorldDir("W"), "world", "level.dat")
}

func always() error { return nil }

func sendAuto(t *testing.T, s Store) {
	t.Helper()
	w, _ := s.World("W") // with its own capitals, which matter on Linux
	file, saved, err := s.PackAuto(w.Name, quiet, always)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.SendAuto(w, file, saved); err != nil {
		t.Fatal(err)
	}
	if !gone(file) {
		t.Error("left the temporary file")
	}
}

func TestAutoDue(t *testing.T) {
	s, _, level := autoWorld(t)
	due := func(at time.Time) bool { w, _ := s.World("W"); return s.AutoDue(w, at) }
	now := time.Now()
	if due(now) {
		t.Error("due before it was ever started")
	}
	write(t, level, "one")
	if !due(now) {
		t.Error("the first isn't due")
	}
	sendAuto(t, s)
	tomorrow := now.AddDate(0, 0, 1)
	if due(tomorrow) {
		t.Error("due without a change")
	}
	os.Chtimes(level, now, now.Add(time.Hour))
	if due(s.Auto("W").Time.Add(DefaultBackupHours*time.Hour - time.Second)) {
		t.Error("due again too soon")
	}
	if !due(s.Auto("W").Time.Add(DefaultBackupHours * time.Hour)) {
		t.Error("not due after a change")
	}
	s.Set("W", BackupHours, "6")
	if due(s.Auto("W").Time.Add(4*time.Hour)) || !due(s.Auto("W").Time.Add(6*time.Hour)) {
		t.Error("goes by another time than the one set")
	}
	if err := s.Set("W", BackupFolder, t.TempDir()); err != nil || !due(now) {
		t.Error("not due for a new folder", err)
	}
	s.AutoFailed("W", errors.New("no"))
	if !due(now) || s.Auto("W").Error != "no" {
		t.Error("a failure counts as a backup")
	}
	sendAuto(t, s)
	if due(now) || s.Auto("W").Error != "" {
		t.Error("the failure is still there")
	}
	s.Set("W", BackupFolder, "")
	if due(tomorrow) {
		t.Error("due while off")
	}
}

func TestAutoKeepsNewestAndOtherFiles(t *testing.T) {
	s, folder, level := autoWorld(t)
	write(t, level, "x")
	sendAuto(t, s) // makes the folder its own
	dir := filepath.Join(folder, "W")
	for i := range 9 {
		write(t, filepath.Join(dir, time.Now().AddDate(0, 0, -20-i).Format(stampLayout)+"_auto.zip"), "z")
	}
	mine := []string{filepath.Join(dir, "2020-01-01_00-00-00_manual.zip"), filepath.Join(dir, "notes.txt")}
	for _, f := range mine {
		write(t, f, "mine")
	}
	if err := s.Set("W", BackupKeep, "4"); err != nil || s.Set("W", BackupKeep, "0") == nil || s.Set("W", BackupHours, "x") == nil {
		t.Error("wrong limits", err)
	}
	sendAuto(t, s)
	list, _ := listBackups(dir)
	if len(list) != 4+1 || list[0].Size < 10 {
		t.Errorf("%d backups: %+v", len(list), list)
	}
	for _, f := range mine {
		if gone(f) {
			t.Errorf("deleted %s", f)
		}
	}
}

// Automatic backups are listed with the others and restored the same way, even
// for a damaged world, which can't say where they are.
func TestRestoreAuto(t *testing.T) {
	s, _, level := autoWorld(t)
	write(t, level, "x")
	s.Backup("W", Manual, quiet, nil)
	sendAuto(t, s)
	write(t, level, "y")
	write(t, s.worldFile("W"), "")
	autos, err := s.AutoBackups("W")
	list, _ := s.Backups("W")
	list = MergeBackups(list, autos)
	i := slices.IndexFunc(list, func(b Backup) bool { return b.Kind == Auto })
	if err != nil || len(list) != 2 || i < 0 {
		t.Fatalf("%+v %v", list, err)
	}
	if err := s.Restore("W", list[i].File, quiet); err != nil || read(t, level) != "x" {
		t.Error("not restored", err)
	}
	if list, _ := s.Backups("W"); len(list) != 2 { // the manual one, and from before the restore
		t.Errorf("%d backups here", len(list))
	}
}

// A new world mustn't offer the backups of an older one with its name.
func TestNewWorldForgetsAuto(t *testing.T) {
	s, folder, level := autoWorld(t)
	write(t, level, "x")
	sendAuto(t, s)
	if err := s.Delete("W", quiet); err != nil {
		t.Fatal(err)
	}
	if err := s.CreateWorld("w", "1.21"); err != nil {
		t.Fatal(err)
	}
	if list, _ := s.AutoBackups("w"); len(list) != 0 {
		t.Errorf("%+v", list)
	}
	// In the same folder, the two stay apart.
	s.Set("w", BackupFolder, folder)
	write(t, filepath.Join(s.WorldDir("w"), "world", "level.dat"), "new")
	sendAuto(t, s)
	if list, _ := s.AutoBackups("w"); len(list) != 1 {
		t.Errorf("the new world has %+v", list)
	}
	if list, _ := listAutos(filepath.Join(folder, "W")); len(list) != 1 {
		t.Errorf("the old world has %+v", list)
	}
	// The old one finds its own again when it comes back.
	deleted := s.DeletedWorlds()
	if err := s.Undelete(deleted[0].Dir, "Back", quiet); err != nil {
		t.Fatal(err)
	}
	if got := s.Auto("Back").Dirs[folder]; got != filepath.Join(folder, "W") {
		t.Errorf("came back with %q", got)
	}
}

func TestAutoFolderMissing(t *testing.T) {
	s, folder, level := autoWorld(t)
	write(t, level, "x")
	os.Remove(folder)
	file, saved, err := s.PackAuto("W", quiet, always)
	if err != nil {
		t.Fatal(err)
	}
	w, _ := s.World("W")
	if s.SendAuto(w, file, saved) == nil || !gone(folder) || !gone(file) {
		t.Error("made up a folder, or left the temporary file")
	}
}

func TestBackupFolderChecks(t *testing.T) {
	s, folder, _ := autoWorld(t)
	file := filepath.Join(folder, "file")
	write(t, file, "")
	for _, bad := range []string{"relative", filepath.Join(folder, "missing"), file, s.Root, s.WorldDir("W")} {
		if s.CheckBackupFolder(bad) == nil {
			t.Errorf("accepted %s", bad)
		}
	}
	if err := s.CheckBackupFolder(folder); err != nil {
		t.Error(err)
	}
}

// Backups from before the folder was set mustn't turn automatic backups off.
func TestRestoreKeepsBackupFolder(t *testing.T) {
	s, folder, _ := autoWorld(t)
	s.Set("W", BackupFolder, "")
	b, err := s.Backup("W", Manual, quiet, nil)
	if err != nil {
		t.Fatal(err)
	}
	s.Set("W", BackupFolder, folder)
	for _, damaged := range []bool{false, true} {
		if damaged {
			write(t, s.worldFile("W"), "")
		}
		if err := s.Restore("W", b.File, quiet); err != nil {
			t.Fatal(err)
		}
		if w, _ := s.World("W"); w.BackupFolder != folder {
			t.Errorf("damaged: %v, now %q", damaged, w.BackupFolder)
		}
	}
}

// A clock that was wrong once mustn't cost the backup that was just made.
func TestAutoKeepsTheNewOne(t *testing.T) {
	s, folder, level := autoWorld(t)
	write(t, level, "x")
	sendAuto(t, s)
	dir := filepath.Join(folder, "W")
	first, _ := listAutos(dir)
	future := time.Now().AddDate(1, 0, 0)
	late := filepath.Join(dir, future.Format(stampLayout)+"_auto.zip")
	if err := os.Rename(filepath.Join(dir, first[0].File), late); err != nil {
		t.Fatal(err)
	}
	os.Chtimes(late, future, future)
	sendAuto(t, s)
	if list, _ := listAutos(dir); len(list) != 1 || list[0].Time.After(time.Now()) {
		t.Errorf("%+v", list)
	}
}

func TestAutoMissing(t *testing.T) {
	s, folder, level := autoWorld(t)
	write(t, level, "x")
	sendAuto(t, s)
	w, _ := s.World("W")
	if s.AutoMissing(w) {
		t.Error("missing right after it was made")
	}
	list, _ := s.AutoBackups("W")
	os.Remove(filepath.Join(folder, "W", list[0].File))
	if !s.AutoMissing(w) {
		t.Error("nobody notices that it's gone")
	}
	s.Set("W", BackupFolder, folder)
	if !s.AutoDue(w, time.Now()) {
		t.Error("choosing the folder again doesn't start over")
	}
}

// The old folder's backups stay in reach until the new one has some.
func TestNewFolderKeepsOldBackups(t *testing.T) {
	s, _, level := autoWorld(t)
	write(t, level, "x")
	sendAuto(t, s)
	s.Set("W", BackupFolder, t.TempDir())
	list, err := s.AutoBackups("W")
	if err != nil || len(list) != 1 {
		t.Fatalf("%+v %v", list, err)
	}
	if err := s.Restore("W", list[0].File, quiet); err != nil {
		t.Error(err)
	}
}

func TestAutoBackupsSaysWhatIsMissing(t *testing.T) {
	s, folder, level := autoWorld(t)
	write(t, level, "x")
	sendAuto(t, s)
	os.Rename(folder, folder+"-away")
	defer os.Rename(folder+"-away", folder)
	if _, err := s.AutoBackups("W"); err == nil {
		t.Error("says nothing")
	}
}
