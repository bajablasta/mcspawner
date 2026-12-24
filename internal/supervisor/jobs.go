package supervisor

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log"
	"os"
	"path/filepath"
	"time"

	"mcspawner/internal/fetch"
	"mcspawner/internal/store"
)

const saveTimeout = 60 * time.Second

func isJob(op string) bool {
	switch op {
	case "backup", "restore", "import", "export", "update", "allow", "disallow", "delete", "undelete":
		return true
	}
	return false
}

// job runs a slow file operation. Only one runs at a time, and it carries on
// even if the client that asked for it goes away.
func (sv *supervisor) job(r Request) (string, error) {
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
		return "Restored " + r.World, sv.undelete(r.File, r.World)
	case "allow", "disallow":
		return sv.allow(r.World, r.Value, r.Op == "allow")
	case "export":
		return sv.export(r.World, r.Target)
	case "import":
		return "Imported " + r.World, sv.importWorld(r)
	}
	return "", fmt.Errorf("unknown request %q", r.Op)
}

// begin claims the single task slot. The lock must be held.
func (sv *supervisor) begin(task string) error {
	if sv.state.Task != "" {
		return errors.New("busy: " + sv.state.Task)
	}
	sv.state.Task = task
	sv.publish()
	return nil
}

func (sv *supervisor) end() {
	sv.mu.Lock()
	defer sv.mu.Unlock()
	sv.state.Task = ""
	sv.publish()
}

func (sv *supervisor) progress(task string) func(int) {
	last := 0
	return func(p int) {
		if p < last+5 {
			return
		}
		last = p
		sv.mu.Lock()
		defer sv.mu.Unlock()
		sv.state.Task = fmt.Sprintf("%s (%d%%)", task, p)
		sv.publish()
	}
}

// whileQuiet runs copy while nothing is writing to the world. A running server
// first saves everything and then holds off saving until the copy is done. The
// check it passes on fails if the server went away in the meantime.
func (sv *supervisor) whileQuiet(verb, name string, copy func(w store.World, task string, check func() error) error) error {
	sv.mu.Lock()
	w, err := sv.store.World(name)
	live := err == nil && sv.state.World == w.Name && sv.state.Phase != Stopped
	switch {
	case err != nil:
	case live && sv.state.Phase != Running:
		err = fmt.Errorf("%s is %s; try again in a moment", w.Name, sv.state.Phase)
	case live && sv.stdin == nil:
		err = errors.New("restart or stop the server first, so its files can be saved safely")
	}
	task := verb + " " + w.Name
	if err == nil {
		err = sv.begin(task)
	}
	if err != nil {
		sv.mu.Unlock()
		return err
	}
	defer sv.end()
	if !live {
		sv.mu.Unlock()
		return copy(w, task, nil)
	}
	proc := sv.proc
	saved := make(chan struct{})
	sv.saved, sv.copying = saved, true
	_, err = io.WriteString(sv.stdin, "save-off\nsave-all flush\n")
	sv.mu.Unlock()
	defer func() {
		sv.mu.Lock()
		defer sv.mu.Unlock()
		sv.saved, sv.copying = nil, false
		if sv.proc == proc && sv.stdin != nil {
			io.WriteString(sv.stdin, "save-on\n")
		}
	}()
	if err != nil {
		return err
	}
	select {
	case <-saved:
	case <-time.After(saveTimeout):
		return errors.New("the server took too long to save, so nothing was copied")
	}
	check := func() error {
		sv.mu.Lock()
		defer sv.mu.Unlock()
		if sv.proc != proc {
			return errors.New("the server stopped partway through, so the copy was discarded")
		}
		return nil
	}
	if err := check(); err != nil {
		return err
	}
	return copy(w, task, check)
}

func (sv *supervisor) backup(name string) (b store.Backup, err error) {
	err = sv.whileQuiet("Backing up", name, func(w store.World, task string, check func() error) error {
		if b, err = sv.store.Backup(w.Name, store.Manual, sv.progress(task), check); err != nil {
			return err
		}
		return sv.store.Prune(w.Name, "")
	})
	return b, err
}

func (sv *supervisor) export(name, target string) (msg string, err error) {
	err = sv.whileQuiet("Exporting", name, func(w store.World, task string, check func() error) error {
		if target == "" {
			target = sv.store.ExportName(w.Name)
		}
		cfg, err := sv.store.LoadConfig()
		if err != nil {
			return err
		}
		msg = fmt.Sprintf("Exported to Singleplayer as %s. Play it in %s.", target, w.Version)
		return sv.store.Export(w.Name, target, cfg.Owner, sv.progress(task), check)
	})
	return msg, err
}

// update moves a stopped world to a newer version. Minecraft converts the
// world's files the next time it starts.
func (sv *supervisor) update(name, version string) error {
	sv.mu.Lock()
	w, err := sv.store.World(name)
	switch {
	case err != nil:
	case sv.state.World == w.Name && sv.state.Phase != Stopped:
		err = fmt.Errorf("stop %s before updating it", w.Name)
	case w.Version == version:
		err = fmt.Errorf("%s is already on %s", w.Name, version)
	}
	task := "Updating " + w.Name
	if err == nil {
		err = sv.begin(task)
	}
	sv.mu.Unlock()
	if err != nil {
		return err
	}
	defer sv.end()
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
	if _, err := fetch.Ensure(ctx, sv.store, version, func(msg string) {
		sv.mu.Lock()
		defer sv.mu.Unlock()
		sv.state.Task = msg
		sv.publish()
	}); err != nil {
		return err
	}
	if saved == "" && errors.Is(err, os.ErrNotExist) {
		return sv.store.SetVersion(w.Name, version) // never started: nothing to back up
	}
	b, err := sv.store.Backup(w.Name, store.BeforeUpdate, sv.progress("Backing up "+w.Name), nil)
	if err != nil {
		return fmt.Errorf("couldn't back up %s, so it wasn't updated: %w", w.Name, err)
	}
	if err := sv.store.SetVersion(w.Name, version); err != nil {
		return err
	}
	return sv.store.Prune(w.Name, b.File)
}

