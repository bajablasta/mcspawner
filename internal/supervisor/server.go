package supervisor

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net"
	"os"
	"os/exec"
	"strings"
	"sync"
	"time"

	"mcspawner/internal/fetch"
	"mcspawner/internal/store"
)

const (
	logLimit  = 1000
	idleAfter = 10 * time.Second
)

// runRecord lets a new supervisor find a server the last one left running.
type runRecord struct {
	PID       int       `json:"pid"`
	Created   int64     `json:"created"`
	World     string    `json:"world"`
	Version   string    `json:"version"`
	StartedAt time.Time `json:"startedAt"`
}

type supervisor struct {
	store    store.Store
	listener net.Listener

	mu       sync.Mutex
	state    State
	lines    []string
	clients  map[chan Event]struct{}
	idle     time.Time
	cancel   context.CancelFunc // set while preparing
	stdin    io.WriteCloser     // nil when reattached
	proc     *process
	expected bool // the exit was asked for
	restart  bool
	next     string        // world to start once this one has stopped
	copying  bool          // the running world is being copied
	saved    chan struct{} // closed when the server reports a finished save
}

// Serve runs until the server is stopped and nobody has been connected for a
// few seconds. It returns nil if another supervisor is already serving.
func Serve(s store.Store) error {
	l, err := listen(s)
	if errors.Is(err, errAlreadyServing) {
		return nil
	}
	if err != nil {
		return err
	}
	defer l.Close()

	allowInterrupts()
	if err := os.MkdirAll(s.Root, 0o755); err != nil {
		return err
	}
	if f, err := os.OpenFile(s.SupervisorLog(), os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o644); err == nil {
		defer f.Close()
		log.SetOutput(f)
	}
	log.Printf("supervisor started, pid %d", os.Getpid())
	if err := s.Recover(); err != nil {
		log.Printf("tidying up: %v", err)
	}

	sv := &supervisor{store: s, listener: l, state: State{Phase: Stopped}, clients: map[chan Event]struct{}{}, idle: time.Now()}
	sv.reattach()
	go sv.tick(l)
	for {
		c, err := l.Accept()
		if err != nil {
			log.Printf("supervisor finished: %v", err)
			return nil
		}
		go sv.handle(c)
	}
}

// tick refreshes memory use and ends the supervisor once it has nothing to do.
func (sv *supervisor) tick(l net.Listener) {
	for range time.Tick(2 * time.Second) {
		sv.mu.Lock()
		if sv.proc != nil {
			if m := sv.proc.memory(); m>>20 != sv.state.MemoryBytes>>20 {
				sv.state.MemoryBytes = m
				sv.publish()
			}
		}
		if len(sv.clients) > 0 || sv.state.Phase != Stopped || sv.state.Task != "" {
			sv.idle = time.Now()
		}
		done := time.Since(sv.idle) > idleAfter
		sv.mu.Unlock()
		if done {
			l.Close()
			return
		}
	}
}

func (sv *supervisor) handle(c net.Conn) {
	defer c.Close()
	out := make(chan Event, 4096)
	sv.mu.Lock()
	st := sv.state
	out <- Event{Protocol: protocol, Reset: true, Log: append([]string(nil), sv.lines...)}
	out <- Event{State: &st}
	sv.clients[out] = struct{}{}
	sv.mu.Unlock()
	defer sv.drop(out)

	go func() {
		enc := json.NewEncoder(c)
		for ev := range out {
			if enc.Encode(ev) != nil {
				break
			}
		}
		c.Close()
	}()

	dec := json.NewDecoder(c)
	for {
		var r Request
		if dec.Decode(&r) != nil {
			return
		}
		reply := func(msg string, err error) {
			ev := Event{Reply: r.ID, Message: msg}
			if err != nil {
				ev.Error, ev.Message = err.Error(), ""
			}
			sv.mu.Lock()
			defer sv.mu.Unlock()
			sv.send(out, ev)
		}
		if isJob(r.Op) {
			go func() { reply(sv.job(r)) }()
		} else {
			reply(sv.do(r))
		}
	}
}

func (sv *supervisor) drop(out chan Event) {
	sv.mu.Lock()
	defer sv.mu.Unlock()
	if _, ok := sv.clients[out]; ok {
		delete(sv.clients, out)
		close(out)
	}
}

// send must be called with the lock held. A client that stops reading is
// disconnected so that it can't hold up the server.
func (sv *supervisor) send(out chan Event, ev Event) {
	if _, ok := sv.clients[out]; !ok {
		return
	}
	select {
	case out <- ev:
	default:
		delete(sv.clients, out)
		close(out)
	}
}

