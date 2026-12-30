package supervisor

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"

	"mcspawner/internal/fetch"
	"mcspawner/internal/store"
)

const saveTimeout = 60 * time.Second

func isJob(op string) bool {
	switch op {
	case "create", "backup", "restore", "import", "export", "update", "allow", "disallow", "delete", "undelete",
		"create-fabric", "create-pack", "add-mod", "add-pack", "remove-mod", "mod-on", "mod-off", "icon", "icon-file":
		return true
	}
	return false
}

// job runs a slow file operation. Each world has at most one at a time, and it
// carries on even if the client that asked for it goes away.
func (sv *supervisor) job(r Request) (string, error) {
	sv.giveWay(r.World)
	switch r.Op {
	case "backup":
		b, err := sv.backup(r.World)
		if err != nil {
			return "", err
		}
		return fmt.Sprintf("Backed up %s (%s)", r.World, Size(b.Size)), nil
	case "restore":
		return "Restored " + r.World, sv.restore(r.World, r.File)
	case "update":
		return fmt.Sprintf("%s will open in %s from now on", r.World, r.Version), sv.update(r.World, r.Version)
	case "delete":
		return "Deleted " + r.World + ". You can restore it from Add world.", sv.delete(r.World)
	case "undelete":
		return sv.undelete(r.File, r.World)
	case "icon":
		return sv.newIcon(r.World, func(w store.World) (string, error) { return sv.drawIcon(w, r.Value, r.Key) })
	case "icon-file":
		return sv.newIcon(r.World, func(w store.World) (string, error) {
			return "your custom icon", sv.store.SetCustomIcon(w.Name, r.Value)
		})
	case "allow", "disallow":
		return sv.allow(r.World, r.Value, r.Op == "allow")
	case "export":
		return sv.export(r.World, r.Target)
	case "add-mod":
		return sv.addMod(r.World, r.Value, r.Version)
	case "add-pack":
		return sv.addPack(r.World, r.Value, r.Version, r.Settings)
	case "remove-mod":
		return sv.removeMod(r.World, r.Value)
	case "mod-on", "mod-off":
		return sv.turnMod(r.World, r.Value, r.Op == "mod-on")
	case "create", "create-fabric":
		return "Created " + r.World, sv.create(r)
	case "create-pack":
		return sv.createPack(r)
	case "import":
		return "Imported " + r.World, sv.importWorld(r)
	}
	return "", fmt.Errorf("unknown request %q", r.Op)
}

// begin claims a world's task slot. The lock must be held.
func (s *server) begin(task string) error {
	if s.sv.closing {
		return notNow{errors.New("the app is being updated; try again in a moment")}
	}
	if s.state.Task != "" {
		return notNow{errors.New("busy: " + s.state.Task)}
	}
	s.state.Task = task
	s.publish()
	return nil
}

func (s *server) end() { s.setTask("") }

func (s *server) setTask(task string) {
	s.sv.mu.Lock()
	defer s.sv.mu.Unlock()
	s.state.Task = task
	s.publish()
}

// claim starts a task that needs its world to be stopped.
func (sv *supervisor) claim(name, verb, doing string) (*server, store.World, error) {
	return sv.claimFound(sv.store.World, name, verb, doing)
}

func (sv *supervisor) claimFound(find func(string) (store.World, error), name, verb, doing string) (*server, store.World, error) {
	sv.mu.Lock()
	defer sv.mu.Unlock()
	w, err := find(name)
	if err != nil {
		return nil, w, err
	}
	s := sv.server(w.Name)
	if s.live() {
		return nil, w, fmt.Errorf("stop %s before %s it", w.Name, doing)
	}
	return s, w, s.begin(verb + " " + w.Name)
}

func (s *server) progress(task string) func(int) {
	last := 0
	return func(p int) {
		if p < last+5 {
			return
		}
		last = p
		s.setTask(fmt.Sprintf("%s (%d%%)", task, p))
	}
}

// whileQuiet runs copy while nothing is writing to the world. A running server
// first saves everything and then holds off saving until the copy is done. The
// check it passes on fails if the server went away in the meantime.
func (sv *supervisor) whileQuiet(verb, name string, copy func(w store.World, progress func(int), check func() error) error) error {
	return sv.whileQuietUntil(nil, verb, name, copy)
}

