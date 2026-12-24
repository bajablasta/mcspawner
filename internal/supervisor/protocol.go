// Package supervisor runs the Minecraft server in the background and lets the
// TUI and command line control it over a local named pipe.
package supervisor

import (
	"crypto/sha256"
	"encoding/hex"
	"strings"
	"time"

	"mcspawner/internal/store"
)

// protocol changes whenever clients and supervisors of different builds would
// misunderstand each other.
const protocol = 4

// compatible is the oldest supervisor this build can still control. It matters
// when the app is updated during a game: newer requests are refused by the old
// supervisor, but the server can still be watched, stopped and restarted.
const compatible = 3

type Phase string

const (
	Stopped   Phase = "stopped"
	Preparing Phase = "preparing" // downloading or checking files
	Starting  Phase = "starting"
	Running   Phase = "running"
	Stopping  Phase = "stopping"
)

// State is everything a client needs to draw the current situation.
type State struct {
	Phase       Phase     `json:"phase"`
	World       string    `json:"world,omitempty"`
	Version     string    `json:"version,omitempty"`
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
	NeedsRestart bool `json:"needsRestart,omitempty"` // settings changed since the start
}

// Request is sent by clients, one JSON object per line.
type Request struct {
	ID int    `json:"id"`
	Op string `json:"op"` // start, stop, restart, switch, kill, command, set,
	// or a job: backup, restore, import, export, update, allow, disallow
	World   string `json:"world,omitempty"`
	File    string `json:"file,omitempty"`    // backup to restore
	Source  string `json:"source,omitempty"`  // folder to import
	Version string `json:"version,omitempty"` // Minecraft version for an import or update
	Target  string `json:"target,omitempty"`  // singleplayer name for an export
	Key     string `json:"key,omitempty"`
	Value   string `json:"value,omitempty"`
	Text    string `json:"text,omitempty"`
}

// Event is sent by the supervisor. Exactly one group of fields is set.
type Event struct {
	Protocol int      `json:"protocol,omitempty"` // first event only
	State    *State   `json:"state,omitempty"`
	Log      []string `json:"log,omitempty"`
	Reset    bool     `json:"reset,omitempty"` // Log replaces earlier lines
	Reply    int      `json:"reply,omitempty"` // answers Request.ID
	Error    string   `json:"error,omitempty"`
	Message  string   `json:"message,omitempty"`
}

// pipeName differs per data folder, so a trial setup never meets the real one.
func pipeName(s store.Store) string {
	sum := sha256.Sum256([]byte(strings.ToLower(s.Root)))
	// This prefix never changes, so that two builds with different names still
	// find each other instead of both managing the same worlds.
	return `\\.\pipe\mc-server-manager-` + hex.EncodeToString(sum[:6])
}
