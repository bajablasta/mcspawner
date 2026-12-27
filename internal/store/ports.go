package store

import (
	"archive/zip"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
)

// Every world has a port of its own for good, so that the address players have
// saved keeps working. It lives in the world's server.properties.
const (
	FirstPort  = 25565 // what Minecraft uses when an address has no port
	rconPort   = 25575 // Minecraft's default for remote control, so left alone
	serverPort = "server-port"
)

// placing is held while a port is chosen and the world that gets it is put in
// place, so that no two get the same one. Only the supervisor does that.
var placing sync.Mutex

// Running is a server that's running, with the ports it really uses. Its
// settings may say something else until it restarts.
type Running struct {
	PID       int            `json:"pid"`
	Created   int64          `json:"created"`
	World     string         `json:"world"`
	Version   string         `json:"version"`
	Port      int            `json:"port"`
	Extra     map[string]int `json:"extraPorts"` // see ExtraPorts
	StartedAt time.Time      `json:"startedAt"`
	NotSaving bool           `json:"notSaving,omitempty"` // it was told to hold off saving
}

func (s Store) runFile() string { return filepath.Join(s.Root, "running.json") }

// Running is what the supervisor last saved, in case it had to be replaced.
func (s Store) Running() []Running {
	var list []Running
	if ReadJSON(s.runFile(), &list) == nil {
		return list
	}
	var one Running // older builds could only run one
	if ReadJSON(s.runFile(), &one) == nil {
		return []Running{one}
	}
	return nil
}

func (s Store) SaveRunning(list []Running) error {
	return WriteJSON(s.runFile(), append([]Running{}, list...))
}

func (s Store) upFile() string { return filepath.Join(s.Root, "up.json") }

// Up lists the worlds that were started and haven't been stopped since. It
// outlasts the computer shutting down, unlike the servers in Running.
func (s Store) Up() []string {
	var names []string
	if ReadJSON(s.upFile(), &names) != nil {
		return nil
	}
	return names
}

// SetUp adds a world to Up or takes it off.
func (s Store) SetUp(name string, up bool) error {
	names := s.Up()
	i := slices.IndexFunc(names, func(n string) bool { return strings.EqualFold(n, name) })
	switch {
	case up && i < 0:
		names = append(names, name)
	case !up && i >= 0:
		names = slices.Delete(names, i, i+1)
	default:
		return nil
	}
	return WriteJSON(s.upFile(), append([]string{}, names...))
}

// Port is where players join a world.
func (s Store) Port(name string) int {
	return portIn(s.readProps(name))
}

func portIn(props map[string]string) int {
	if n, err := strconv.Atoi(props[serverPort]); err == nil && n > 0 {
		return n
	}
	return FirstPort
}

// IsPort reports whether a setting decides which ports a world listens on.
func IsPort(key string) bool {
	return slices.Contains([]string{serverPort, "rcon.port", "query.port", "enable-rcon", "enable-query"}, key)
}

// ExtraPorts are the other ports a world listens on, by the setting that turns
// on each one. They're off unless someone has changed that.
func (s Store) ExtraPorts(name string) map[string]int { return extraPorts(s.readProps(name)) }

func extraPorts(props map[string]string) map[string]int {
	out := map[string]int{}
	add := func(enable, key string, fallback int) {
		if props[enable] != "true" {
			return
		}
		out[key] = fallback
		if n, err := strconv.Atoi(props[key]); err == nil {
			out[key] = n
		}
	}
	add("enable-rcon", "rcon.port", rconPort)
	add("enable-query", "query.port", FirstPort)
	return out
}

func (s Store) worldNames() []string {
	entries, _ := os.ReadDir(s.WorldsDir())
	var out []string
	for _, e := range entries {
		if _, err := s.Find(e.Name()); err == nil { // a damaged one still has its port
			out = append(out, e.Name())
		}
	}
	return out
}

// freePort is the first one that no world has. Deleted worlds keep theirs, so
// they come back at the same address.
func (s Store) freePort() int {
	taken := map[int]bool{rconPort: true}
	for _, name := range s.worldNames() {
		taken[s.Port(name)] = true
		taken[s.ExtraPorts(name)["rcon.port"]] = true
	}
	for _, d := range s.DeletedWorlds() {
		taken[s.backupPort(d)] = true
	}
	for _, r := range s.Running() {
		taken[r.Port], taken[r.Extra["rcon.port"]] = true, true
	}
	port := FirstPort
	for taken[port] {
		port++
	}
	return port
}

