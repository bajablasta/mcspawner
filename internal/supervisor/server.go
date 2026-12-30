package supervisor

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"log"
	"net"
	"os/exec"
	"slices"
	"strings"
	"sync"
	"time"

	"mcspawner/internal/fetch"
	"mcspawner/internal/store"
)

// server looks after one world. Everything in it is guarded by the
// supervisor's lock, which must be held to call its methods except run.
type server struct {
	sv       *supervisor
	state    State
	lines    []string
	extra    map[string]int     // ports in use besides the main one
	cancel   context.CancelFunc // set while preparing
	stdin    io.WriteCloser     // nil when reattached
	proc     *process
	expected bool // the exit was asked for
	restart  bool
	copying  bool          // its files are being copied while it runs
	saved    chan struct{} // closed when the server reports a finished save
	// diedAt is when it stopped without being asked to, while that might still
	// turn out to be the computer shutting down.
	diedAt time.Time
	// resuming is set while it starts again by itself after a restart of the
	// computer. Failing then doesn't take it off the list, so it's tried again.
	resuming bool
	// drawing is set while the task is picking an icon.
	drawing bool
	auto    *autoPack  // an automatic backup that's reading its files
	icon    sync.Mutex // held while writing the icon, without the supervisor's lock
}

func (s *server) live() bool { return s.state.Phase != Stopped }

func (s *server) publish() {
	st := s.state
	s.sv.broadcast(Event{State: &st})
}

func (s *server) start() error {
	sv := s.sv
	if s.live() {
		return fmt.Errorf("%s is already %s", s.state.World, s.state.Phase)
	}
	if s.state.Task != "" && !s.drawing {
		return errors.New("busy: " + s.state.Task)
	}
	if sv.closing {
		return errors.New("the app is being updated; try again in a moment")
	}
	w, err := sv.store.World(s.state.World)
	if err != nil {
		return err
	}
	port, extra := sv.store.Port(w.Name), sv.store.ExtraPorts(w.Name)
	if err := sv.checkPorts(w.Name, port, extra); err != nil {
		return err
	}
	cfg, err := sv.store.LoadConfig()
	if err != nil {
		return err
	}
	if err := sv.store.Prepare(w.Name, cfg); err != nil {
		return err
	}
	cfg.ActiveWorld = w.Name
	if err := sv.store.SaveConfig(cfg); err != nil {
		return err
	}
	ctx, cancel := context.WithCancel(context.Background())
	s.cancel, s.expected, s.restart = cancel, false, false
	s.state = State{Phase: Preparing, World: w.Name, Version: w.Version, Port: port, Detail: "Checking files", Task: s.state.Task}
	s.lines, s.extra = nil, extra
	s.setUp(true)
	sv.broadcast(Event{World: w.Name, Reset: true})
	s.publish()
	go s.run(ctx, w, fmt.Sprint(port))
	return nil
}

// checkPorts makes sure that no running world is in the way. A world never
// moves to another port by itself, since players have its address saved.
func (sv *supervisor) checkPorts(name string, port int, extra map[string]int) error {
	type listener struct {
		kind string
		port int
	}
	listeners := func(port int, extra map[string]int) []listener {
		out := []listener{{"tcp", port}}
		for key, p := range extra {
			kind := "tcp"
			if key == "query.port" {
				kind = "udp"
			}
			out = append(out, listener{kind, p})
		}
		return out
	}
	mine := listeners(port, extra)
	for _, s := range sv.each() {
		if !s.live() || strings.EqualFold(s.state.World, name) {
			continue
		}
		for _, l := range listeners(s.state.Port, s.extra) {
			if slices.Contains(mine, l) {
				return fmt.Errorf("%s is already using port %d; give %s another one in its settings", s.state.World, l.port, name)
			}
		}
	}
	return nil
}

