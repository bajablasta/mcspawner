// mcspawner manages Minecraft servers on this computer.
package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"slices"
	"strconv"
	"strings"

	"mcspawner/internal/autostart"
	"mcspawner/internal/fetch"
	"mcspawner/internal/store"
	"mcspawner/internal/supervisor"
	"mcspawner/internal/tui"
)

const usage = `Usage: ` + store.App + ` [command]

With no command, opens the interface.

  status                   show what's running
  start <world>            start a world and wait until it's ready
  stop [world]             save and stop; the name is only needed if several run
  stop --all               stop every world
  autostart [on|off]       start the worlds that were running again after the
                           computer restarts
  restart [world]          save, stop and start again
  say [--to <world>] <command>
                           send a console command
  create [--fabric] <name> [version]
                           add a new world (latest release by default);
                           --fabric makes one that can have mods
  invite <world>           print a message for friends: what to install and how
                           to join
  mods <world>             list a Fabric world's mods
  find-mod <world> <text>  search Modrinth for mods that fit a world
  add-mod <world> <mod> [version]
                           add a mod by its Modrinth name, or change its version
  find-pack <world> <text> search Modrinth for modpacks that fit a world
  add-pack [--keep|--replace] <world> <modpack> [version]
                           add the mods and settings a server needs from it;
                           the options say what to do with settings that were
                           changed here and in the modpack
  create --pack <modpack> <name> [modpack version]
                           add a new world with a modpack in it
  remove-mod <world> <mod> remove a mod or modpack
  icon <world>             give a world another random block and mob face as its
                           picture in the multiplayer menu
  egg                      draw an egg in random colours here
  saves                    list singleplayer worlds
  import <save> [version] [name]
                           copy a singleplayer world
  backup <world>           back up now, even while it's running
  backups <world>          list backups
  restore <world> <file>   go back to a backup
  delete <world> --yes     back up a world one last time, then delete it
  deleted                  list deleted worlds
  undelete <world> [name]  bring one back
  export <world> [name]    copy a world to Singleplayer
  update <world> [version] move to a newer Minecraft version
  allow <world> <player>   add someone to the whitelist
  disallow <world> <player>
  settings <world>         list settings
  set <world> <key> <value>
                           for automatic backups, set backup-folder to a folder
                           (or "" for none), backup-hours to how often, and
                           backup-keep to how many to keep
`

func main() {
	if err := run(os.Args[1:]); err != nil {
		fmt.Fprintln(os.Stderr, store.App+":", err)
		os.Exit(1)
	}
}

