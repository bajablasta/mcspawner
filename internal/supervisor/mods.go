package supervisor

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"slices"
	"strings"

	"mcspawner/internal/fetch"
	"mcspawner/internal/store"
)

// changeMods runs change on a stopped Fabric world's list of mods, then saves
// what it returns. If the world has been played, it's backed up first: taking
// out a mod can cost a world everything that mod added. Then also runs after
// that backup, for changes to more than the list.
func (sv *supervisor) changeMods(name string, change modChange, then ...func(w store.World) error) (string, error) {
	return sv.changeModsAnd(name, new(bool), change, then...)
}

type modChange func(ctx context.Context, w store.World, mods []store.Mod, report fetch.Progress) ([]store.Mod, string, error)

// changeModsAnd makes the backup in any case if change sets always.
func (sv *supervisor) changeModsAnd(name string, always *bool, change func(ctx context.Context, w store.World, mods []store.Mod, report fetch.Progress) ([]store.Mod, string, error), then ...func(w store.World) error) (string, error) {
	s, w, err := sv.claim(name, "Changing the mods of", "changing the mods on")
	if err != nil {
		return "", err
	}
	defer s.end()
	if w.Fabric == "" {
		return "", fmt.Errorf("%s is a vanilla world, and mods need a Fabric one", w.Name)
	}
	mods, err := sv.store.Mods(w.Name)
	if err != nil {
		return "", err
	}
	mods, msg, err := change(context.Background(), w, slices.Clone(mods), s.setTask)
	if err != nil {
		return "", err
	}
	played, err := sv.store.PlayedSinceModBackup(w.Name)
	if err != nil {
		return "", err
	}
	if played || *always {
		if _, err := sv.store.Backup(w.Name, store.BeforeMods, s.progress("Backing up "+w.Name), nil); err != nil {
			return "", fmt.Errorf("couldn't back up %s, so its mods weren't changed: %w", w.Name, err)
		}
	}
	for _, f := range then {
		if err := f(w); err != nil {
			return "", err
		}
	}
	return msg, sv.store.SaveMods(w.Name, mods)
}

func indexMod(mods []store.Mod, project string) int {
	return slices.IndexFunc(mods, func(m store.Mod) bool { return m.Project == project })
}

// addMod adds a mod and whatever it needs, or moves it to another version.
func (sv *supervisor) addMod(name, project, version string) (string, error) {
	fabric := ""
	return sv.changeMods(name, func(ctx context.Context, w store.World, mods []store.Mod, report fetch.Progress) ([]store.Mod, string, error) {
		report("Looking up the mod")
		p, err := fetch.PlanMod(ctx, mods, project, version, w.Version)
		if err != nil {
			return nil, "", err
		}
		add := append([]store.Mod{p.Mod}, p.Extra...)
		if err := fetch.EnsureMods(ctx, sv.store, add, report); err != nil {
			return nil, "", err
		}
		if need := fetch.NeedsLoader(sv.store, add); fetch.NewerLoader(need, w.Fabric) {
			if fabric, err = fetch.LatestFabric(ctx, w.Version); err != nil {
				return nil, "", err
			}
			if fetch.NewerLoader(need, fabric) {
				return nil, "", fmt.Errorf("%s needs Fabric %s, which isn't out yet", p.Mod.Title, need)
			}
		}
		msg := "Added " + p.Mod.Title + " " + p.Mod.Number
		var extra []string
		for i, m := range add {
			if i > 0 {
				extra = append(extra, m.Title)
			}
			if at := indexMod(mods, m.Project); at >= 0 {
				had := mods[at]
				m.Pack, m.Also, m.Mine = had.Pack, had.Also, had.Mine
				m.Moved = had.Pack != nil && (had.Moved || had.Version != m.Version)
				mods[at] = m
			} else {
				mods = append(mods, m)
			}
		}
		mods = dropUnneeded(mods) // the version it had may have needed something else
		if len(extra) > 0 {
			msg += ", and " + strings.Join(extra, ", ") + " because it needs it"
		}
		if len(p.Missing) > 0 {
			msg += ". It also needs " + strings.Join(p.Missing, ", ") + ", which you have to add yourself"
		}
		if fabric != "" {
			msg += ". Fabric was updated to " + fabric + " for it"
		}
		return mods, msg, nil
	}, func(w store.World) error {
		if fabric == "" {
			return nil
		}
		return sv.store.SetFabric(w.Name, fabric)
	})
}

