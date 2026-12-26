package supervisor

import (
	"bytes"
	"os"
	"strings"
	"testing"

	"mcspawner/internal/store"
)

type fakeStdin struct{ bytes.Buffer }

func (*fakeStdin) Close() error { return nil }

// running sets up worlds that look like they're running, on their own ports.
func running(t *testing.T, names ...string) (*supervisor, []*server) {
	sv := newSupervisor(store.Store{Root: t.TempDir()}, nil)
	var out []*server
	for _, name := range names {
		if err := sv.store.CreateWorld(name, "1.21"); err != nil {
			t.Fatal(err)
		}
		s := sv.server(name)
		s.state = State{Phase: Running, World: name, Port: sv.store.Port(name)}
		s.stdin = &fakeStdin{}
		out = append(out, s)
	}
	return sv, out
}

func ask(sv *supervisor, r Request) string {
	msg, err := sv.do(r)
	if err != nil {
		return err.Error()
	}
	return msg
}

// A restart that can't work must leave the world running.
func TestRestartChecksPortFirst(t *testing.T) {
	sv, s := running(t, "A", "B")
	ask(sv, Request{Op: "set", World: "A", Key: "server-port", Value: "25600"})
	ask(sv, Request{Op: "set", World: "B", Key: "server-port", Value: "25565"}) // A still has it
	if got := ask(sv, Request{Op: "restart", World: "B"}); !strings.Contains(got, "A is already using port 25565") {
		t.Fatal(got)
	}
	if s[1].state.Phase != Running || s[1].stdin.(*fakeStdin).Len() > 0 {
		t.Fatal("stopped anyway")
	}
	if got := ask(sv, Request{Op: "restart", World: "A"}); got != "" || !s[0].state.Restarting {
		t.Fatal(got)
	}
}

func TestStopCancelsRestart(t *testing.T) {
	sv, s := running(t, "A")
	ask(sv, Request{Op: "restart", World: "A"})
	if ask(sv, Request{Op: "stop", World: "A"}); s[0].state.Restarting {
		t.Fatal("still says it will restart")
	}
	s[0].finish(nil)
	if s[0].state.Phase != Stopped || s[0].state.Restarting {
		t.Fatalf("%+v", s[0].state)
	}
}

func TestPortSettings(t *testing.T) {
	sv, s := running(t, "A")
	set := Request{Op: "set", World: "A", Key: "server-port", Value: "25600"}
	for _, p := range []Phase{Preparing, Starting} {
		s[0].state.Phase = p
		if got := ask(sv, set); !strings.Contains(got, "is starting") {
			t.Errorf("%s: %q", p, got)
		}
	}
	s[0].state.Phase = Running
	if got := ask(sv, set); !strings.HasPrefix(got, "Saved") {
		t.Error(got)
	}
	if s[0].state.Port != 25565 {
		t.Error("shows a port it isn't using yet")
	}
}

func TestExportNameTaken(t *testing.T) {
	sv, _ := running(t, "A")
	sv.exporting["copy"] = true
	if _, err := sv.export("A", "Copy"); err == nil || !strings.Contains(err.Error(), "another world is being exported") {
		t.Fatal(err)
	}
	if !sv.exporting["copy"] {
		t.Fatal("forgot about the other export")
	}
}

func TestDeleteClearsConsole(t *testing.T) {
	sv, s := running(t, "A")
	s[0].state.Phase = Stopped
	out := make(chan Event, 100)
	sv.clients[out] = struct{}{}
	if err := sv.delete("A"); err != nil {
		t.Fatal(err)
	}
	for len(out) > 0 {
		if ev := <-out; ev.Reset && ev.World == "A" {
			return
		}
	}
	t.Fatal("open windows keep the old console")
}

func TestUnpacked(t *testing.T) {
	for line, want := range map[string]bool{
		"Unpacking 26.4.1/server-26.4.1.jar (versions:26.4.1) to versions/x.jar": false,
		"WARNING: A terminally deprecated method in sun.misc.Unsafe":             false,
		"Starting net.minecraft.server.Main":                                     true,
		"[12:00:00] [main/INFO]: Loading":                                        true,
		"2013-12-31 12:00:00 [INFO] Starting minecraft server version 1.6.4":     true,
	} {
		if unpackedRe.MatchString(line) != want {
			t.Error(line)
		}
	}
}

// A running world has to stay under control whatever happens to its folder.
func TestDamagedFolder(t *testing.T) {
	sv, s := running(t, "A")
	os.Remove(sv.store.WorldDir("A") + "/mcsm.json")
	if got := ask(sv, Request{Op: "restart", World: "A"}); got == "" || s[0].state.Phase != Running {
		t.Error("stopped a world that couldn't start again")
	}
	if got := ask(sv, Request{Op: "stop", World: "a"}); got != "" || s[0].state.Phase != Stopping {
		t.Error(got)
	}
}