func run(args []string) error {
	s := store.Open()
	if len(args) == 0 {
		return tui.Run(s)
	}
	rest := strings.Join(args[1:], " ")
	switch args[0] {
	case "supervisor": // internal: the background half
		return supervisor.Serve(s)
	case "interrupt": // internal: see supervisor.Interrupt
		pid, err := strconv.Atoi(rest)
		if err != nil {
			return err
		}
		return supervisor.Interrupt(pid)
	case "autostart":
		return setAutostart(s, rest)
	case "resume": // internal: run at sign-in, see package autostart
		if rest != "" {
			os.Setenv(strings.ToUpper(store.App)+"_ROOT", rest)
			s = store.Open()
		}
		// The supervisor starts the worlds itself as it comes up.
		c, _, err := connect(s)
		if err != nil {
			return err
		}
		c.Close()
		return nil
	case "create":
		if len(args) > 1 && args[1] == "--pack" {
			if len(args) < 4 || len(args) > 5 {
				return errors.New(`usage: ` + store.App + ` create --pack <modpack> "<name>" [modpack version]`)
			}
			r := supervisor.Request{Op: "create-pack", World: args[3], Pack: args[2], MemoryMB: store.PackMemoryMB}
			if len(args) == 5 {
				r.Value = args[4]
			}
			return control(s, r, "")
		}
		op := "create"
		if len(args) > 1 && args[1] == "--fabric" {
			op, args = "create-fabric", args[1:]
		}
		if len(args) < 2 || len(args) > 3 {
			return errors.New(`usage: ` + store.App + ` create [--fabric] "<name>" [version]`)
		}
		v, err := versionArg(args, 2)
		if err != nil {
			return err
		}
		return control(s, supervisor.Request{Op: op, World: args[1], Version: v}, "")
	case "saves":
		for _, v := range store.Saves() {
			fmt.Printf("%s  (%s, %s)\n", v.Name, v.Info.Version, v.Info.GameMode)
		}
		return nil
	case "import":
		return importSave(s, args[1:])
	case "switch":
		return errors.New("several worlds can run at once now, so just start the other one, and stop this one if you're done with it")
	case "icon":
		if rest == "" {
			return errors.New("usage: " + store.App + " icon <world>")
		}
		return control(s, supervisor.Request{Op: "icon", World: rest}, "")
	case "egg":
		return tui.PrintArt(store.Egg())
	case "backup":
		return control(s, supervisor.Request{Op: "backup", World: rest}, "")
	case "backups":
		w, err := s.Find(rest)
		if err != nil {
			return err
		}
		list, err := s.Backups(w.Name)
		autos, autoErr := s.AutoBackups(w.Name)
		if autoErr != nil {
			fmt.Fprintln(os.Stderr, "Some automatic backups may be missing here:", autoErr)
		}
		for _, b := range store.MergeBackups(list, autos) {
			fmt.Printf("%s  %s\n", b.File, supervisor.Size(b.Size))
		}
		return err
	case "restore":
		if len(args) != 3 {
			return errors.New(`usage: ` + store.App + ` restore "<world>" <file>`)
		}
		return control(s, supervisor.Request{Op: "restore", World: args[1], File: args[2]}, "")
	case "delete":
		if len(args) != 3 || args[2] != "--yes" {
			return errors.New(`usage: ` + store.App + ` delete "<world>" --yes`)
		}
		return control(s, supervisor.Request{Op: "delete", World: args[1]}, "")
	case "deleted":
		for _, d := range s.DeletedWorlds() {
			fmt.Printf("%s  (%s)\n", d.Dir, d.Last.Time.Format("2006-01-02 15:04"))
		}
		return nil
	case "undelete":
		if len(args) < 2 || len(args) > 3 {
			return errors.New(`usage: ` + store.App + ` undelete "<world>" ["<name>"]`)
		}
		name, _, _ := strings.Cut(args[len(args)-1], "~") // see "deleted": an older world of the same name
		if _, err := s.World(name); err == nil && len(args) == 2 {
			return fmt.Errorf(`you already have a world called %s, so give this one a new name: `+store.App+` undelete "%s" "<name>"`, name, args[1])
		}
		return control(s, supervisor.Request{Op: "undelete", File: args[1], World: name}, "")
	case "export":
		if len(args) < 2 || len(args) > 3 {
			return errors.New(`usage: ` + store.App + ` export "<world>" ["<name>"]`)
		}
		r := supervisor.Request{Op: "export", World: args[1]}
		if len(args) == 3 {
			r.Target = args[2]
		}
		return control(s, r, "")
	case "update":
		if len(args) < 2 || len(args) > 3 {
			return errors.New(`usage: ` + store.App + ` update "<world>" [version]`)
		}
		v, err := versionArg(args, 2)
		if err != nil {
			return err
		}
		return control(s, supervisor.Request{Op: "update", World: args[1], Version: v}, "")
	case "settings":
		w, err := s.World(rest)
		if err != nil {
			return err
		}
		list, err := s.Settings(w.Name)
		fmt.Printf("%s=%d\n", store.Memory, w.MemoryMB)
		fmt.Printf("%s=%s\n", store.BackupFolder, w.BackupFolder)
		fmt.Printf("%s=%d\n%s=%d\n", store.BackupHours, w.BackupHours, store.BackupKeep, w.BackupKeep)
		for _, p := range list {
			if store.Secret(p.Key) && p.Value != "" {
				p.Value = "(hidden)"
			}
			fmt.Printf("%s=%s\n", p.Key, p.Value)
		}
		return err
	case "set":
		if len(args) != 4 {
			return errors.New(`usage: ` + store.App + ` set "<world>" <key> <value>`)
		}
		return control(s, supervisor.Request{Op: "set", World: args[1], Key: args[2], Value: args[3]}, "")
	case "allow", "disallow":
		if len(args) != 3 {
			return fmt.Errorf(`usage: `+store.App+` %s "<world>" <player>`, args[0])
		}
		return control(s, supervisor.Request{Op: args[0], World: args[1], Value: args[2]}, "")
	case "invite":
		text, err := tui.Invite(s, rest)
		fmt.Print(text)
		return err
	case "mods":
		return listMods(s, rest)
	case "find-mod", "find-pack":
		if len(args) < 2 {
			return fmt.Errorf(`usage: `+store.App+` %s "<world>" <text>`, args[0])
		}
		search := fetch.SearchMods
		if args[0] == "find-pack" {
			search = fetch.SearchPacks
		}
		return findMod(s, args[1], strings.Join(args[2:], " "), search)
	case "add-mod", "add-pack":
		settings := ""
		if len(args) > 1 && args[0] == "add-pack" && (args[1] == "--keep" || args[1] == "--replace") {
			settings = args[1][2:]
			args = append([]string{args[0]}, args[2:]...)
		}
		if len(args) < 3 || len(args) > 4 {
			return fmt.Errorf(`usage: `+store.App+` %s "<world>" <name on Modrinth> [version]`, args[0])
		}
		r := supervisor.Request{Op: args[0], World: args[1], Value: args[2], Settings: settings}
		if len(args) == 4 {
			r.Version = args[3]
		}
		return control(s, r, "")
	case "remove-mod":
		if len(args) != 3 {
			return errors.New(`usage: ` + store.App + ` remove-mod "<world>" <mod>`)
		}
		id, err := installedMod(s, args[1], args[2])
		if err != nil {
			return err
		}
		return control(s, supervisor.Request{Op: "remove-mod", World: args[1], Value: id}, "")
	case "status":
		return status(s)
	case "start":
		if rest == "" {
			return errors.New("usage: " + store.App + " start <world>")
		}
		return control(s, supervisor.Request{Op: "start", World: rest}, supervisor.Running)
	case "stop":
		if rest == "--all" {
			return stopAll(s)
		}
		return control(s, supervisor.Request{Op: "stop", World: rest}, supervisor.Stopped)
	case "restart":
		return control(s, supervisor.Request{Op: "restart", World: rest}, supervisor.Running)
	case "say":
		r := supervisor.Request{Op: "command", Text: rest}
		if len(args) > 1 && args[1] == "--to" {
			if len(args) < 4 {
				return errors.New(`usage: ` + store.App + ` say --to "<world>" <command>`)
			}
			r.World, r.Text = args[2], strings.Join(args[3:], " ")
		}
		return control(s, r, "")
	case "help", "-h", "--help":
		fmt.Print(usage)
		return nil
	}
	fmt.Fprint(os.Stderr, usage)
	return fmt.Errorf("unknown command %q", args[0])
}

