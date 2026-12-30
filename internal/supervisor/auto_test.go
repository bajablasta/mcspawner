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
