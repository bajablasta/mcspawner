package supervisor

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"mcspawner/internal/store"
)

func TestAutoBackups(t *testing.T) {
	sv, s := running(t, "A", "B")
	folder := t.TempDir()
	count := func(name string) int {
		list, _ := filepath.Glob(filepath.Join(folder, name, "*_auto.zip"))
		return len(list)
	}
	for i, name := range []string{"A", "B"} {
		s[i].stdin = saver{s[i], sv}
		os.MkdirAll(filepath.Join(sv.store.WorldDir(name), "world"), 0o755)
		os.WriteFile(filepath.Join(sv.store.WorldDir(name), "world", "level.dat"), nil, 0o644)
		if got := ask(sv, Request{Op: "set", World: name, Key: store.BackupFolder, Value: folder}); got == "" || s[i].state.NeedsRestart {
			t.Error(got, s[i].state.NeedsRestart)
		}
	}
	if got := ask(sv, Request{Op: "set", World: "A", Key: store.BackupKeep, Value: "3"}); got != "Saved" || s[0].state.NeedsRestart {
		t.Error("asks for a restart:", got)
	}
	s[1].state.StartedAt = time.Now()
	sv.autoBackups().Wait()
	if count("A") != 1 || count("B") != 0 {
		t.Fatalf("A has %d, and B, which just started, %d", count("A"), count("B"))
	}
	if s[0].copying || s[0].state.Task != "" {
		t.Error("still holding off saving")
	}

	// One that can't be saved safely is reported, and not tried all the time.
	s[1].state.StartedAt, s[1].stdin = time.Time{}, nil
	sv.autoBackups().Wait()
	if count("B") != 0 || sv.store.Auto("B").Error == "" {
		t.Error("the failure isn't reported")
	}
	s[1].stdin = saver{s[1], sv}
	sv.autoBackups().Wait()
	if count("B") != 0 {
		t.Error("tried again right away")
	}
	delete(sv.retryAuto, "b")
	sv.autoBackups().Wait()
	if count("A") != 1 || count("B") != 1 || sv.store.Auto("B").Error != "" {
		t.Errorf("A has %d, B has %d, %q", count("A"), count("B"), sv.store.Auto("B").Error)
	}
}

// played makes a world that's due an automatic backup.
func played(t *testing.T, sv *supervisor, name, folder string) {
	t.Helper()
	os.MkdirAll(filepath.Join(sv.store.WorldDir(name), "world"), 0o755)
	os.WriteFile(filepath.Join(sv.store.WorldDir(name), "world", "level.dat"), []byte("x"), 0o644)
	if err := sv.store.Set(name, store.BackupFolder, folder); err != nil {
		t.Fatal(err)
	}
}

// deaf never says that it has saved.
type deaf struct{ asked chan struct{} }

func (deaf) Close() error { return nil }
func (d deaf) Write(b []byte) (int, error) {
	if strings.Contains(string(b), "save-all") {
		close(d.asked)
	}
	return len(b), nil
}

// Somebody who wants to stop a world comes before an automatic backup of it.
func TestAutoGivesWay(t *testing.T) {
	sv, s := running(t, "A")
	played(t, sv, "A", t.TempDir())
	in := deaf{make(chan struct{})}
	s[0].stdin = in
	all := sv.autoBackups()
	<-in.asked
	if got := ask(sv, Request{Op: "stop", World: "a"}); got != "" || s[0].state.Phase != Stopping {
		t.Errorf("%q, %s", got, s[0].state.Phase)
	}
	all.Wait()
	if sv.store.Auto("A").Error != "" || len(sv.retryAuto) != 0 {
		t.Error("counts as a failure")
	}
}

// A folder that doesn't answer only holds up itself, and not forever.
func TestStuckFolder(t *testing.T) {
	sv, s := running(t, "A", "B")
	good := t.TempDir()
	for i, name := range []string{"A", "B"} {
		s[i].stdin = saver{s[i], sv}
		played(t, sv, name, good)
	}
	a, _ := sv.store.World("A")
	sv.autos[autoKey(a)] = time.Now().Add(-2 * autoPatience)
	sv.autoBackups().Wait()
	if sv.store.Auto("A").Error == "" || sv.store.Auto("B").Time.IsZero() {
		t.Errorf("A: %+v, B: %+v", sv.store.Auto("A"), sv.store.Auto("B"))
	}
	for _, s := range s {
		s.state.Phase = Stopped
	}
	if sv.busy() {
		t.Error("keeps the supervisor from ending")
	}
	// Another folder works right away, and the old one's failure doesn't count.
	if got := ask(sv, Request{Op: "set", World: "A", Key: store.BackupFolder, Value: t.TempDir()}); !strings.HasPrefix(got, "Saved") {
		t.Fatal(got)
	}
	sv.autoFailed(a, errors.New("too late"))
	sv.autoBackups().Wait()
	if last := sv.store.Auto("A"); last.Error != "" || last.Time.IsZero() {
		t.Errorf("%+v", last)
	}
}

