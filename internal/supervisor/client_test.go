package supervisor

import (
	"encoding/json"
	"net"
	"testing"
)

// oldSupervisor plays a supervisor of an earlier build.
func oldSupervisor(reply Event) net.Conn {
	client, server := net.Pipe()
	go func() {
		enc, dec := json.NewEncoder(server), json.NewDecoder(server)
		enc.Encode(Event{Protocol: protocol - 1, Reset: true})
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
	if first, second := <-c.Events, <-c.Events; !first.Reset || second.State == nil || second.State.World != "W" {
		t.Fatalf("%+v %+v", first, second)
	}
	id, _ := c.Send(Request{Op: "stop"})
	if ev := <-c.Events; ev.Reply != id || ev.Message != "done" {
		t.Fatalf("%+v", ev)
	}
}

func TestRetireOnlyWhenIdle(t *testing.T) {
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	sv := &supervisor{listener: l, clients: map[chan Event]struct{}{make(chan Event): {}}}
	for _, busy := range []State{{Phase: Running}, {Phase: Stopped, Task: "Backing up W"}} {
		if sv.state = busy; sv.retire() == nil {
			t.Fatalf("retired while %+v", busy)
		}
	}
	sv.state = State{Phase: Stopped}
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
