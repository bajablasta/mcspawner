package store

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"sync"
	"testing"
	"time"
)

func TestPortsStayPut(t *testing.T) {
	s := Store{Root: t.TempDir()}
	check := func(name string, want int) {
		t.Helper()
		if got := s.Port(name); got != want {
			t.Errorf("%s is on %d, not %d", name, got, want)
		}
	}
	for _, w := range []string{"A", "B", "C"} {
		if err := s.CreateWorld(w, "1.21"); err != nil {
			t.Fatal(err)
		}
		write(t, filepath.Join(s.WorldDir(w), "world", "data"), w)
	}
	check("A", 25565)
	check("B", 25566)
	check("C", 25567)

	if s.Set("C", "server-port", "25566") == nil {
		t.Error("two worlds got the same port")
	}
	if err := s.Set("C", "server-port", "25567"); err != nil {
		t.Error("its own port was refused:", err)
	}

	// A deleted world's port isn't given away, even once its name is reused.
	if err := s.Delete("B", quiet); err != nil {
		t.Fatal(err)
	}
	s.CreateWorld("B", "1.21")
	check("B", 25568)
	if err := s.Undelete("B~2", "Old B", quiet); err != nil {
		t.Fatal(err)
	}
	check("Old B", 25566)

	// Restoring an old backup doesn't bring an old address back.
	b, err := s.Backup("A", Manual, quiet, nil)
	if err != nil {
		t.Fatal(err)
	}
	s.Set("A", "server-port", "30000")
	s.Set("A", "max-players", "5")
	if err := s.Restore("A", b.File, quiet); err != nil {
		t.Fatal(err)
	}
	check("A", 30000)
	if s.Property("A", "max-players", "") == "5" {
		t.Error("the rest wasn't restored")
	}
}

// Before several worlds could run at once, they all used the same port.
func TestSeparatePorts(t *testing.T) {
	s := Store{Root: t.TempDir()}
	for _, w := range []string{"A", "B", "C"} {
		s.CreateWorld(w, "1.21")
		write(t, filepath.Join(s.WorldDir(w), "server.properties"), "motd=hi\n") // no port means the default
	}
	s.Delete("C", quiet)
	if got := s.SharedPort(); !slices.Equal(got, []string{"A", "B"}) {
		t.Fatal(got)
	}
	if err := s.SeparatePorts("B"); err != nil {
		t.Fatal(err)
	}
	if s.Port("A") != 25566 || s.Port("B") != 25565 || len(s.SharedPort()) != 0 || s.Property("A", "motd", "") != "hi" {
		t.Fatal(s.Port("A"), s.Port("B"))
	}
	if err := s.Undelete("C", "C", quiet); err != nil || s.Port("C") != 25567 {
		t.Fatal(err, s.Port("C"))
	}
}

func TestPortEdgeCases(t *testing.T) {
	s := Store{Root: t.TempDir()}
	s.CreateWorld("A", "1.21")
	s.CreateWorld("B", "1.21")
	props := func(w, text string) { write(t, filepath.Join(s.WorldDir(w), "server.properties"), text) }

	if s.Set("B", "server-port", "025565") == nil {
		t.Error("got A's port by writing it differently")
	}
	if err := s.Set("B", "server-port", "+25570"); err != nil || s.Property("B", "server-port", "") != "25570" {
		t.Error(err, s.Property("B", "server-port", ""))
	}

	// Minecraft goes by the last of two lines.
	props("B", "server-port=25565\nserver-port=25570\n")
	if s.Port("B") != 25570 || len(s.SharedPort()) != 0 {
		t.Error(s.Port("B"), s.SharedPort())
	}

	props("A", "server-port=25565\nenable-rcon=true\nrcon.port=25566\n")
	if s.CreateWorld("C", "1.21"); s.Port("C") != 25567 {
		t.Error("ignored a port used for remote control:", s.Port("C"))
	}
	if s.Set("B", "server-port", "25566") == nil {
		t.Error("shares a port with remote control")
	}

	write(t, filepath.Join(s.WorldDir("C"), "world", "data"), "x")
	if err := s.Delete("C", quiet); err != nil {
		t.Fatal(err)
	}
	if s.Set("A", "server-port", "25567") == nil {
		t.Error("took a deleted world's port")
	}
	if err := s.Undelete("C", "C", quiet); err != nil || s.Port("C") != 25567 {
		t.Error(err, s.Port("C"))
	}
}