func setAutostart(s store.Store, value string) error {
	cfg, err := s.LoadConfig()
	if err != nil {
		return err
	}
	switch value {
	case "":
		if cfg.Resume {
			fmt.Println("on")
		} else {
			fmt.Println("off")
		}
		return nil
	case "on":
		// An older supervisor that's still busy would neither remember which
		// worlds are up nor keep this setting.
		c, states, err := connect(s)
		if err != nil {
			return err
		}
		c.Close()
		if c.Protocol < supervisor.Protocol {
			return errors.New("an older version is still working in the background; run " + store.App + " stop --all, close every " + store.App + " window, wait 10 seconds and try again")
		}
		if !cfg.Resume {
			// Forget what was left over from while this was off.
			up := running(states)
			for _, name := range s.Up() {
				if !slices.ContainsFunc(up, func(n string) bool { return strings.EqualFold(n, name) }) {
					if err := s.SetUp(name, false); err != nil {
						return err
					}
				}
			}
		}
		note, err := autostart.Enable(s.Root)
		if err != nil {
			return err
		}
		cfg.Resume = true
		if err := s.SaveConfig(cfg); err != nil {
			return err
		}
		fmt.Println("Worlds that are running when the computer shuts down will start again.")
		fmt.Println(note)
		return nil
	case "off":
		if err := autostart.Disable(s.Root); err != nil {
			return err
		}
		cfg.Resume = false
		if err := s.SaveConfig(cfg); err != nil {
			return err
		}
		fmt.Println("Worlds will stay stopped after the computer restarts.")
		return nil
	}
	return errors.New("usage: " + store.App + " autostart [on|off]")
}

// control sends one request, then follows along until its world reaches the
// wanted phase. With no phase it returns after the reply.
func control(s store.Store, r supervisor.Request, want supervisor.Phase) error {
	c, states, err := connect(s)
	if err != nil {
		return err
	}
	defer c.Close()
	switch r.Op {
	case "stop", "restart", "command":
		if r.World, err = runningWorld(states, r.World); err != nil {
			return err
		}
	case "start":
		if warning := supervisor.MemoryWarning(s, states, r.World); warning != "" {
			fmt.Fprintln(os.Stderr, "Careful: "+warning)
		}
	}
	id, err := c.Send(r)
	if err != nil {
		return err
	}
	last := ""
	moved := r.Op != "restart" // it must leave Running before reaching it again
	for ev := range c.Events {
		switch {
		case ev.Reply == id:
			if len(ev.Clash) > 0 {
				return errors.New(ev.Error + "\nNothing was changed. Repeat it with --keep to keep yours, or --replace to use the modpack's")
			}
			if ev.Error != "" {
				return errors.New(ev.Error)
			}
			if want == "" {
				if ev.Message != "" {
					fmt.Println(ev.Message)
				}
				return nil
			}
		case ev.State != nil && (c.Old() || strings.EqualFold(ev.State.World, r.World)):
			st := *ev.State
			if st.Task != "" && st.Task != last {
				last = st.Task
				fmt.Println(st.Task)
			}
			if want == "" {
				continue
			}
			if st.Error != "" {
				return errors.New(st.Error)
			}
			moved = moved || st.Phase != want
			if moved && st.Phase == want {
				printState(st)
				return nil
			}
			if st.Phase == supervisor.Stopped && r.Op == "start" {
				return errors.New("start was cancelled")
			}
			if st.Phase == supervisor.Stopped && r.Op == "restart" && c.Protocol == supervisor.Protocol && !st.Restarting {
				return errors.New("the restart was cancelled")
			}
			if line := string(st.Phase) + ": " + st.Detail; st.Detail != "" && line != last {
				last = line
				fmt.Println(line)
			}
		}
	}
	return errors.New("lost the connection to the supervisor")
}