// removeMod removes a mod, or a whole modpack with its settings.
func (sv *supervisor) removeMod(name, project string) (string, error) {
	pack := false
	return sv.changeMods(name, func(_ context.Context, w store.World, mods []store.Mod, _ fetch.Progress) ([]store.Mod, string, error) {
		i := indexMod(mods, project)
		if i < 0 {
			if p := findPack(mods, project); p != nil {
				pack = true
				return dropUnneeded(freePack(mods, project)), "Removed " + p.Title, nil
			}
			return nil, "", errors.New("that mod isn't in " + w.Name)
		}
		title := mods[i].Title
		return dropUnneeded(slices.Delete(mods, i, i+1)), "Removed " + title, nil
	}, func(w store.World) error {
		if !pack {
			return nil
		}
		return sv.store.RemovePackFiles(w.Name, project)
	})
}

func findPack(mods []store.Mod, project string) *store.Pack {
	for _, p := range store.PacksIn(mods) {
		if p.Project == project {
			return &p
		}
	}
	return nil
}

// freePack takes a modpack's name off its mods. Ones that another modpack has
// or that somebody added stay theirs. The rest are left to dropUnneeded, which
// keeps those that mods from elsewhere can't do without.
func freePack(mods []store.Mod, project string) []store.Mod {
	mods = slices.Clone(mods)
	for i, m := range mods {
		if !m.InPack(project) {
			continue
		}
		others := slices.DeleteFunc(m.Packs(), func(p store.Pack) bool { return p.Project == project })
		if len(others) > 0 {
			mods[i].Pack, mods[i].Also = &others[0], others[1:]
		} else {
			mods[i].Pack, mods[i].Also, mods[i].Moved = nil, nil, false
			mods[i].Auto, mods[i].Mine = !m.Mine, false
		}
	}
	return mods
}

// withPack puts a modpack's mods in a list, in place of another version of the
// same modpack. Its mods that were turned off stay off, but one that was off
// before the modpack came is turned on, since the others may need it.
func withPack(mods []store.Mod, p *fetch.Pack) []store.Mod {
	before := mods
	mods = freePack(mods, p.Ref.Project)
	for _, m := range p.Mods {
		if at := indexMod(mods, m.Project); at >= 0 {
			had, was := mods[at], before[at]
			m.Off = was.Off && was.InPack(p.Ref.Project)
			m.Also, m.Mine = had.Packs(), had.Mine || had.Pack == nil && !had.Auto
			mods[at] = m
		} else {
			mods = append(mods, m)
		}
	}
	return dropUnneeded(mods)
}