func (sv *supervisor) broadcast(ev Event) {
	for c := range sv.clients {
		sv.send(c, ev)
	}
}

func (sv *supervisor) publish() {
	st := sv.state
	sv.broadcast(Event{State: &st})
}

func (sv *supervisor) do(r Request) (string, error) {
	sv.mu.Lock()
	defer sv.mu.Unlock()
	switch r.Op {
	case "set":
		return sv.set(r)
	case "start":
		return "", sv.start(r.World)
	case "stop":
		return "", sv.stop()
	case "switch":
		return "", sv.switchTo(r.World)
	case "restart":
		if sv.state.Phase != Running && sv.state.Phase != Starting {
			return "", errors.New("the server isn't running")
		}
		if err := sv.stop(); err != nil {
			return "", err
		}
		sv.restart = true
		return "", nil
	case "kill":
		if sv.proc == nil {
			return "", errors.New("the server isn't running")
		}
		sv.expected, sv.restart, sv.next = true, false, ""
		return "", sv.proc.kill()
	case "command":
		return "", sv.command(r.Text)
	case "retire":
		return "", sv.retire()
	}
	return "", fmt.Errorf("unknown request %q", r.Op)
}

// retire makes way for a newer build, unless there's still something to look
// after or another window is using this one.
func (sv *supervisor) retire() error {
	if sv.state.Phase != Stopped || sv.state.Task != "" || len(sv.clients) > 1 {
		return errors.New("still in use")
	}
	sv.state.Task = "Closing" // so that nothing new begins
	sv.listener.Close()
	return nil
}

