package supervisor

import (
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"maps"
	"net"
	"os"
	"slices"
	"strings"
	"sync"
	"time"

	"mcspawner/internal/store"
)

const (
	logLimit  = 1000
	idleAfter = 10 * time.Second
	// A server that dies by itself stays on the list of worlds to start again
	// for this long. Shutting the computer down ends the servers first, and the
	// supervisor before the time is up.
	forgetAfter = time.Minute
)

type supervisor struct {
	store    store.Store
	listener net.Listener

	mu        sync.Mutex
	servers   map[string]*server // by lower-case name
	clients   map[chan Event]struct{}
	idle      time.Time
	closing   bool            // making way for a newer build
	exporting map[string]bool // singleplayer names being written, in lower case

	// Automatic backups:
	nextAuto   time.Time            // when to look for ones that are due
	retryAuto  map[string]time.Time // when to try again after a failure, by lower-case name
	lookedAuto map[string]time.Time // when it was checked that there still is one
	autos      map[string]time.Time // the ones being made, by autoKey, since when
	packing    sync.Mutex           // held while one reads a world, without the lock above
}

func newSupervisor(s store.Store, l net.Listener) *supervisor {
	return &supervisor{store: s, listener: l, servers: map[string]*server{}, clients: map[chan Event]struct{}{}, exporting: map[string]bool{}, idle: time.Now(),
		nextAuto: time.Now().Add(autoCheck), retryAuto: map[string]time.Time{}, lookedAuto: map[string]time.Time{}, autos: map[string]time.Time{}}
}

// Serve runs until every server is stopped and nobody has been connected for a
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

	sv := newSupervisor(s, l)
	sv.reattach()
	sv.resume()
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

// server returns what's known about a world, starting from nothing. The lock
// must be held.
func (sv *supervisor) server(name string) *server {
	key := strings.ToLower(name)
	s := sv.servers[key]
	if s == nil {
		s = &server{sv: sv, state: State{Phase: Stopped, World: name}}
		sv.servers[key] = s
	}
	if !s.live() {
		s.state.World = name // it may have come back with other capitals
	}
	return s
}

// each lists the servers in a steady order. The lock must be held.
func (sv *supervisor) each() []*server {
	var out []*server
	for _, key := range slices.Sorted(maps.Keys(sv.servers)) {
		out = append(out, sv.servers[key])
	}
	return out
}

func (sv *supervisor) busy() bool {
	for _, since := range sv.autos {
		if time.Since(since) < autoPatience {
			return true
		}
	}
	return slices.ContainsFunc(sv.each(), func(s *server) bool { return s.live() || s.state.Task != "" || !s.diedAt.IsZero() })
}

// forget takes worlds that died a while ago off the list of ones to start
// again. The lock must be held.
func (sv *supervisor) forget(after time.Duration) {
	for _, s := range sv.each() {
		if !s.diedAt.IsZero() && time.Since(s.diedAt) >= after {
			s.setUp(false)
		}
	}
}

// resume starts the worlds that were up when the computer went down, if that's
// wanted. Ones that reattach found are left alone.
func (sv *supervisor) resume() {
	sv.mu.Lock()
	defer sv.mu.Unlock()
	if cfg, err := sv.store.LoadConfig(); err != nil || !cfg.Resume {
		return
	}
	for _, name := range sv.store.Up() {
		if _, err := os.Stat(sv.store.WorldDir(name)); errors.Is(err, os.ErrNotExist) {
			if err := sv.store.SetUp(name, false); err != nil {
				log.Print(err)
			}
			continue
		}
		s := sv.server(name)
		if s.live() {
			continue
		}
		log.Printf("starting %s again", name)
		s.resuming = true
		if err := s.start(); err != nil {
			log.Printf("couldn't start %s again: %v", name, err)
			s.state.Error, s.resuming = err.Error(), false
		}
	}
}