// setUp records whether to start this world again after the computer restarts.
func (s *server) setUp(up bool) {
	s.diedAt = time.Time{}
	if err := s.sv.store.SetUp(s.state.World, up); err != nil {
		log.Printf("couldn't record that %s should be up (%v): %v", s.state.World, up, err)
	}
}

func (s *server) startAgain() error {
	if s.state.Phase != Running && s.state.Phase != Starting {
		return fmt.Errorf("%s is %s; try again in a moment", s.state.World, s.state.Phase)
	}
	// Better to find out now than once everybody has been disconnected.
	w, err := s.sv.store.World(s.state.World)
	if err != nil {
		return err
	}
	if err := s.sv.checkPorts(w.Name, s.sv.store.Port(w.Name), s.sv.store.ExtraPorts(w.Name)); err != nil {
		return err
	}
	if err := s.stop(); err != nil {
		return err
	}
	s.setRestart(true)
	return nil
}

func (s *server) setRestart(on bool) {
	s.restart, s.state.Restarting = on, on
	s.publish()
}

func (s *server) kill() error {
	if s.proc == nil {
		return fmt.Errorf("%s isn't running", s.state.World)
	}
	s.expected = true
	s.setRestart(false)
	s.setUp(false)
	return s.proc.kill()
}

func (s *server) stop() error {
	if s.copying {
		return errors.New("the world is being copied; try again in a moment")
	}
	switch s.state.Phase {
	case Preparing:
		s.expected = true
		s.cancel()
		return nil
	case Stopping:
		s.setRestart(false)
		return nil
	}
	var err error
	if s.stdin != nil {
		_, err = io.WriteString(s.stdin, "stop\n")
	} else {
		err = s.proc.interrupt()
	}
	if err != nil {
		return fmt.Errorf("couldn't ask the server to stop: %w", err)
	}
	s.expected = true
	s.state.Phase, s.state.Detail, s.state.StoppingAt = Stopping, "Saving the world", time.Now()
	s.publish()
	return nil
}

// stopForGood is a stop that somebody asked for, so the world stays down even
// if the computer restarts.
func (s *server) stopForGood() error {
	err := s.stop()
	if err == nil {
		s.setUp(false)
	}
	return err
}

func (s *server) command(text string) error {
	text = strings.TrimPrefix(strings.TrimSpace(clean(text)), "/")
	if text == "" {
		return nil
	}
	if s.state.Phase != Running {
		return fmt.Errorf("%s is %s; try again in a moment", s.state.World, s.state.Phase)
	}
	if strings.EqualFold(text, "stop") {
		return s.stopForGood()
	}
	if s.stdin == nil {
		return errors.New("console unavailable until the server restarts")
	}
	if _, err := io.WriteString(s.stdin, text+"\n"); err != nil {
		return err
	}
	s.addLine("> " + text)
	return nil
}

func (s *server) detail(msg string) {
	s.sv.mu.Lock()
	defer s.sv.mu.Unlock()
	s.state.Detail = msg
	s.publish()
}