// set changes one setting. The lock must be held.
func (sv *supervisor) set(r Request) (string, error) {
	if sv.state.Task != "" {
		return "", errors.New("busy: " + sv.state.Task)
	}
	w, err := sv.store.World(r.World)
	if err != nil {
		return "", err
	}
	if err := sv.store.Set(w.Name, r.Key, r.Value); err != nil {
		return "", err
	}
	if sv.state.World == w.Name && sv.state.Phase != Stopped {
		sv.state.NeedsRestart = true
		sv.publish()
		return "Saved. Applies after a restart.", nil
	}
	return "Saved", nil
}

func (sv *supervisor) restore(name, file string) error {
	sv.mu.Lock()
	w, err := sv.store.World(name)
	if err == nil && sv.state.World == w.Name && sv.state.Phase != Stopped {
		err = fmt.Errorf("stop %s before restoring it", w.Name)
	}
	task := "Restoring " + w.Name
	if err == nil {
		err = sv.begin(task)
	}
	sv.mu.Unlock()
	if err != nil {
		return err
	}
	defer sv.end()
	return sv.store.Restore(w.Name, file, sv.progress(task))
}

func (sv *supervisor) delete(name string) error {
	sv.mu.Lock()
	w, err := sv.store.World(name)
	if err == nil && sv.state.World == w.Name && sv.state.Phase != Stopped {
		err = fmt.Errorf("stop %s before deleting it", w.Name)
	}
	task := "Deleting " + w.Name
	if err == nil {
		err = sv.begin(task)
	}
	sv.mu.Unlock()
	if err != nil {
		return err
	}
	defer sv.end()
	if err := sv.store.Delete(w.Name, sv.progress(task)); err != nil {
		return err
	}
	sv.mu.Lock()
	defer sv.mu.Unlock()
	if sv.state.Phase == Stopped && sv.state.World == w.Name {
		sv.state.World, sv.state.Error = "", ""
	}
	return nil
}

func (sv *supervisor) undelete(dir, name string) error {
	task := "Restoring " + name
	sv.mu.Lock()
	err := sv.begin(task)
	sv.mu.Unlock()
	if err != nil {
		return err
	}
	defer sv.end()
	return sv.store.Undelete(dir, name, sv.progress(task))
}

func (sv *supervisor) importWorld(r Request) error {
	task := "Importing " + r.World
	sv.mu.Lock()
	err := sv.begin(task)
	sv.mu.Unlock()
	if err != nil {
		return err
	}
	defer sv.end()
	info, err := store.ReadLevel(r.Source)
	if err != nil {
		return fmt.Errorf("couldn't read that world: %w", err)
	}
	if err := fetch.CheckUpgrade(context.Background(), info.Version, r.Version); err != nil {
		return err
	}
	return sv.store.Import(r.Source, r.World, r.Version, sv.progress(task))
}

// switchTo stops the current world, backs it up, then starts another. The lock
// must be held.
func (sv *supervisor) switchTo(name string) error {
	w, err := sv.store.World(name)
	if err != nil {
		return err
	}
	if sv.state.Phase == Stopped {
		return sv.start(w.Name)
	}
	if sv.state.World == w.Name {
		return fmt.Errorf("%s is already %s", w.Name, sv.state.Phase)
	}
	if sv.state.Phase == Stopping {
		return errors.New("the server is still stopping; try again in a moment")
	}
	if sv.state.Task != "" {
		return errors.New("busy: " + sv.state.Task)
	}
	if err := sv.stop(); err != nil {
		return err
	}
	sv.next = w.Name
	return nil
}

// finishSwitch runs once the old world has stopped, with the task slot held.
// It leaves everything stopped if the backup fails.
func (sv *supervisor) finishSwitch(from, to string) {
	_, err := sv.store.Backup(from, store.BeforeSwitch, sv.progress("Backing up "+from), nil)
	if err == nil {
		if pruneErr := sv.store.Prune(from, ""); pruneErr != nil {
			log.Printf("couldn't remove old backups of %s: %v", from, pruneErr)
		}
	}
	sv.mu.Lock()
	defer sv.mu.Unlock()
	sv.state.Task = ""
	if err != nil {
		err = fmt.Errorf("couldn't back up %s, so %s wasn't started: %w", from, to, err)
	} else {
		err = sv.start(to)
	}
	if err != nil {
		sv.state.Error = err.Error()
	}
	sv.publish()
}

// Size formats a file size for people.
func Size(n int64) string {
	if n < 1<<20 {
		return fmt.Sprintf("%d KB", (n+1023)>>10)
	}
	return fmt.Sprintf("%d MB", (n+1<<19)>>20)
}