// tick refreshes memory use and ends the supervisor once it has nothing to do.
func (sv *supervisor) tick(l net.Listener) {
	for range time.Tick(2 * time.Second) {
		sv.mu.Lock()
		for _, s := range sv.each() {
			if s.proc == nil {
				continue
			}
			if m := s.proc.memory(); m>>20 != s.state.MemoryBytes>>20 {
				s.state.MemoryBytes = m
				s.publish()
			}
		}
		sv.forget(forgetAfter)
		sv.startAuto()
		if len(sv.clients) > 0 || sv.busy() {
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
	out <- Event{Protocol: Protocol}
	sv.clients[out] = struct{}{}
	for _, s := range sv.each() {
		st := s.state
		sv.send(out, Event{State: &st})
		sv.send(out, Event{World: st.World, Reset: true, Log: slices.Clone(s.lines)})
	}
	sv.send(out, Event{Ready: true})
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
				if clash := (clashError{}); errors.As(err, &clash) {
					ev.Clash = clash.files
				}
			}
			sv.mu.Lock()
			defer sv.mu.Unlock()
			sv.send(out, ev)
		}
		if isJob(r.Op) {
			go func() { reply(sv.job(r)) }()
		} else if r.Op == "set" && r.Key == store.BackupFolder { // that folder may take long to answer
			go func() { reply(sv.do(r)) }()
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
// disconnected so that it can't hold up the servers.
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

func (sv *supervisor) do(r Request) (string, error) {
	switch r.Op {
	case "set":
		if r.Key == store.BackupFolder {
			if err := sv.store.CheckBackupFolder(r.Value); err != nil {
				return "", err
			}
		}
		sv.giveWay(r.World)
	case "start", "stop", "restart", "kill":
		sv.giveWay(r.World)
	case "separate":
		for _, name := range sv.store.SharedPort() {
			sv.giveWay(name)
		}
	}
	sv.mu.Lock()
	defer sv.mu.Unlock()
	switch r.Op {
	case "retire":
		return "", sv.retire()
	case "set":
		return sv.set(r)
	case "separate":
		return sv.separate(r.World)
	case "start", "stop", "restart", "kill", "command":
		// A running world is looked up here, since its folder may be damaged.
		s := sv.servers[strings.ToLower(r.World)]
		if s == nil || !s.live() {
			w, err := sv.store.World(r.World)
			if err != nil {
				return "", err
			}
			if s = sv.server(w.Name); r.Op != "start" {
				return "", fmt.Errorf("%s isn't running", w.Name)
			}
		}
		switch r.Op {
		case "start":
			return "", s.start()
		case "stop":
			return "", s.stopForGood()
		case "restart":
			return "", s.startAgain()
		case "kill":
			return "", s.kill()
		}
		return "", s.command(r.Text)
	}
	return "", fmt.Errorf("unknown request %q", r.Op)
}

// retire makes way for a newer build, unless there's still something to look
// after or another window is using this one.
func (sv *supervisor) retire() error {
	sv.forget(0) // the computer evidently isn't shutting down
	if sv.busy() || len(sv.clients) > 1 {
		return errors.New("still in use")
	}
	sv.closing = true // so that nothing new begins
	sv.listener.Close()
	return nil
}

// record saves which servers are running, so that a new supervisor can find
// them if this one dies. The lock must be held.
func (sv *supervisor) record() {
	var list []store.Running
	for _, s := range sv.each() {
		if s.proc != nil {
			list = append(list, store.Running{PID: s.proc.pid, Created: s.proc.created, World: s.state.World, Version: s.state.Version, Port: s.state.Port, Extra: s.extra, StartedAt: s.state.StartedAt, NotSaving: s.copying || s.state.NotSaving})
		}
	}
	if err := sv.store.SaveRunning(list); err != nil {
		log.Printf("couldn't record the running servers: %v", err)
	}
}

// reattach picks up servers that outlived the previous supervisor.
func (sv *supervisor) reattach() {
	sv.mu.Lock()
	defer sv.mu.Unlock()
	for _, rec := range sv.store.Running() {
		p, err := openProcess(rec.PID)
		if err != nil {
			continue
		}
		if p.created != rec.Created || !p.alive() {
			p.close()
			continue
		}
		log.Printf("reattached to %s, pid %d", rec.World, rec.PID)
		if rec.Port == 0 { // started by an older build
			rec.Port = sv.store.Port(rec.World)
		}
		if rec.Extra == nil {
			rec.Extra = sv.store.ExtraPorts(rec.World)
		}
		s := sv.server(rec.World)
		s.proc, s.extra = p, rec.Extra
		s.setUp(true)
		s.state = State{Phase: Running, World: rec.World, Version: rec.Version, Port: rec.Port, StartedAt: rec.StartedAt, PID: rec.PID, Reattached: true, NotSaving: rec.NotSaving}
		go func() {
			p.wait()
			sv.mu.Lock()
			defer sv.mu.Unlock()
			s.finish(nil)
		}()
	}
	sv.record()
}