func (s Store) backupPort(d DeletedWorld) int {
	r, err := zip.OpenReader(filepath.Join(s.BackupDir(d.Dir), d.Last.File))
	if err != nil {
		return 0
	}
	defer r.Close()
	f, err := r.Open("server.properties")
	if err != nil {
		return FirstPort
	}
	defer f.Close()
	b, _ := io.ReadAll(f)
	return portIn(parseProps(string(b)))
}

// checkPort refuses a port that belongs to another world.
func (s Store) checkPort(name string, port int) error {
	for _, other := range s.worldNames() {
		if !strings.EqualFold(other, name) && (s.Port(other) == port || s.ExtraPorts(other)["rcon.port"] == port) {
			return fmt.Errorf("port %d belongs to %s", port, other)
		}
	}
	return nil
}

// checkPorts refuses changed settings that would put a world in the way of
// another one, or of itself.
func (s Store) checkPorts(name string, old, props map[string]string) error {
	port, was := portIn(props), portIn(old)
	rcon := extraPorts(props)["rcon.port"] // 0 when it's off
	if port == rcon {
		return fmt.Errorf("port %d can't be used both for joining and for rcon", port)
	}
	if rcon != 0 && rcon != extraPorts(old)["rcon.port"] {
		if err := s.checkPort(name, rcon); err != nil {
			return err
		}
	}
	if port == was {
		return nil
	}
	if err := s.checkPort(name, port); err != nil {
		return err
	}
	for _, r := range s.Running() {
		if r.World != name && (r.Port == port || r.Extra["rcon.port"] == port) {
			return fmt.Errorf("%s is still using port %d until it restarts", r.World, port)
		}
	}
	return s.checkReserved(port)
}

// checkReserved refuses a port that a deleted world would come back to.
func (s Store) checkReserved(port int) error {
	for _, d := range s.DeletedWorlds() {
		if s.backupPort(d) == port {
			return fmt.Errorf("port %d is kept for %s, a deleted world, in case you restore it", port, d.Name)
		}
	}
	return nil
}

// SharedPort lists worlds that have the same port, which was normal before
// several could run at once. It's empty once every world has its own.
func (s Store) SharedPort() []string {
	byPort := map[int][]string{}
	for _, name := range s.worldNames() {
		p := s.Port(name)
		byPort[p] = append(byPort[p], name)
	}
	first := 0
	for p, names := range byPort {
		if len(names) > 1 && (first == 0 || p < first) {
			first = p
		}
	}
	return byPort[first]
}

// SeparatePorts lets one world keep a shared port and gives the rest new ones.
func (s Store) SeparatePorts(keep string) error {
	placing.Lock()
	defer placing.Unlock()
	shared := s.SharedPort()
	if !slices.Contains(shared, keep) {
		return errors.New(keep + " already has a port of its own")
	}
	for _, name := range shared {
		if name == keep {
			continue
		}
		if err := setPort(s.WorldDir(name), s.freePort()); err != nil {
			return err
		}
	}
	return nil
}

// keepPort leaves the port of a world that's about to be put in place alone,
// unless another world has it.
func (s Store) keepPort(name, dir string) error {
	b, _ := os.ReadFile(filepath.Join(dir, "server.properties"))
	if s.checkPort(name, portIn(parseProps(string(b)))) == nil {
		return nil
	}
	return setPort(dir, s.freePort())
}

// setPort changes the port in a world's folder, wherever that is.
func setPort(dir string, port int) error {
	path := filepath.Join(dir, "server.properties")
	b, err := os.ReadFile(path)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	return writeFile(path, putProperty(string(b), serverPort, strconv.Itoa(port)))
}

// putProperty changes or adds one value, leaving every other line alone.
func putProperty(text, key, value string) string {
	lines := strings.Split(strings.TrimRight(strings.ReplaceAll(text, "\r\n", "\n"), "\n"), "\n")
	line, at := key+"="+escape(value), -1
	for i, l := range lines {
		if k, _, ok := splitProperty(l); ok && k == key {
			at = i // the last one counts
		}
	}
	if at < 0 {
		lines = append(lines, line)
	} else {
		lines[at] = line
	}
	return strings.TrimLeft(strings.Join(lines, "\n")+"\n", "\n")
}
