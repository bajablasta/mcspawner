// mcspawner manages a Minecraft server on this computer.
package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"strconv"
	"strings"

	"mcspawner/internal/fetch"
	"mcspawner/internal/store"
	"mcspawner/internal/supervisor"
	"mcspawner/internal/tui"
)

const usage = `Usage: ` + store.App + ` [command]

With no command, opens the interface.

  status                   show what's running
  start <world>            start a world and wait until it's ready
  stop                     save and stop the server
  restart                  save, stop and start again
  switch <world>           stop and back up the current world, then start another
  say <command>            send a console command
  create <name> [version]  add a new world (latest release by default)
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
	case "create":
		if len(args) < 2 || len(args) > 3 {
			return errors.New(`usage: ` + store.App + ` create "<name>" [version]`)
		}
		ctx := context.Background()
		if len(args) == 3 {
			if err := fetch.CheckVersion(ctx, args[2]); err != nil {
				return err
			}
			return s.CreateWorld(args[1], args[2])
		}
		v, err := fetch.LatestRelease(ctx)
		if err != nil {
			return err
		}
		return s.CreateWorld(args[1], v)
	case "saves":
		for _, v := range store.Saves() {
			fmt.Printf("%s  (%s, %s)\n", v.Name, v.Info.Version, v.Info.GameMode)
		}
		return nil
	case "import":
		return importSave(s, args[1:])
	case "switch":
		return control(s, supervisor.Request{Op: "switch", World: rest}, supervisor.Running)
	case "backup":
		return control(s, supervisor.Request{Op: "backup", World: rest}, "")
	case "backups":
		if _, err := s.World(rest); err != nil {
			return err
		}
		list, err := s.Backups(rest)
		for _, b := range list {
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
		return control(s, supervisor.Request{Op: "undelete", File: args[1], World: args[len(args)-1]}, "")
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
		r := supervisor.Request{Op: "update", World: args[1]}
		if len(args) == 3 {
			r.Version = args[2]
		} else {
			v, err := fetch.LatestRelease(context.Background())
			if err != nil {
				return err
			}
			r.Version = v
		}
		return control(s, r, "")
	case "settings":
		w, err := s.World(rest)
		if err != nil {
			return err
		}
		list, err := s.Settings(rest)
		fmt.Printf("%s=%d\n", store.Memory, w.MemoryMB)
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
	case "status":
		return control(s, supervisor.Request{}, "")
	case "start":
		if rest == "" {
			return errors.New("usage: " + store.App + " start <world>")
		}
		return control(s, supervisor.Request{Op: "start", World: rest}, supervisor.Running)
	case "stop":
		return control(s, supervisor.Request{Op: "stop"}, supervisor.Stopped)
	case "restart":
		return control(s, supervisor.Request{Op: "restart"}, supervisor.Running)
	case "say":
		return control(s, supervisor.Request{Op: "command", Text: rest}, "")
	case "help", "-h", "--help":
		fmt.Print(usage)
		return nil
	}
	fmt.Fprint(os.Stderr, usage)
	return fmt.Errorf("unknown command %q", args[0])
}

// control sends one request, then follows along until the server reaches the
// wanted phase. With no phase it returns after the reply.
func control(s store.Store, r supervisor.Request, want supervisor.Phase) error {
	c, err := supervisor.Connect(s)
	if err != nil {
		return err
	}
	defer c.Close()
	accepted, last := false, ""
	moved := r.Op != "restart" && r.Op != "switch" // these must leave Running before reaching it again
	for ev := range c.Events {
		switch {
		case ev.State != nil && !accepted && r.Op == "":
			printState(*ev.State)
			return nil
		case ev.State != nil && !accepted && last == "":
			last = "-"
			if _, err := c.Send(r); err != nil {
				return err
			}
			// Everything after this point is caused by the request or newer.
			accepted = true
		case ev.Reply != 0:
			if ev.Error != "" {
				return errors.New(ev.Error)
			}
			if want == "" {
				if ev.Message != "" {
					fmt.Println(ev.Message)
				}
				return nil
			}
		case ev.State != nil:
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
			if line := string(st.Phase) + ": " + st.Detail; st.Detail != "" && line != last {
				last = line
				fmt.Println(line)
			}
		}
	}
	return errors.New("lost the connection to the supervisor")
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
	var version string
	if len(args) > 1 {
		version = args[1]
	} else {
		v, err := fetch.LatestRelease(context.Background())
		if err != nil {
			return err
		}
		version = v
	}
	return control(s, supervisor.Request{Op: "import", World: name, Source: src, Version: version}, "")
}

func printState(st supervisor.State) {
	if st.Phase == supervisor.Stopped {
		fmt.Println("stopped")
		if st.Error != "" {
			fmt.Println(st.Error)
		}
		return
	}
	fmt.Printf("%s: %s (%s), pid %d, %d players, %d MB\n", st.Phase, st.World, st.Version, st.PID, len(st.Players), st.MemoryBytes>>20)
}
