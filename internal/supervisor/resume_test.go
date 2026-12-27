package supervisor

import (
	"errors"
	"slices"
	"testing"
	"time"

	"mcspawner/internal/store"
)

// Only a world that somebody stopped, or that died a while ago, is left down.
func TestUpList(t *testing.T) {
	sv, s := running(t, "A", "B", "C")
	for _, x := range s {
		x.setUp(true)
	}
	ask(sv, Request{Op: "stop", World: "A"})
	ask(sv, Request{Op: "restart", World: "B"})
	s[2].finish(nil) // died, as when the computer shuts down
	if got := sv.store.Up(); !slices.Equal(got, []string{"B", "C"}) {
		t.Fatal(got)
	}
	sv.forget(forgetAfter)
	if !sv.busy() || !slices.Contains(sv.store.Up(), "C") {
		t.Fatal("forgot too soon")
	}
	s[2].diedAt = time.Now().Add(-forgetAfter)
	sv.forget(forgetAfter)
	if got := sv.store.Up(); !slices.Equal(got, []string{"B"}) {
		t.Fatal(got)
	}
}

func TestStopCommandStaysDown(t *testing.T) {
	sv, s := running(t, "A")
	s[0].setUp(true)
	ask(sv, Request{Op: "command", World: "A", Text: "/stop"})
	if got := sv.store.Up(); len(got) != 0 {
		t.Fatal(got)
	}
}

func TestResumeIsOptIn(t *testing.T) {
	sv, _ := running(t)
	if err := sv.store.SetUp("Gone", true); err != nil {
		t.Fatal(err)
	}
	sv.resume()
	if len(sv.servers) != 0 {
		t.Fatal("started without being asked to")
	}
}

func TestFailedRestartStaysDown(t *testing.T) {
	sv, s := running(t, "A")
	s[0].setUp(true)
	ask(sv, Request{Op: "restart", World: "A"})
	sv.closing = true // so that it can't start again
	s[0].finish(nil)
	if got := sv.store.Up(); len(got) != 0 {
		t.Fatal(got)
	}
}

func TestFailedResumeIsTriedAgain(t *testing.T) {
	sv, _ := running(t, "A")
	sv.server("A").state = State{Phase: Stopped, World: "A"}
	if err := sv.store.SaveConfig(store.Config{Resume: true}); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"A", "Gone"} {
		if err := sv.store.SetUp(name, true); err != nil {
			t.Fatal(err)
		}
	}
	sv.closing = true // fails before starting
	sv.resume()
	if got := sv.store.Up(); !slices.Equal(got, []string{"A"}) {
		t.Fatal(got)
	}
	s := sv.server("A")
	s.resuming = true
	s.finish(errors.New("fails while preparing"))
	if !s.diedAt.IsZero() || s.state.Error == "" {
		t.Fatalf("%+v", s.state)
	}
}