func (sv *supervisor) start(name string) error {
	if sv.state.Phase != Stopped {
		return fmt.Errorf("%s is already %s", sv.state.World, sv.state.Phase)
	}
	if sv.state.Task != "" {
		return errors.New("busy: " + sv.state.Task)
	}
	w, err := sv.store.World(name)
	if err != nil {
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
	sv.cancel, sv.expected, sv.restart, sv.next = cancel, false, false, ""
	sv.state = State{Phase: Preparing, World: w.Name, Version: w.Version, Detail: "Checking files"}
	sv.lines = nil
	sv.broadcast(Event{Reset: true})
	sv.publish()
	go sv.run(ctx, w)
	return nil
}

func (sv *supervisor) stop() error {
	if sv.copying {
		return errors.New("the world is being copied; try again in a moment")
	}
	switch sv.state.Phase {
	case Stopped:
		return errors.New("the server isn't running")
	case Preparing:
		sv.expected = true
		sv.cancel()
		return nil
	case Stopping:
		sv.restart, sv.next = false, ""
		return nil
	}
	var err error
	if sv.stdin != nil {
		_, err = io.WriteString(sv.stdin, "stop\n")
	} else {
		err = sv.proc.interrupt()
	}
	if err != nil {
		return fmt.Errorf("couldn't ask the server to stop: %w", err)
	}
	sv.expected = true
	sv.state.Phase, sv.state.Detail, sv.state.StoppingAt = Stopping, "Saving the world", time.Now()
	sv.publish()
	return nil
}

func (sv *supervisor) command(text string) error {
	text = strings.TrimPrefix(strings.TrimSpace(clean(text)), "/")
	if text == "" {
		return nil
	}
	if sv.state.Phase != Running {
		return errors.New("the server isn't running")
	}
	if strings.EqualFold(text, "stop") {
		return sv.stop()
	}
	if sv.stdin == nil {
		return errors.New("console unavailable until the server restarts")
	}
	if _, err := io.WriteString(sv.stdin, text+"\n"); err != nil {
		return err
	}
	sv.addLine("> " + text)
	return nil
}

func (sv *supervisor) run(ctx context.Context, w store.World) {
	files, err := fetch.Ensure(ctx, sv.store, w.Version, func(msg string) {
		sv.mu.Lock()
		defer sv.mu.Unlock()
		sv.state.Detail = msg
		sv.publish()
	})
	if err == nil {
		port := sv.store.Property(w.Name, "server-port", "25565")
		if c, dialErr := net.DialTimeout("tcp", "127.0.0.1:"+port, 300*time.Millisecond); dialErr == nil {
			c.Close()
			err = fmt.Errorf("port %s is already in use by another program", port)
		}
	}

	sv.mu.Lock()
	if err == nil {
		err = ctx.Err()
	}
	if err != nil {
		sv.finish(err)
		sv.mu.Unlock()
		return
	}
	cmd := exec.Command(files.Java,
		fmt.Sprintf("-Xmx%dM", w.MemoryMB),
		"-Dfile.encoding=UTF-8", "-Dstdin.encoding=UTF-8", "-Dstdout.encoding=UTF-8", "-Dstderr.encoding=UTF-8",
		"-DbundlerRepoDir="+sv.store.VersionDir(w.Version), // share unpacked libraries between worlds
		"-jar", files.Jar, "nogui")
	cmd.Dir = sv.store.WorldDir(w.Name)
	cmd.SysProcAttr = serverAttr()
	stdin, _ := cmd.StdinPipe()
	stdout, _ := cmd.StdoutPipe()
	cmd.Stderr = cmd.Stdout
	if err := cmd.Start(); err != nil {
		sv.finish(err)
		sv.mu.Unlock()
		return
	}
	proc, err := openProcess(cmd.Process.Pid)
	if err != nil {
		cmd.Process.Kill()
		cmd.Wait()
		sv.finish(err)
		sv.mu.Unlock()
		return
	}
	now := time.Now()
	sv.stdin, sv.proc = stdin, proc
	sv.state.Phase, sv.state.Detail, sv.state.PID, sv.state.StartedAt = Starting, "Loading the world", proc.pid, now
	rec := runRecord{PID: proc.pid, Created: proc.created, World: w.Name, Version: w.Version, StartedAt: now}
	if err := store.WriteJSON(sv.store.RunFile(), rec); err != nil {
		log.Printf("couldn't record the running server: %v", err)
	}
	log.Printf("started %s (%s), pid %d", w.Name, w.Version, proc.pid)
	sv.publish()
	sv.mu.Unlock()

	r := bufio.NewReaderSize(stdout, 64<<10)
	for {
		line, readErr := r.ReadString('\n')
		if line = clean(line); line != "" {
			sv.mu.Lock()
			sv.addLine(line)
			if sv.saved != nil && savedRe.MatchString(line) {
				close(sv.saved)
				sv.saved = nil
			}
			if sv.state.apply(line) {
				sv.publish()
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
	if waitErr != nil && !sv.expected {
		waitErr = fmt.Errorf("the server stopped unexpectedly (%v)", waitErr)
	}
	sv.finish(waitErr)
}

func (sv *supervisor) addLine(line string) {
	sv.lines = append(sv.lines, line)
	if len(sv.lines) > logLimit {
		sv.lines = append([]string(nil), sv.lines[len(sv.lines)-logLimit:]...)
	}
	sv.broadcast(Event{Log: []string{line}})
}

// finish returns to stopped, then starts again if a restart was asked for.
func (sv *supervisor) finish(err error) {
	world, again, next, ran := sv.state.World, sv.restart, sv.next, sv.proc != nil
	if sv.saved != nil { // a waiting backup will notice the server is gone
		close(sv.saved)
		sv.saved = nil
	}
	if sv.cancel != nil {
		sv.cancel()
	}
	if sv.proc != nil {
		sv.proc.close()
		os.Remove(sv.store.RunFile())
	}
	sv.stdin, sv.proc, sv.cancel, sv.restart, sv.next = nil, nil, nil, false, ""
	sv.state = State{Phase: Stopped, World: world, Task: sv.state.Task}
	if err != nil && !sv.expected {
		sv.state.Error = err.Error()
	}
	log.Printf("%s stopped (asked for: %v, result: %v)", world, sv.expected, err)
	if next != "" {
		if ran {
			sv.state.Task = "Backing up " + world
			go sv.finishSwitch(world, next)
		} else {
			world, again = next, true // it never started, so there is nothing to back up
		}
	}
	sv.publish()
	if again {
		if err := sv.start(world); err != nil {
			sv.state.Error = err.Error()
			sv.publish()
		}
	}
}

// reattach picks up a server that outlived the previous supervisor.
func (sv *supervisor) reattach() {
	var rec runRecord
	if store.ReadJSON(sv.store.RunFile(), &rec) != nil {
		return
	}
	p, err := openProcess(rec.PID)
	if err != nil || p.created != rec.Created || !p.alive() {
		if err == nil {
			p.close()
		}
		os.Remove(sv.store.RunFile())
		return
	}
	log.Printf("reattached to %s, pid %d", rec.World, rec.PID)
	sv.mu.Lock()
	defer sv.mu.Unlock()
	sv.proc = p
	sv.state = State{Phase: Running, World: rec.World, Version: rec.Version, StartedAt: rec.StartedAt, PID: rec.PID, Reattached: true}
	go func() {
		p.wait()
		sv.mu.Lock()
		defer sv.mu.Unlock()
		sv.finish(nil)
	}()
}