// whileQuietUntil gives up waiting for the server once cancel is closed.
func (sv *supervisor) whileQuietUntil(cancel <-chan struct{}, verb, name string, copy func(w store.World, progress func(int), check func() error) error) error {
	sv.mu.Lock()
	w, err := sv.store.World(name)
	if err != nil {
		sv.mu.Unlock()
		return err
	}
	s := sv.server(w.Name)
	live := s.live()
	switch {
	case live && s.state.Phase != Running:
		err = notNow{fmt.Errorf("%s is %s; try again in a moment", w.Name, s.state.Phase)}
	case live && s.stdin == nil:
		err = fmt.Errorf("restart or stop %s first, so its files can be saved safely", w.Name)
	default:
		err = s.begin(verb + " " + w.Name)
	}
	if err != nil {
		sv.mu.Unlock()
		return err
	}
	defer s.end()
	progress := s.progress(verb + " " + w.Name)
	if !live {
		sv.mu.Unlock()
		return copy(w, progress, nil)
	}
	proc := s.proc
	saved := make(chan struct{})
	s.saved, s.copying = saved, true
	sv.record() // before it holds off, in case this supervisor dies meanwhile
	_, err = io.WriteString(s.stdin, "save-off\nsave-all flush\n")
	sv.mu.Unlock()
	defer func() {
		sv.mu.Lock()
		defer sv.mu.Unlock()
		s.saved, s.copying = nil, false
		if s.proc == proc && s.stdin != nil {
			io.WriteString(s.stdin, "save-on\n")
		}
		sv.record()
	}()
	if err != nil {
		return err
	}
	select {
	case <-saved:
	case <-cancel:
		return errGaveWay
	case <-time.After(saveTimeout):
		return errors.New("the server took too long to save, so nothing was copied")
	}
	check := func() error {
		sv.mu.Lock()
		defer sv.mu.Unlock()
		if s.proc != proc {
			return notNow{errors.New("the server stopped partway through, so the copy was discarded")}
		}
		return nil
	}
	if err := check(); err != nil {
		return err
	}
	return copy(w, progress, check)
}

func (sv *supervisor) backup(name string) (b store.Backup, err error) {
	err = sv.whileQuiet("Backing up", name, func(w store.World, progress func(int), check func() error) error {
		b, err = sv.store.Backup(w.Name, store.Manual, progress, check)
		return err
	})
	return b, err
}

func (sv *supervisor) export(name, target string) (msg string, err error) {
	w, err := sv.store.World(name)
	if err != nil {
		return "", err
	}
	if target == "" {
		target = sv.store.ExportName(w.Name)
	}
	key := strings.ToLower(target)
	sv.mu.Lock()
	taken := sv.exporting[key]
	sv.exporting[key] = true
	sv.mu.Unlock()
	if taken {
		return "", fmt.Errorf("another world is being exported as %s", target)
	}
	defer func() {
		sv.mu.Lock()
		defer sv.mu.Unlock()
		delete(sv.exporting, key)
	}()
	err = sv.whileQuiet("Exporting", w.Name, func(w store.World, progress func(int), check func() error) error {
		cfg, err := sv.store.LoadConfig()
		if err != nil {
			return err
		}
		msg = fmt.Sprintf("Exported to Singleplayer as %s. Play it in %s.", target, w.Version)
		if w.Fabric != "" {
			msg = fmt.Sprintf("Exported to Singleplayer as %s. Only open it in %s with Fabric and the same mods.", target, w.Version)
		}
		return sv.store.Export(w.Name, target, cfg.Owner, progress, check)
	})
	return msg, err
}

// update moves a stopped world to a newer version. Minecraft converts the
// world's files the next time it starts.
func (sv *supervisor) update(name, version string) error {
	s, w, err := sv.claim(name, "Updating", "updating")
	if err != nil {
		return err
	}
	defer s.end()
	if w.Version == version {
		return fmt.Errorf("%s is already on %s", w.Name, version)
	}
	if w.Fabric != "" {
		return errors.New("changing the Minecraft version of a Fabric world isn't possible yet, since its mods have to match")
	}
	ctx := context.Background()
	// What the world was really saved with counts, not what it's set to.
	saved := ""
	info, err := store.ReadLevel(filepath.Join(sv.store.WorldDir(w.Name), "world"))
	if err == nil {
		saved = info.Version
	} else if !errors.Is(err, os.ErrNotExist) {
		return err
	}
	if err := fetch.CheckUpgrade(ctx, saved, version); err != nil {
		return err
	}
	// Download first, so that a failure here changes nothing.
	unlock, lockErr := fetch.LockVersion(ctx, version, func() { s.setTask("Waiting for another world on " + version + " to load") })
	if lockErr != nil {
		return lockErr
	}
	_, fetchErr := fetch.Ensure(ctx, sv.store, version, s.setTask)
	unlock()
	if fetchErr != nil {
		return fetchErr
	}
	if saved == "" && errors.Is(err, os.ErrNotExist) {
		return sv.store.SetVersion(w.Name, version) // never started: nothing to back up
	}
	if _, err := sv.store.Backup(w.Name, store.BeforeUpdate, s.progress("Backing up "+w.Name), nil); err != nil {
		return fmt.Errorf("couldn't back up %s, so it wasn't updated: %w", w.Name, err)
	}
	return sv.store.SetVersion(w.Name, version)
}