// connect also returns the state of every world the supervisor knows about.
func connect(s store.Store) (*supervisor.Client, []supervisor.State, error) {
	c, err := supervisor.Connect(s)
	if err != nil {
		return nil, nil, err
	}
	var states []supervisor.State
	for ev := range c.Events {
		if ev.State != nil {
			states = append(states, *ev.State)
		}
		if ev.Ready {
			return c, states, nil
		}
	}
	return nil, nil, errors.New("lost the connection to the supervisor")
}

func running(states []supervisor.State) (names []string) {
	for _, st := range states {
		if st.Phase != supervisor.Stopped {
			names = append(names, st.World)
		}
	}
	return names
}

// runningWorld checks a name, or finds the one that's meant if none is given.
func runningWorld(states []supervisor.State, name string) (string, error) {
	names := running(states)
	for _, n := range names {
		if strings.EqualFold(n, name) {
			return n, nil
		}
	}
	switch {
	case name != "":
		return "", fmt.Errorf("%s isn't running", name)
	case len(names) == 0:
		return "", errors.New("nothing is running")
	case len(names) > 1:
		return "", errors.New("several worlds are running, so say which: " + strings.Join(names, ", "))
	}
	return names[0], nil
}

func status(s store.Store) error {
	c, states, err := connect(s)
	if err != nil {
		return err
	}
	defer c.Close()
	any := false
	for _, st := range states {
		if st.Phase != supervisor.Stopped || st.Error != "" {
			printState(st)
			any = true
		}
	}
	if !any {
		fmt.Println("stopped")
	}
	return nil
}

func stopAll(s store.Store) error {
	c, states, err := connect(s)
	if err != nil {
		return err
	}
	defer c.Close()
	waiting, asked := map[string]bool{}, map[int]string{}
	for _, name := range running(states) {
		id, err := c.Send(supervisor.Request{Op: "stop", World: name})
		if err != nil {
			return err
		}
		waiting[name], asked[id] = true, name
	}
	var errs error
	for len(waiting) > 0 {
		ev, ok := <-c.Events
		if !ok {
			return errors.New("lost the connection to the supervisor")
		}
		if st := ev.State; st != nil && st.Phase == supervisor.Stopped && !st.Restarting && waiting[st.World] {
			delete(waiting, st.World)
			printState(*st)
		}
		// One that had already stopped by itself isn't a problem.
		if name := asked[ev.Reply]; ev.Error != "" && waiting[name] {
			delete(waiting, name)
			errs = errors.Join(errs, fmt.Errorf("%s: %s", name, ev.Error))
		}
	}
	return errs
}

// versionArg is the version given at that place, or else the latest release.
func versionArg(args []string, i int) (string, error) {
	if len(args) > i {
		return args[i], nil
	}
	return fetch.LatestRelease(context.Background())
}

func importSave(s store.Store, args []string) error {
	if len(args) < 1 || len(args) > 3 {
		return errors.New(`usage: ` + store.App + ` import "<save>" [version] [name]`)
	}
	var src string
	for _, v := range store.Saves() {
		if strings.EqualFold(v.Name, args[0]) {
			src = v.Path
		}
	}
	if src == "" {
		return fmt.Errorf("no singleplayer world called %q", args[0])
	}
	name := store.CleanName(args[0])
	if len(args) == 3 {
		name = args[2]
	}
	if err := store.ValidName(name); err != nil {
		return fmt.Errorf("world name: %w", err)
	}
	version, err := versionArg(args, 1)
	if err != nil {
		return err
	}
	return control(s, supervisor.Request{Op: "import", World: name, Source: src, Version: version}, "")
}

func printState(st supervisor.State) {
	if st.Phase == supervisor.Stopped {
		fmt.Println("stopped: " + st.World)
		if st.Error != "" {
			fmt.Println(st.Error)
		}
		return
	}
	port := ""
	if st.Port != 0 { // older builds don't say
		port = fmt.Sprintf("port %d, ", st.Port)
	}
	fmt.Printf("%s: %s (%s), %spid %d, %d players, %d MB\n", st.Phase, st.World, st.Version, port, st.PID, len(st.Players), st.MemoryBytes>>20)
	if p := st.SavingProblem(); p != "" {
		fmt.Println(p)
	}
}