// addPack adds a modpack's server mods and settings to a world, or moves it to
// another version of the modpack.
func (sv *supervisor) addPack(name, project, version, settings string) (string, error) {
	var p *fetch.Pack
	var keep []string
	backup := false
	defer func() {
		if p != nil {
			p.Close()
		}
	}()
	return sv.changeModsAnd(name, &backup, func(ctx context.Context, w store.World, mods []store.Mod, report fetch.Progress) ([]store.Mod, string, error) {
		report("Looking up the modpack")
		var err error
		if p, err = fetch.OpenPack(ctx, sv.store, project, version, w.Version, report); err != nil {
			return nil, "", err
		}
		if old := findPack(mods, p.Ref.Project); old != nil && !sv.store.KnowsPackFiles(w.Name, old.Project) {
			sv.recallPack(ctx, w, *old, p, report)
		}
		mine, clash, err := sv.store.ComparePackFiles(w.Name, p.Ref.Project, p.Files)
		if err != nil {
			return nil, "", err
		}
		switch keep = mine; {
		case len(clash) == 0:
		case settings == Keep:
			keep = append(keep, clash...)
		case settings == Replace:
			backup = true
		default:
			return nil, "", clashError{clash}
		}
		if err := p.Fetch(ctx, sv.store, report); err != nil {
			return nil, "", err
		}
		msg := packAdded(p)
		if len(keep) > 0 {
			msg += " Kept " + plural(len(keep), "settings file") + " that you or a mod had changed."
		}
		if backup {
			msg += " Your old settings are in the backup made just before."
		}
		return withPack(mods, p), msg, nil
	}, func(w store.World) error {
		if fetch.NewerLoader(p.Loader, w.Fabric) {
			if err := sv.store.SetFabric(w.Name, p.Loader); err != nil {
				return err
			}
		}
		return sv.store.AddPackFiles(w.Name, p.Ref.Project, p.Files, keep)
	})
}

// recallPack finds out what the version of a modpack that a world has brought
// along, for worlds from before that was written down. If that can't be done,
// files that differ just look changed.
func (sv *supervisor) recallPack(ctx context.Context, w store.World, old store.Pack, next *fetch.Pack, report fetch.Progress) {
	if old.Version == next.Ref.Version {
		sv.store.NotePackFiles(w.Name, old.Project, next.Files)
		return
	}
	p, err := fetch.OpenPack(ctx, sv.store, old.Project, old.Version, w.Version, report)
	if err != nil {
		return
	}
	defer p.Close()
	sv.store.NotePackFiles(w.Name, old.Project, p.Files)
}

func packAdded(p *fetch.Pack) string {
	msg := fmt.Sprintf("Added %s %s, with %d mods.", p.Ref.Title, p.Ref.Number, len(p.Mods))
	if p.Players > 0 {
		msg += fmt.Sprintf(" Left out %d that only players need.", p.Players)
	}
	return msg
}

// createPack makes a world with a modpack, once everything has been downloaded.
func (sv *supervisor) createPack(r Request) (string, error) {
	s, err := sv.claimNew(r.World, "Creating "+r.World)
	if err != nil {
		return "", err
	}
	defer s.end()
	ctx := context.Background()
	p, err := fetch.OpenPack(ctx, sv.store, r.Pack, r.Value, "", s.setTask)
	if err != nil {
		return "", err
	}
	defer p.Close()
	if err := fetch.CheckVersion(ctx, p.Game); err != nil {
		return "", err
	}
	if err := p.Fetch(ctx, sv.store, s.setTask); err != nil {
		return "", err
	}
	// The newest Fabric runs mods made for older ones, but not the other way
	// round, and more mods may be added later.
	fabric, err := fetch.LatestFabric(ctx, p.Game)
	if err != nil {
		return "", err
	}
	if fetch.NewerLoader(p.Loader, fabric) {
		fabric = p.Loader
	}
	w := store.World{Name: r.World, Version: p.Game, Fabric: fabric, MemoryMB: r.MemoryMB}
	return "Created " + r.World + ". " + packAdded(p), sv.store.CreatePackWorld(w, r.Props, p.Mods, p.Files)
}

// turnMod keeps a mod in the list without loading it. Turning one on brings
// what it needs with it.
func (sv *supervisor) turnMod(name, project string, on bool) (string, error) {
	return sv.changeMods(name, func(_ context.Context, w store.World, mods []store.Mod, _ fetch.Progress) ([]store.Mod, string, error) {
		i := indexMod(mods, project)
		if i < 0 {
			return nil, "", errors.New("that mod isn't in " + w.Name)
		}
		if !on {
			mods[i].Off = true
			return mods, "Turned off " + mods[i].Title, nil
		}
		queue := []string{project}
		for seen := map[string]bool{}; len(queue) > 0; queue = queue[1:] {
			if at := indexMod(mods, queue[0]); at >= 0 && !seen[queue[0]] {
				mods[at].Off = false
				queue = append(queue, mods[at].Needs...)
			}
			seen[queue[0]] = true
		}
		return mods, "Turned on " + mods[i].Title, nil
	})
}