func (s *server) run(ctx context.Context, w store.World, port string) {
	sv := s.sv
	fail := func(err error) {
		sv.mu.Lock()
		defer sv.mu.Unlock()
		s.finish(err)
	}
	// The icon is only for show, so failing to make one doesn't stop the start.
	// The lock keeps this from replacing one that's being chosen right now.
	s.icon.Lock()
	if !sv.store.HasIcon(w.Name) {
		if _, err := sv.drawIcon(w, "", ""); err != nil {
			log.Printf("no icon for %s: %v", w.Name, err)
		} else {
			sv.mu.Lock()
			sv.broadcast(Event{Reload: true})
			sv.mu.Unlock()
		}
	}
	s.icon.Unlock()
	loaded, err := fetch.LockVersion(ctx, w.Version, func() { s.detail("Waiting for another world on " + w.Version + " to load") })
	if err != nil {
		fail(err)
		return
	}
	defer loaded()

	files, err := fetch.Ensure(ctx, sv.store, w.Version, s.detail)
	var args []string
	if err == nil {
		args, err = sv.launchArgs(ctx, w, files.Jar, s.detail)
	}
	if err == nil {
		if c, dialErr := net.DialTimeout("tcp", "127.0.0.1:"+port, 300*time.Millisecond); dialErr == nil {
			c.Close()
			by := portUser(port)
			if by == "" {
				by = "another program"
			}
			err = fmt.Errorf("port %s is already in use by %s", port, by)
		}
	}

	sv.mu.Lock()
	if err == nil {
		err = ctx.Err()
	}
	if err != nil {
		s.finish(err)
		sv.mu.Unlock()
		return
	}
	cmd := exec.Command(files.Java, args...)
	cmd.Dir = sv.store.WorldDir(w.Name)
	cmd.SysProcAttr = serverAttr()
	stdin, _ := cmd.StdinPipe()
	stdout, _ := cmd.StdoutPipe()
	cmd.Stderr = cmd.Stdout
	if err := cmd.Start(); err != nil {
		s.finish(err)
		sv.mu.Unlock()
		return
	}
	proc, err := openProcess(cmd.Process.Pid)
	if err != nil {
		cmd.Process.Kill()
		cmd.Wait()
		s.finish(err)
		sv.mu.Unlock()
		return
	}
	s.stdin, s.proc, s.resuming = stdin, proc, false
	s.state.Phase, s.state.Detail, s.state.PID, s.state.StartedAt = Starting, "Loading the world", proc.pid, time.Now()
	sv.record()
	log.Printf("started %s (%s), pid %d, port %s", w.Name, w.Version, proc.pid, port)
	s.publish()
	sv.mu.Unlock()

	r := bufio.NewReaderSize(stdout, 64<<10)
	for {
		line, readErr := r.ReadString('\n')
		if line = clean(line); line != "" {
			if unpackedRe.MatchString(line) {
				loaded()
			}
			sv.mu.Lock()
			s.addLine(line)
			if s.saved != nil && savedRe.MatchString(line) {
				close(s.saved)
				s.saved = nil
			}
			if s.state.apply(line) {
				s.publish()
			}
			sv.mu.Unlock()
		}
		if readErr != nil {
			break
		}
	}
	waitErr := cmd.Wait()

	sv.mu.Lock()
	defer sv.mu.Unlock()
	if waitErr != nil && !s.expected {
		waitErr = fmt.Errorf("the server stopped unexpectedly (%v)", waitErr)
		if why := modProblem(s.lines); w.Fabric != "" && why != "" {
			waitErr = errors.New(why)
		}
	}
	s.finish(waitErr)
}

func (s *server) addLine(line string) {
	s.lines = append(s.lines, line)
	if len(s.lines) > logLimit {
		s.lines = append([]string(nil), s.lines[len(s.lines)-logLimit:]...)
	}
	s.sv.broadcast(Event{World: s.state.World, Log: []string{line}})
}

// finish returns to stopped, then starts again if a restart was asked for.
func (s *server) finish(err error) {
	again := s.restart
	if s.saved != nil { // a waiting backup will notice the server is gone
		close(s.saved)
		s.saved = nil
	}
	if s.cancel != nil {
		s.cancel()
	}
	proc, resuming := s.proc, s.resuming
	s.resuming = false
	s.stdin, s.proc, s.cancel, s.restart = nil, nil, nil, false
	if proc != nil {
		proc.close()
		s.sv.record()
	}
	s.state = State{Phase: Stopped, World: s.state.World, Task: s.state.Task, Restarting: again}
	if !s.expected {
		if !resuming {
			s.diedAt = time.Now() // see forget
		}
		if err != nil {
			s.state.Error = err.Error()
		}
	}
	log.Printf("%s stopped (asked for: %v, result: %v)", s.state.World, s.expected, err)
	s.publish()
	if again {
		if err := s.start(); err != nil {
			s.state.Error, s.state.Restarting = err.Error(), false
			s.setUp(false)
			s.publish()
		}
	}
}