// set changes one setting. The lock must be held.
func (sv *supervisor) set(r Request) (string, error) {
	w, err := sv.store.World(r.World)
	if err != nil {
		return "", err
	}
	s := sv.server(w.Name)
	if s.state.Task != "" {
		return "", errors.New("busy: " + s.state.Task)
	}
	if store.IsPort(r.Key) && (s.state.Phase == Preparing || s.state.Phase == Starting) {
		return "", fmt.Errorf("%s is starting; try again in a moment", w.Name) // it may have read the old one
	}
	if err := sv.store.Set(w.Name, r.Key, r.Value); err != nil {
		return "", err
	}
	sv.broadcast(Event{Reload: true})
	if r.Key == store.BackupFolder {
		if r.Value == "" {
			return "Automatic backups are off", nil
		}
		// Soon, so that a folder that doesn't work is noticed.
		delete(sv.retryAuto, strings.ToLower(w.Name))
		delete(sv.lookedAuto, strings.ToLower(w.Name))
		sv.nextAuto = time.Now()
		return "Saved. The first backup is made in a moment, if the world has been played.", nil
	}
	if s.live() && !store.IsBackup(r.Key) {
		s.state.NeedsRestart = true
		s.publish()
		return "Saved. Applies after a restart.", nil
	}
	return "Saved", nil
}

// separate gives every world a port of its own. The lock must be held.
func (sv *supervisor) separate(name string) (string, error) {
	keep, err := sv.store.World(name)
	if err != nil {
		return "", err
	}
	shared := sv.store.SharedPort()
	for _, other := range shared {
		s := sv.server(other)
		if s.state.Task != "" {
			return "", errors.New("busy: " + s.state.Task)
		}
		if s.live() && other != keep.Name {
			return "", fmt.Errorf("%s is running, so it has to be the one that keeps its port", other)
		}
	}
	if err := sv.store.SeparatePorts(keep.Name); err != nil {
		return "", err
	}
	sv.broadcast(Event{Reload: true})
	var parts []string
	for _, other := range shared {
		if other != keep.Name {
			parts = append(parts, fmt.Sprintf("%s is now on port %d", other, sv.store.Port(other)))
		}
	}
	return fmt.Sprintf("%s keeps port %d. %s.", keep.Name, sv.store.Port(keep.Name), strings.Join(parts, ", ")), nil
}

func (sv *supervisor) restore(name, file string) error {
	s, w, err := sv.claimFound(sv.store.Find, name, "Restoring", "restoring") // even a damaged one
	if err != nil {
		return err
	}
	defer s.end()
	return sv.store.Restore(w.Name, file, s.progress("Restoring "+w.Name))
}

func (sv *supervisor) delete(name string) error {
	s, w, err := sv.claim(name, "Deleting", "deleting")
	if err != nil {
		return err
	}
	defer s.end()
	if err := sv.store.Delete(w.Name, s.progress("Deleting "+w.Name)); err != nil {
		return err
	}
	sv.mu.Lock()
	defer sv.mu.Unlock()
	s.lines, s.state.Error = nil, ""
	sv.broadcast(Event{World: w.Name, Reset: true})
	return nil
}

// claimNew starts a task that adds a world.
func (sv *supervisor) claimNew(name, task string) (*server, error) {
	if err := store.ValidName(name); err != nil {
		return nil, fmt.Errorf("world name: %w", err)
	}
	sv.mu.Lock()
	defer sv.mu.Unlock()
	if w, err := sv.store.Find(name); err == nil {
		return nil, fmt.Errorf("a world called %q already exists", w.Name)
	}
	s := sv.server(name)
	if s.live() { // its folder has gone missing
		return nil, fmt.Errorf("stop %s first", s.state.World)
	}
	return s, s.begin(task)
}

func (sv *supervisor) undelete(dir, name string) (string, error) {
	task := "Restoring " + name
	s, err := sv.claimNew(name, task)
	if err != nil {
		return "", err
	}
	defer s.end()
	if err := sv.store.Undelete(dir, name, s.progress(task)); err != nil {
		return "", err
	}
	return fmt.Sprintf("Restored %s, on port %d", name, sv.store.Port(name)), nil
}

func (sv *supervisor) create(r Request) error {
	s, err := sv.claimNew(r.World, "Creating "+r.World)
	if err != nil {
		return err
	}
	defer s.end()
	if err := fetch.CheckVersion(context.Background(), r.Version); err != nil {
		return err
	}
	w := store.World{Name: r.World, Version: r.Version, MemoryMB: r.MemoryMB}
	if r.Op == "create-fabric" { // not a field, which an older supervisor would ignore
		if w.Fabric, err = fetch.LatestFabric(context.Background(), r.Version); err != nil {
			return err
		}
	}
	return sv.store.CreateWorldWith(w, r.Props)
}

func (sv *supervisor) importWorld(r Request) error {
	task := "Importing " + r.World
	s, err := sv.claimNew(r.World, task)
	if err != nil {
		return err
	}
	defer s.end()
	info, err := store.ReadLevel(r.Source)
	if err != nil {
		return fmt.Errorf("couldn't read that world: %w", err)
	}
	if err := fetch.CheckUpgrade(context.Background(), info.Version, r.Version); err != nil {
		return err
	}
	return sv.store.Import(r.Source, r.World, r.Version, s.progress(task))
}

// Size formats a file size for people.
func Size(n int64) string {
	if n < 1<<20 {
		return fmt.Sprintf("%d KB", (n+1023)>>10)
	}
	return fmt.Sprintf("%d MB", (n+1<<19)>>20)
}