func TestPortsInUse(t *testing.T) {
	s := Store{Root: t.TempDir()}
	s.CreateWorld("A", "1.21")
	s.CreateWorld("B", "1.21")
	// A runs on 25565, but has been told to move once it restarts.
	s.SaveRunning([]Running{{World: "A", Port: 25565}})
	if err := s.Set("A", "server-port", "25570"); err != nil {
		t.Fatal(err)
	}
	if s.CreateWorld("C", "1.21"); s.Port("C") != 25567 {
		t.Error("gave away a port that's still in use:", s.Port("C"))
	}
	if s.Set("B", "server-port", "25565") == nil {
		t.Error("took a port that's still in use")
	}
	if err := s.Set("A", "server-port", "25565"); err != nil {
		t.Error("couldn't go back to its own port:", err)
	}
	s.SaveRunning(nil)
	if len(s.Running()) != 0 {
		t.Error("still running")
	}

	write(t, filepath.Join(s.WorldDir("B"), "server.properties"), "server-port=25566\nenable-rcon=false\nrcon.port=25566\n")
	if s.Set("B", "enable-rcon", "true") == nil {
		t.Error("the same port for playing and remote control")
	}

	// Older builds recorded a single server.
	WriteJSON(s.runFile(), Running{PID: 5, World: "A"})
	if got := s.Running(); len(got) != 1 || got[0].World != "A" {
		t.Errorf("%+v", got)
	}
}

func TestRestoreWithoutSettings(t *testing.T) {
	s := Store{Root: t.TempDir()}
	s.CreateWorld("A", "1.21")
	s.CreateWorld("B", "1.21")
	b, err := s.Backup("B", Manual, quiet, nil)
	if err != nil {
		t.Fatal(err)
	}
	os.Remove(s.propsFile("B"))
	if err := s.Restore("B", b.File, quiet); err != nil || s.Port("B") != 25566 {
		t.Fatal(err, s.Port("B"))
	}
}

// Files are only ever open for a moment, so that mustn't make a change fail.
func TestWaitsForOpenFiles(t *testing.T) {
	s := Store{Root: t.TempDir()}
	s.CreateWorld("A", "1.21")
	for _, change := range []func() error{
		func() error { return s.Set("A", "max-players", "5") },
		func() error { return s.Delete("A", quiet) },
	} {
		f, err := os.Open(s.propsFile("A"))
		if err != nil {
			t.Fatal(err)
		}
		time.AfterFunc(150*time.Millisecond, func() { f.Close() })
		if err := change(); err != nil {
			t.Error(err)
		}
	}
}

func TestWorldsAddedTogether(t *testing.T) {
	s := Store{Root: t.TempDir()}
	var wg sync.WaitGroup
	for i := range 8 {
		wg.Go(func() { s.CreateWorld(fmt.Sprint("W", i), "1.21") })
	}
	wg.Wait()
	if len(s.worldNames()) != 8 || len(s.SharedPort()) != 0 {
		t.Fatal(s.worldNames(), s.SharedPort())
	}
}

func TestExportNameWithBadCharacters(t *testing.T) {
	s := Store{Root: t.TempDir()}
	done := make(chan string, 1)
	go func() { done <- s.ExportName("My World?*") }()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("never finished")
	}
}

func TestRelativeRoot(t *testing.T) {
	t.Setenv("MCSPAWNER_ROOT", "trial")
	if s := Open(); !filepath.IsAbs(s.Root) || os.Getenv("MCSPAWNER_ROOT") != s.Root {
		t.Fatal(s.Root)
	}
}