// dropUnneeded removes mods that only came along for others that are gone now.
func dropUnneeded(mods []store.Mod) []store.Mod {
	keep := map[string]bool{}
	var queue []string
	for _, m := range mods {
		if !m.Auto {
			queue = append(queue, m.Project)
		}
	}
	for ; len(queue) > 0; queue = queue[1:] {
		if at := indexMod(mods, queue[0]); at >= 0 && !keep[queue[0]] {
			keep[queue[0]] = true
			queue = append(queue, mods[at].Needs...)
		}
	}
	return slices.DeleteFunc(mods, func(m store.Mod) bool { return !keep[m.Project] })
}

// launchArgs is everything after "java" that starts a world's server.
func (sv *supervisor) launchArgs(ctx context.Context, w store.World, jar string, report fetch.Progress) ([]string, error) {
	args := []string{
		fmt.Sprintf("-Xmx%dM", w.MemoryMB),
		"-Dfile.encoding=UTF-8", "-Dstdin.encoding=UTF-8", "-Dstdout.encoding=UTF-8", "-Dstderr.encoding=UTF-8",
		"-DbundlerRepoDir=" + sv.store.VersionDir(w.Version), // share unpacked libraries between worlds
	}
	if w.Fabric == "" {
		return append(args, "-jar", jar, "nogui"), nil
	}
	fabric, err := fetch.EnsureFabric(ctx, sv.store, w.Version, w.Fabric, report)
	if err != nil {
		return nil, err
	}
	mods, err := sv.store.Mods(w.Name)
	if err != nil {
		return nil, err
	}
	mods = slices.DeleteFunc(mods, func(m store.Mod) bool { return m.Off })
	if err := fetch.EnsureMods(ctx, sv.store, mods, report); err != nil {
		return nil, err
	}
	list, err := sv.store.WriteModList(w.Name, mods)
	if err != nil {
		return nil, err
	}
	args = append(args,
		"-XX:+IgnoreUnrecognizedVMOptions", // Fabric's own options are for newer Java
		"-Djava.awt.headless=true")         // a mod that opens a window would wait forever for a click
	args = append(args, fabric.Args...)
	return append(args, "-Dfabric.gameJarPath="+jar, "-Dfabric.addMods=@"+list,
		"-cp", strings.Join(fabric.Libs, string(filepath.ListSeparator)), fabric.Main, "nogui"), nil
}

// modProblem finds Fabric's own explanation for why it didn't start.
func modProblem(lines []string) string {
	at := -1
	for i, l := range lines {
		if strings.Contains(l, "Some of your mods are incompatible with the game or each other") || strings.Contains(l, "Incompatible mods found!") {
			at = i
		}
	}
	if at < 0 {
		if slices.ContainsFunc(lines, func(l string) bool { return strings.Contains(l, "java.awt.HeadlessException") }) {
			return "one of the mods wants to show a message in a window, which a server can't do. Often it's that the modpack isn't complete until you download some mods yourself"
		}
		return ""
	}
	var fixes, details []string
	into := &fixes
	for _, l := range lines[at:] {
		l = strings.TrimSpace(l)
		if strings.HasPrefix(l, "More details") {
			into = &details
		}
		if rest, ok := strings.CutPrefix(l, "- "); ok && len(*into) < 3 {
			*into = append(*into, strings.TrimRight(rest, "!."))
		}
	}
	if len(details) > 0 {
		fixes = details
	}
	if len(fixes) == 0 {
		return "the mods don't work together; press c to see why"
	}
	return "the mods don't work together: " + strings.Join(fixes, "; ")
}
