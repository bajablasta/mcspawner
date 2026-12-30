// Package supervisor runs Minecraft servers in the background and lets the
// TUI and command line control it over a local named pipe.
package supervisor

import (
	"errors"
	"fmt"
	"strings"
	"time"

	"mcspawner/internal/store"
)

// errAlreadyServing means another supervisor looks after the same folder.
var errAlreadyServing = errors.New("a supervisor is already running")

// Protocol changes whenever clients and supervisors of different builds would
// misunderstand each other.
const Protocol = 18

// several is the first protocol where more than one world could run.
const several = 7

// compatible is the oldest supervisor this build can still control. It matters
// when the app is updated during a game: newer requests are refused by the old
// supervisor, but its one server can still be watched, stopped and restarted.
// greet makes its events look like today's.
const compatible = 3

type Phase string

const (
	Stopped   Phase = "stopped"
	Preparing Phase = "preparing" // downloading or checking files
	Starting  Phase = "starting"
	Running   Phase = "running"
	Stopping  Phase = "stopping"
)

// State is everything a client needs to draw one world's situation.
type State struct {
	Phase       Phase     `json:"phase"`
	World       string    `json:"world,omitempty"`
	Version     string    `json:"version,omitempty"`
	Port        int       `json:"port,omitempty"` // the one in use, whatever its settings say now
	Detail      string    `json:"detail,omitempty"`
	Error       string    `json:"error,omitempty"`
	Task        string    `json:"task,omitempty"` // backup, restore or import under way
	Players     []string  `json:"players,omitempty"`
	StartedAt   time.Time `json:"startedAt,omitzero"`
	StoppingAt  time.Time `json:"stoppingAt,omitzero"`
	MemoryBytes uint64    `json:"memoryBytes,omitempty"`
	PID         int       `json:"pid,omitempty"`
	// Reattached means the supervisor restarted while the server kept going:
	// it can be stopped safely, but its console is out of reach.
	Reattached   bool `json:"reattached,omitempty"`
	Restarting   bool `json:"restarting,omitempty"`   // it will start again once it has stopped
	NeedsRestart bool `json:"needsRestart,omitempty"` // settings changed since the start
	// NotSaving means the supervisor went away during a backup or export, so the
	// server still holds off saving. See SavingProblem.
	NotSaving bool `json:"notSaving,omitempty"`
}

// SavingProblem says what to do about a world that isn't saving, or nothing if
// all is well.
func (st State) SavingProblem() string {
	if !st.NotSaving {
		return ""
	}
	why := "This world isn't saving, because the app was closed partway through a backup or export. "
	if store.SavesOnStop(st.Version) {
		return why + "Restart it now to save everything."
	}
	return why + "Join it and type /save-on before you stop it, or everything since then is lost."
}

// Request is sent by clients, one JSON object per line.
type Request struct {
	ID int    `json:"id"`
	Op string `json:"op"` // start, stop, restart, kill, command, set, separate,
	// or a job: create, backup, restore, import, export, update, allow, disallow,
	// delete, undelete, create-fabric, create-pack, add-mod, add-pack, remove-mod
	// (which removes modpacks too), mod-on, mod-off, icon
	World   string `json:"world,omitempty"`
	File    string `json:"file,omitempty"`    // backup to restore
	Source  string `json:"source,omitempty"`  // folder to import
	Version string `json:"version,omitempty"` // Minecraft version for a new world, import or update, or a mod's or modpack's
	Target  string `json:"target,omitempty"`  // singleplayer name for an export
	Key     string `json:"key,omitempty"`     // of a setting, or which mob for an icon
	Value   string `json:"value,omitempty"`   // of a setting, or which player, mod, modpack or icon block
	Text    string `json:"text,omitempty"`
	// For a new world:
	MemoryMB int               `json:"memoryMB,omitempty"`
	Props    map[string]string `json:"props,omitempty"`
	Pack     string            `json:"pack,omitempty"` // modpack to make it from; Value is which version of it
	// For add-pack, when a world's settings clash with the modpack's: Keep or
	// Replace them. With neither, a clash is an error that lists them.
	Settings string `json:"settings,omitempty"`
}

const (
	Keep    = "keep"
	Replace = "replace"
)

// clashError means that somebody has to choose, see Request.Settings.
type clashError struct{ files []string }

func (e clashError) Error() string {
	return fmt.Sprintf("%s changed both in this world and in the modpack: %s", plural(len(e.files), "settings file"), strings.Join(e.files, ", "))
}

func plural(n int, what string) string {
	if n != 1 {
		what += "s"
	}
	return fmt.Sprintf("%d %s", n, what)
}

// Event is sent by the supervisor. Exactly one group of fields is set. A new
// client first gets the protocol, then each world's state and log, then Ready.
type Event struct {
	Protocol int      `json:"protocol,omitempty"` // first event only
	Ready    bool     `json:"ready,omitempty"`
	Reload   bool     `json:"reload,omitempty"` // a world's settings have changed on disk
	State    *State   `json:"state,omitempty"`
	World    string   `json:"world,omitempty"` // whose Log this is
	Log      []string `json:"log,omitempty"`
	Reset    bool     `json:"reset,omitempty"` // Log replaces earlier lines
	Reply    int      `json:"reply,omitempty"` // answers Request.ID
	Error    string   `json:"error,omitempty"`
	Message  string   `json:"message,omitempty"`
	Clash    []string `json:"clash,omitempty"` // with Error, the files to choose about
}