// Backing up by hand also puts a copy in the folder, listed only once.
func TestManualBackupIsCopied(t *testing.T) {
	sv, s := running(t, "A")
	s[0].stdin = saver{s[0], sv}
	folder := t.TempDir()
	played(t, sv, "A", folder)
	msg, err := sv.job(Request{Op: "backup", World: "A"})
	if err != nil || !strings.Contains(msg, "with a copy") {
		t.Fatal(msg, err)
	}
	w, _ := sv.store.World("A")
	if sv.store.AutoDue(w, time.Now().Add(24*time.Hour)) {
		t.Error("the same state would be copied again")
	}
	here, _ := sv.store.Backups("A")
	there, err := sv.store.AutoBackups("A")
	if err != nil || len(here) != 1 || len(there) != 1 || len(store.MergeBackups(here, there)) != 1 {
		t.Fatalf("%+v %+v %v", here, there, err)
	}
	// Once it's gone here, the copy can still be restored.
	os.Remove(filepath.Join(sv.store.BackupDir("A"), here[0].File))
	s[0].state.Phase = Stopped
	if err := sv.restore("A", there[0].File); err != nil {
		t.Error(err)
	}

	// Without the folder, there's still the one here.
	os.RemoveAll(folder)
	msg, err = sv.job(Request{Op: "backup", World: "A"})
	if err != nil || !strings.Contains(msg, "only on this computer") || sv.store.Auto("A").Error == "" {
		t.Error(msg, err)
	}
}

// A copy that had to wait mustn't push out a newer backup, or get lost.
func TestLateCopy(t *testing.T) {
	sv, s := running(t, "A")
	s[0].state.Phase = Stopped
	folder := t.TempDir()
	played(t, sv, "A", folder)
	w, _ := sv.store.World("A")
	level := filepath.Join(sv.store.WorldDir("A"), "world", "level.dat")
	early := time.Now().Add(-time.Hour)
	os.Chtimes(level, early, early)
	sv.autos[autoKey(w)] = time.Now() // an automatic one is on its way

	done := make(chan string)
	go func() {
		msg, _ := sv.job(Request{Op: "backup", World: "A"})
		done <- msg
	}()
	for list := []store.Backup(nil); len(list) == 0; time.Sleep(10 * time.Millisecond) {
		list, _ = sv.store.Backups("A")
	}
	for busy := true; busy; time.Sleep(10 * time.Millisecond) {
		sv.mu.Lock()
		busy = s[0].state.Task != ""
		sv.mu.Unlock()
	}
	sv.mu.Lock()
	delete(sv.autos, autoKey(w))
	if !sv.busy() {
		t.Error("could end before the copy is made")
	}
	sv.autos[autoKey(w)] = time.Now()
	sv.mu.Unlock()
	now := time.Now().Add(-time.Minute)
	os.Chtimes(level, now, now)
	file, saved, err := sv.store.PackAuto("A", func(int) {}, func() error { return nil })
	if err != nil {
		t.Fatal(err)
	}
	if err := sv.store.SendAuto(w, file, saved); err != nil {
		t.Fatal(err)
	}
	sv.mu.Lock()
	delete(sv.autos, autoKey(w))
	sv.mu.Unlock()
	if msg := <-done; !strings.Contains(msg, "already has a newer one") {
		t.Error(msg)
	}
	if list, _ := sv.store.AutoBackups("A"); len(list) != 1 || list[0].Kind != store.Auto || !sv.store.Auto("A").Saved.Equal(saved) {
		t.Errorf("%+v", list)
	}
	if left, _ := filepath.Glob(filepath.Join(sv.store.WorldsDir(), ".auto-*")); len(left) != 0 || len(sv.autos) != 0 {
		t.Error("left behind:", left, sv.autos)
	}
}

func TestCopyToStuckFolder(t *testing.T) {
	sv, s := running(t, "A")
	s[0].state.Phase = Stopped
	played(t, sv, "A", t.TempDir())
	w, _ := sv.store.World("A")
	sv.autos[autoKey(w)] = time.Now().Add(-2 * autoPatience)
	msg, err := sv.job(Request{Op: "backup", World: "A"})
	if err != nil || !strings.Contains(msg, "isn't responding") || sv.store.Auto("A").Error == "" {
		t.Error(msg, err)
	}
	if len(sv.autos) != 1 {
		t.Error("the stuck one isn't known any more, or the copy still is")
	}
}
