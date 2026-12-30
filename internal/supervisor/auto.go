package supervisor

import (
	"errors"
	"fmt"
	"log"
	"strings"
	"sync"
	"time"

	"mcspawner/internal/store"
)

const (
	autoCheck    = time.Minute      // how often to look for worlds that are due
	autoRetry    = time.Hour        // after a failure
	autoPatience = 30 * time.Minute // before a folder counts as stuck
)

// notNow is why something can't be done at the moment, though nothing is wrong.
type notNow struct{ error }

// autoPack is an automatic backup that's reading a world's files. It gives way
// to whatever people want to do with the world.
type autoPack struct {
	cancel, done chan struct{}
	canceled     bool
}

var errGaveWay = notNow{errors.New("something else came up")}

// giveWay ends an automatic backup that's keeping a world busy, and waits until
// it has. The lock must not be held.
func (sv *supervisor) giveWay(name string) {
	sv.mu.Lock()
	s := sv.servers[strings.ToLower(name)]
	if s == nil || s.auto == nil {
		sv.mu.Unlock()
		return
	}
	a := s.auto
	if !a.canceled {
		a.canceled = true
		close(a.cancel)
	}
	sv.mu.Unlock()
	<-a.done
}

// autoKey tells backups to different folders apart, so that a stuck one doesn't
// hold up the folder chosen in its place.
func autoKey(w store.World) string { return strings.ToLower(w.Name) + "\n" + w.BackupFolder }

// startAuto looks for worlds that are due an automatic backup, unless that was
// done just now. The lock must be held.
func (sv *supervisor) startAuto() {
	if sv.closing || time.Now().Before(sv.nextAuto) {
		return
	}
	sv.nextAuto = time.Now().Add(autoCheck)
	go sv.autoBackups()
}

// autoBackups starts the ones that are due. Each goes its own way, since any
// folder may be on a drive that doesn't answer.
func (sv *supervisor) autoBackups() *sync.WaitGroup {
	var all sync.WaitGroup
	worlds, err := sv.store.Worlds()
	if err != nil {
		log.Printf("automatic backups: %v", err)
	}
	sv.mu.Lock()
	defer sv.mu.Unlock()
	for _, w := range worlds {
		if w.BackupFolder == "" || w.Damaged {
			continue
		}
		name, key := strings.ToLower(w.Name), autoKey(w)
		if since, ok := sv.autos[key]; ok {
			if time.Since(since) > autoPatience && w.AutoError == "" {
				sv.autoFailed(w, fmt.Errorf("%s isn't responding", w.BackupFolder))
			}
			continue
		}
		if s := sv.servers[name]; s != nil && !s.settled() || time.Now().Before(sv.retryAuto[name]) {
			continue
		}
		look := time.Since(sv.lookedAuto[name]) > autoRetry
		if look {
			sv.lookedAuto[name] = time.Now()
		}
		sv.autos[key] = time.Now()
		all.Add(1)
		go func() {
			defer all.Done()
			var err error
			due := sv.store.AutoDue(w, time.Now()) || look && sv.store.AutoMissing(w)
			if due {
				err = sv.autoBackup(w)
			}
			sv.mu.Lock()
			defer sv.mu.Unlock()
			delete(sv.autos, key)
			if errors.As(err, &notNow{}) {
				delete(sv.lookedAuto, name)
			} else if err != nil {
				sv.autoFailed(w, err)
			}
			if due {
				sv.broadcast(Event{Reload: true})
			}
		}()
	}
	return &all
}

// autoFailed remembers a failure, unless the world has another folder by now.
// The lock must be held.
func (sv *supervisor) autoFailed(w store.World, why error) {
	log.Printf("automatic backup of %s: %v", w.Name, why)
	if now, err := sv.store.World(w.Name); err != nil || now.BackupFolder != w.BackupFolder {
		return
	}
	sv.retryAuto[strings.ToLower(w.Name)] = time.Now().Add(autoRetry)
	if err := sv.store.AutoFailed(w.Name, why); err != nil {
		log.Printf("couldn't record that: %v", err)
	}
	sv.broadcast(Event{Reload: true})
}

// settled reports whether now is a good time for an automatic backup: not while a
// world is busy, or while people are only just joining. The lock must be held.
func (s *server) settled() bool {
	return s.state.Task == "" && (!s.live() || s.state.Phase == Running && time.Since(s.state.StartedAt) > autoCheck)
}

func (sv *supervisor) autoBackup(w store.World) error {
	file, saved, err := sv.packAuto(&w)
	if err != nil {
		return err
	}
	sv.mu.Lock()
	sv.autos[autoKey(w)] = time.Now() // only now does it depend on the folder
	sv.mu.Unlock()
	return sv.store.SendAuto(w, file, saved)
}

func (sv *supervisor) packAuto(w *store.World) (file string, saved time.Time, err error) {
	sv.packing.Lock() // one at a time is enough work for the computer
	defer sv.packing.Unlock()
	a := &autoPack{cancel: make(chan struct{}), done: make(chan struct{})}
	sv.mu.Lock()
	s := sv.server(w.Name)
	s.auto = a
	sv.mu.Unlock()
	defer func() {
		sv.mu.Lock()
		defer sv.mu.Unlock()
		s.auto = nil
		close(a.done)
	}()
	err = sv.whileQuietUntil(a.cancel, "Making the automatic backup of", w.Name, func(now store.World, progress func(int), check func() error) (err error) {
		if now.BackupFolder != w.BackupFolder {
			return notNow{errors.New("the folder was changed")}
		}
		*w = now
		file, saved, err = sv.store.PackAuto(w.Name, progress, func() error {
			select {
			case <-a.cancel:
				return errGaveWay
			default:
			}
			if check != nil {
				return check()
			}
			return nil
		})
		return err
	})
	return file, saved, err
}