func TestFailedCreateKeepsName(t *testing.T) {
	sv, s := running(t, "Smoke")
	s[0].state = State{Phase: Stopped, World: "Smoke"}
	if err := sv.create(Request{World: "smoke"}); err == nil || s[0].state.World != "Smoke" {
		t.Error(err, s[0].state.World)
	}
}

func TestSetTellsEveryone(t *testing.T) {
	sv, _ := running(t, "A")
	out := make(chan Event, 10)
	sv.clients[out] = struct{}{}
	ask(sv, Request{Op: "set", World: "A", Key: "server-port", Value: "25580"})
	if ev := <-out; !ev.Reload {
		t.Fatalf("%+v", ev)
	}
}

func TestSavedMessage(t *testing.T) {
	for _, line := range []string{"[12:00:00] [Server thread/INFO]: Saved the game", "[12:00:00] [Server thread/INFO]: Saved the world"} { // 1.12.2 and older
		if !savedRe.MatchString(line) {
			t.Error(line)
		}
	}
	if savedRe.MatchString("[12:00:00] [Server thread/INFO]: <Bob> Saved the world") {
		t.Error("believes a player")
	}
}

// If this supervisor dies while a server holds off saving, the next one has
// to know.
func TestHoldingOffIsRecorded(t *testing.T) {
	sv, s := running(t, "A")
	p, err := openProcess(os.Getpid())
	if err != nil {
		t.Fatal(err)
	}
	defer p.close()
	s[0].proc = p
	held := func() bool { list := sv.store.Running(); return len(list) == 1 && list[0].NotSaving }
	s[0].stdin = saver{s[0], sv}
	if err := sv.whileQuiet("Backing up", "A", func(store.World, func(int), func() error) error {
		if !held() {
			t.Error("not recorded")
		}
		return nil
	}); err != nil || held() {
		t.Fatal("still recorded", err)
	}

	list := sv.store.Running()
	list[0].NotSaving = true
	sv.store.SaveRunning(list)
	next := newSupervisor(sv.store, nil)
	next.reattach()
	next.mu.Lock()
	defer next.mu.Unlock()
	if st := next.server("A").state; !st.NotSaving || !held() {
		t.Fatalf("%+v", st)
	}
}

// saver answers as soon as it's told to save.
type saver struct {
	s  *server
	sv *supervisor
}

func (saver) Close() error { return nil }

func (w saver) Write(b []byte) (int, error) { // called with the lock held
	if strings.Contains(string(b), "save-all") {
		close(w.s.saved)
		w.s.saved = nil
	}
	return len(b), nil
}

func TestDisallowDeops(t *testing.T) {
	sv, s := running(t, "A")
	me, bob := store.Player{UUID: "1", Name: "Me"}, store.Player{UUID: "2", Name: "Bob"}
	sv.store.SaveConfig(store.Config{Owner: me})
	sv.store.Allow("A", me, bob)
	os.WriteFile(sv.store.WorldDir("A")+"/ops.json", []byte(`[{"uuid":"2","name":"Bob","level":4}]`), 0o644)
	in := &obeying{sv: sv, bob: bob}
	s[0].stdin = in
	if _, err := sv.allow("A", "bob", false); err != nil || in.said != "deop Bob\nwhitelist remove Bob\n" {
		t.Fatalf("%q %v", in.said, err)
	}
}

type obeying struct {
	sv   *supervisor
	bob  store.Player
	said string
}

func (*obeying) Close() error { return nil }

func (o *obeying) Write(b []byte) (int, error) {
	o.said += string(b)
	return len(b), o.sv.store.Disallow("A", o.bob)
}

func TestRestoreDamaged(t *testing.T) {
	sv, s := running(t, "A")
	s[0].state.Phase = Stopped
	b, err := sv.backup("A")
	if err != nil {
		t.Fatal(err)
	}
	os.WriteFile(sv.store.WorldDir("A")+"/mcsm.json", nil, 0o644)
	if _, _, err := sv.claim("A", "Updating", "updating"); err == nil {
		t.Error("updates a damaged world")
	}
	if err := sv.restore("a", b.File); err != nil {
		t.Fatal(err)
	}
	if _, err := sv.store.World("A"); err != nil {
		t.Fatal(err)
	}
}

func TestSavingProblem(t *testing.T) {
	for version, want := range map[string]string{"26.4.1": "Restart it now", "1.9.4": "Restart it now", "1.8.9": "/save-on", "1.7.10": "/save-on", "14w30a": "/save-on"} {
		if got := (State{Version: version, NotSaving: true}).SavingProblem(); !strings.Contains(got, want) {
			t.Errorf("%s: %s", version, got)
		}
	}
	if (State{Version: "1.8.9"}).SavingProblem() != "" {
		t.Error("complains about nothing")
	}
}
