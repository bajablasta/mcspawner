package supervisor

import (
	"encoding/json"
	"net"
	"os"
	"strings"
	"testing"
	"time"

	"mcspawner/internal/store"
)

// oldSupervisor plays a supervisor of an earlier build.
func oldSupervisor(reply Event) net.Conn {
	client, server := net.Pipe()
	go func() {
		enc, dec := json.NewEncoder(server), json.NewDecoder(server)
		enc.Encode(Event{Protocol: several - 1, Reset: true, Log: []string{"hi"}})
		var r Request
		dec.Decode(&r)
		enc.Encode(Event{State: &State{Phase: Running, World: "W"}})
		reply.Reply = r.ID
		enc.Encode(reply)
		dec.Decode(&r)
		enc.Encode(Event{Reply: r.ID, Message: "done"})
	}()
	return client
}

func TestGreetOlderBuild(t *testing.T) {
	if c, retired, err := greet(oldSupervisor(Event{})); c != nil || !retired || err != nil {
		t.Fatalf("%v %v %v", c, retired, err)
	}
	// One that's busy keeps working, and nothing it said is lost.
	c, retired, err := greet(oldSupervisor(Event{Error: "still in use"}))
	if retired || err != nil {
		t.Fatal(retired, err)
	}
	// It didn't say which world its log was from, or when it was up to date.
	if ev := next(t, c); ev.Protocol != several-1 {
		t.Fatalf("%+v", ev)
	}
	if ev := next(t, c); ev.State == nil || ev.State.World != "W" {
		t.Fatalf("%+v", ev)
	}
	if ev := next(t, c); ev.World != "W" || !ev.Reset || len(ev.Log) != 1 {
		t.Fatalf("%+v", ev)
	}
	if ev := next(t, c); !ev.Ready || !c.Old() {
		t.Fatalf("%+v", ev)
	}
	id, _ := c.Send(Request{Op: "stop"})
	if ev := next(t, c); ev.Reply != id || ev.Message != "done" {
		t.Fatalf("%+v", ev)
	}
}

func TestRetireOnlyWhenIdle(t *testing.T) {
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	sv := newSupervisor(store.Store{Root: t.TempDir()}, l)
	sv.clients[make(chan Event)] = struct{}{}
	sv.server("Idle")
	w := sv.server("W")
	for _, busy := range []State{{Phase: Running}, {Phase: Stopped, Task: "Backing up W"}} {
		if w.state = busy; sv.retire() == nil {
			t.Fatalf("retired while %+v", busy)
		}
	}
	w.state = State{Phase: Stopped}
	other := make(chan Event)
	sv.clients[other] = struct{}{}
	if sv.retire() == nil {
		t.Fatal("retired with another window open")
	}
	delete(sv.clients, other)
	if err := sv.retire(); err != nil {
		t.Fatal(err)
	}
}

func TestPortClashes(t *testing.T) {
	s := store.Store{Root: t.TempDir()}
	sv := newSupervisor(s, nil)
	for _, w := range []string{"A", "B"} {
		s.CreateWorld(w, "1.21")
	}
	a := sv.server("A")
	a.state = State{Phase: Running, World: "A", Port: 25565}
	if err := sv.checkPorts("B", s.Port("B"), s.ExtraPorts("B")); err != nil {
		t.Fatal(err)
	}
	// What counts is the port A really has, not one it will have after a restart.
	s.Set("A", "server-port", "25600")
	if err := sv.checkPorts("B", 25565, s.ExtraPorts("B")); err == nil || !strings.Contains(err.Error(), "A is already using port 25565") {
		t.Fatal(err)
	}
	if err := sv.checkPorts("B", 25600, s.ExtraPorts("B")); err != nil {
		t.Fatal(err)
	}
	// The same goes for its other ports.
	os.WriteFile(s.WorldDir("B")+"/server.properties", []byte("enable-rcon=true\nrcon.port=25575\n"), 0o644)
	a.extra = map[string]int{"rcon.port": 25575}
	if sv.checkPorts("B", 25566, s.ExtraPorts("B")) == nil {
		t.Fatal("both use the same port for remote control")
	}
}

func TestMemoryWarning(t *testing.T) {
	s := store.Store{Root: t.TempDir()}
	s.CreateWorld("A", "1.21")
	s.CreateWorld("B", "1.21") // 4 GB each
	running := []State{{Phase: Running, World: "A"}}
	if w := memoryWarning(s, running, "B", 16<<30); w != "" {
		t.Error(w)
	}
	if w := memoryWarning(s, running, "B", 6<<30); !strings.Contains(w, "up to 8 GB") || !strings.Contains(w, "has 6 GB") {
		t.Errorf("%q", w)
	}
	if w := memoryWarning(s, running, "B", 8<<30-1<<20); !strings.Contains(w, "up to 8 GB") || !strings.Contains(w, "has 7.9 GB") {
		t.Errorf("looks like enough: %q", w)
	}
	if w := memoryWarning(s, nil, "B", 2<<30); w != "" {
		t.Error("warned about a world on its own:", w)
	}
	if TotalMemory() < 1<<30 {
		t.Error("couldn't tell how much memory there is")
	}
}

func TestPortUser(t *testing.T) {
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	_, port, _ := net.SplitHostPort(l.Addr().String())
	if got := portUser(port); !strings.HasPrefix(got, "supervis") { // this test's own program
		t.Skipf("got %q; lsof may be missing", got)
	}
}

func next(t *testing.T, c *Client) Event {
	t.Helper()
	select {
	case ev := <-c.Events:
		return ev
	case <-time.After(5 * time.Second):
		t.Fatal("no more events")
		return Event{}
	}
}
