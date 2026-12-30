// Package tui is the terminal interface. It holds no server logic: closing it
// leaves the supervisor and the game running.
package tui

import (
	"context"
	"fmt"
	"maps"
	"net"
	"slices"
	"strings"
	"time"

	"charm.land/bubbles/v2/textinput"
	"charm.land/bubbles/v2/viewport"
	tea "charm.land/bubbletea/v2"

	"mcspawner/internal/fetch"
	"mcspawner/internal/store"
	sup "mcspawner/internal/supervisor"
)

type screen int

const (
	home screen = iota
	console
	more
	ask     // text question, see model.question
	confirm // y/n question, see model.question
	pick    // list, see model.list
)

// question is what ask and confirm show. Yes receives the typed text.
type question struct {
	title, hint string
	yes         func(m *model, text string) tea.Cmd
	no          func(m *model) tea.Cmd
	back        func(m *model) // list to return to on esc, or nil for home
}

type model struct {
	store  store.Store
	cfg    store.Config
	client *sup.Client

	screen                         screen
	question                       question
	list                           list
	settingsRow, allRow, playerRow int
	draft                          draft         // world being set up
	allVersions                    bool          // version lists show everything, not just the newest
	catalog                        fetch.Catalog // for the "newer version" note; empty while offline
	selectNext                     string        // world to select once it exists
	input                          textinput.Model
	view                           viewport.Model
	lines                          map[string][]string // console output, by lower-case world name
	watching                       string              // world whose console is open

	states   map[string]sup.State // by lower-case world name
	ready    bool                 // the states are complete
	askPorts bool                 // look for worlds that share a port once home is showing
	asked    bool                 // that has been done once
	creating int                  // the request to create a world, until it's answered
	separate int                  // and the one to give worlds their own ports
	packing  packing
	packs    map[string][]store.Pack // the modpacks of each world
	newer    newerMsg                // and newer versions of them
	worlds   []store.World
	selected int
	away     away
	lookup   int // changes with every list, see movedOn
	search   modSearch
	modRow   int
	findName tea.Cmd // fills in the rest of away
	notice   string  // short-lived problem or progress message
	bad      bool
	busy     bool
	width    int
	height   int
	art      map[string][]string // each world's picture, by name
}

type (
	connectedMsg struct{ client *sup.Client }
	eventMsg     struct {
		client *sup.Client
		event  sup.Event
	}
	lostMsg    struct{ client *sup.Client }
	retryMsg   struct{}
	offlineMsg struct{ err error }
	tickMsg    struct{}
	errMsg     struct{ err error }
	ownerMsg   struct{ player store.Player }
	catalogMsg struct{ catalog fetch.Catalog }
	recheckMsg struct{}
)

func Run(s store.Store) error {
	cfg, err := s.LoadConfig()
	if err != nil {
		return err
	}
	m := &model{store: s, cfg: cfg, newer: newerMsg{}, input: textinput.New(), view: viewport.New(), width: 60, height: 24}
	ips := tailscaleIPs()
	if len(ips) > 0 {
		m.away.ip = ips[0]
	}
	m.findName = findName(net.DefaultResolver, ips)
	m.view.SoftWrap = true
	m.input.Prompt = "› "
	m.loadWorlds(cfg.ActiveWorld)
	m.setup()
	final, err := tea.NewProgram(m).Run()
	if fm, ok := final.(*model); ok && fm.client != nil {
		fm.client.Close()
	}
	return err
}

func (m *model) Init() tea.Cmd {
	return tea.Batch(m.connect, loadCatalog, m.findName, tick(), recheckPacks(), m.input.Focus())
}

// loadCatalog fails quietly: the note is only a courtesy.
func loadCatalog() tea.Msg {
	c, _ := fetch.LoadCatalog(context.Background())
	return catalogMsg{c}
}

func tick() tea.Cmd { return tea.Tick(time.Second, func(time.Time) tea.Msg { return tickMsg{} }) }

func (m *model) connect() tea.Msg {
	c, err := sup.Connect(m.store)
	if err != nil {
		return offlineMsg{err}
	}
	return connectedMsg{c}
}

func listen(c *sup.Client) tea.Cmd {
	return func() tea.Msg {
		ev, ok := <-c.Events
		if !ok {
			return lostMsg{c}
		}
		return eventMsg{c, ev}
	}
}

// setup asks the first-run questions that are still unanswered.
func (m *model) setup() {
	if !m.cfg.EULAAccepted {
		m.confirm("Accept the Minecraft EULA?", "Needed to run a server: aka.ms/MinecraftEULA", func(m *model, _ string) tea.Cmd {
			m.cfg.EULAAccepted = true
			cmd := m.saveConfig()
			m.setup()
			return cmd
		}, func(*model) tea.Cmd { return tea.Quit })
		return
	}
	if m.cfg.Owner.UUID == "" {
		m.askOwner()
	}
}

func (m *model) askOwner() {
	m.ask("Your Minecraft username", "Only you can join until you allow others.", "", func(m *model, name string) tea.Cmd {
		m.say("Looking up "+name, false)
		m.busy = true
		return func() tea.Msg {
			p, err := fetch.LookupPlayer(context.Background(), name)
			if err != nil {
				return errMsg{err}
			}
			return ownerMsg{p}
		}
	})
}

// state is what a world is doing. Its phase is empty until that's known.
func (m *model) state(name string) sup.State {
	if st, ok := m.states[strings.ToLower(name)]; ok {
		return st
	}
	if !m.ready {
		return sup.State{World: name}
	}
	return sup.State{Phase: sup.Stopped, World: name}
}

func (m *model) stopped(name string) bool {
	p := m.state(name).Phase
	return p == sup.Stopped || p == ""
}

// current is the selected world's name, or "" when there are none.
func (m *model) current() string {
	if len(m.worlds) == 0 {
		return ""
	}
	return m.worlds[m.selected].Name
}

// saveConfig keeps what may have been written meanwhile: the active world by
// the supervisor, and autostart by the command line.
func (m *model) saveConfig() tea.Cmd {
	if disk, err := m.store.LoadConfig(); err == nil {
		m.cfg.ActiveWorld, m.cfg.Resume = disk.ActiveWorld, disk.Resume
	}
	if err := m.store.SaveConfig(m.cfg); err != nil {
		m.say(err.Error(), true)
	}
	return nil
}

func (m *model) ask(title, hint, value string, yes func(*model, string) tea.Cmd) {
	m.screen, m.question = ask, question{title: title, hint: hint, yes: yes}
	m.input.SetValue(value)
	m.input.CursorEnd()
}

func (m *model) confirm(title, hint string, yes func(*model, string) tea.Cmd, no func(*model) tea.Cmd) {
	m.screen, m.question = confirm, question{title: title, hint: hint, yes: yes, no: no}
}

func (m *model) say(text string, bad bool) { m.notice, m.bad = text, bad }

func (m *model) loadWorlds(selectName string) {
	worlds, err := m.store.Worlds()
	if err != nil {
		m.say(err.Error(), true)
		return
	}
	for _, key := range slices.Sorted(maps.Keys(m.states)) {
		st := m.states[key]
		if known := slices.ContainsFunc(worlds, func(w store.World) bool { return w.Name == st.World }); !known && !m.stopped(st.World) {
			// Its folder is gone, but it still has to be possible to stop it.
			worlds = append(worlds, store.World{Name: st.World, Version: st.Version, Port: st.Port})
		}
	}
	m.worlds = worlds
	m.loadPacks()
	for i, w := range worlds {
		if w.Name == selectName {
			m.selected = i
		}
	}
	m.selected = max(0, min(m.selected, len(worlds)-1))
	m.loadArt()
}

// send returns the request's id, or 0 if it couldn't be sent.
func (m *model) send(r sup.Request) int {
	if m.client == nil {
		m.say("Still connecting", false)
		return 0
	}
	id, err := m.client.Send(r)
	if err != nil {
		m.say(err.Error(), true)
		return 0
	}
	return id
}

func (m *model) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	next, cmd := m.update(msg)
	if m.askPorts && m.screen == home && !m.busy {
		m.askPorts = false
		m.sharedPort()
	}
	if find := m.findNewer(); find != nil {
		cmd = tea.Batch(cmd, find)
	}
	return next, cmd
}

func (m *model) update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case tea.WindowSizeMsg:
		m.width, m.height = msg.Width, msg.Height
		m.resize()
	case tickMsg:
		return m, tick() // keeps uptime current
	case connectedMsg:
		m.client = msg.client
		m.say("", false)
		return m, listen(msg.client)
	case lostMsg:
		if m.client == msg.client {
			m.client = nil
			m.creating, m.separate, m.busy = 0, 0, false // no answer is coming
		}
		return m, tea.Tick(time.Second, func(time.Time) tea.Msg { return retryMsg{} })
	case offlineMsg:
		m.say(msg.err.Error(), true)
		return m, tea.Tick(3*time.Second, func(time.Time) tea.Msg { return retryMsg{} })
	case retryMsg:
		return m, m.connect
	case eventMsg:
		m.event(msg.event)
		return m, listen(msg.client)
	case errMsg:
		m.busy = false
		m.say(msg.err.Error(), true)
	case ownerMsg:
		m.busy = false
		note := "Your worlds will only let you in."
		if was := m.cfg.Owner; was.UUID != "" && was.UUID != msg.player.UUID {
			note = "Each world lets you in, instead of " + was.Name + ", from its next start."
		}
		m.cfg.Owner = msg.player
		m.say("Hi "+msg.player.Name+". "+note, false)
		return m, m.saveConfig()

	case awayMsg:
		m.away = msg.away
	case catalogMsg:
		if len(msg.catalog) > 0 {
			m.catalog = msg.catalog
		}
		return m, tea.Tick(time.Hour, func(time.Time) tea.Msg { return recheckMsg{} })
	case recheckMsg:
		return m, loadCatalog
	case newerMsg:
		maps.Copy(m.newer, msg)
	case recheckPacksMsg:
		m.newer = newerMsg{}
		return m, recheckPacks()
	case lookupMsg:
		m.looked(msg)

	case tea.KeyPressMsg:
		return m, m.key(msg)
	default:
		var cmd tea.Cmd
		m.input, cmd = m.input.Update(msg)
		return m, cmd
	}
	return m, nil
}

func (m *model) event(ev sup.Event) {
	switch {
	case ev.Protocol != 0:
		m.ready = false
		m.states, m.lines = map[string]sup.State{}, map[string][]string{}
	case ev.Ready:
		m.ready = true
		m.askPorts, m.asked = m.askPorts || !m.asked, true
	case ev.Reload:
		m.loadWorlds(m.current())
	case ev.State != nil:
		st, was := *ev.State, m.state(ev.State.World)
		m.states[strings.ToLower(st.World)] = st
		if st.Phase != was.Phase && st.World == m.current() {
			m.say("", false)
		}
		if done := st.Task == "" && was.Task != ""; done || st.Phase != was.Phase { // files may have changed
			name := m.current()
			if done && strings.EqualFold(st.World, m.selectNext) {
				m.selectNext = ""
				if m.screen == home { // anywhere else, it would change what's being looked at
					name = st.World
				}
			}
			m.loadWorlds(name)
		}
	case ev.Reply != 0:
		if m.screen == pick && m.list.reload != nil {
			at := m.list.selected
			m.list.reload(m)
			m.list.selected = max(0, min(at, len(m.list.items)-1))
		}
		switch ev.Reply {
		case m.creating:
			m.creating, m.busy = 0, false
			if ev.Error != "" && m.screen == home {
				m.newWorldForm() // keeps everything that was picked
			}
		case m.separate:
			m.separate, m.askPorts = 0, ev.Error == "" // there may be another shared port
		}
		if len(ev.Clash) > 0 && ev.Reply == m.packing.id && (m.screen == home || m.screen == pick) {
			m.settingsClash(ev.Clash)
		} else if ev.Error != "" {
			m.say(ev.Error, true)
		} else if ev.Message != "" {
			m.say(ev.Message, false)
		}
	default:
		key := strings.ToLower(ev.World)
		if ev.Reset {
			m.lines[key] = nil
		}
		lines := append(m.lines[key], ev.Log...)
		if n := len(lines) - 1000; n > 0 {
			lines = append([]string(nil), lines[n:]...)
		}
		m.lines[key] = lines
		if strings.EqualFold(ev.World, m.watching) {
			m.showLines()
		}
	}
}

func (m *model) showLines() {
	follow := m.view.AtBottom()
	m.view.SetContentLines(m.lines[strings.ToLower(m.watching)])
	if follow {
		m.view.GotoBottom()
	}
}

func (m *model) key(k tea.KeyPressMsg) tea.Cmd {
	s := k.String()
	if s == "ctrl+c" {
		return tea.Quit
	}
	var cmd tea.Cmd
	switch m.screen {
	case home:
		return m.homeKey(s)
	case more:
		return m.moreKey(s)
	case pick:
		return m.pickKey(s)
	case console:
		switch s {
		case "esc":
			m.goHome()
		case "enter":
			if text := strings.TrimSpace(m.input.Value()); text != "" {
				if m.stopped(m.watching) { // an older supervisor would pass it to another world
					m.say(m.watching+" isn't running", true)
					break
				}
				m.say("", false)
				m.send(sup.Request{Op: "command", World: m.watching, Text: text})
				m.input.Reset()
				m.view.GotoBottom()
			}
		case "up", "down", "pgup", "pgdown":
			m.view, cmd = m.view.Update(k)
		default:
			m.input, cmd = m.input.Update(k)
		}
		return cmd
	case ask:
		switch s {
		case "esc":
			q := m.question
			m.goHome()
			if q.back != nil {
				q.back(m)
			}
		case "enter":
			if text := strings.TrimSpace(m.input.Value()); text != "" || m.question.back != nil {
				q := m.question
				m.goHome()
				return q.yes(m, text)
			}
		default:
			m.input, cmd = m.input.Update(k)
		}
		return cmd
	case confirm:
		q := m.question
		switch s {
		case "y":
			m.goHome()
			return q.yes(m, "")
		case "n", "esc":
			m.goHome()
			if q.back != nil {
				q.back(m)
			}
			if q.no != nil {
				return q.no(m)
			}
		}
	}
	return nil
}

func (m *model) goHome() {
	m.screen = home
	m.input.Reset()
	m.say("", false)
}

func (m *model) homeKey(s string) tea.Cmd {
	m.say("", false)
	name := m.current()
	st := m.state(name)
	switch s {
	case "e":
		if len(m.worlds) > 0 {
			m.settingsRow = 0
			m.settings(name)
		}
	case "x":
		if len(m.worlds) > 0 {
			m.export(name)
		}
	case "m":
		if len(m.worlds) > 0 {
			m.modRow = 0
			m.mods(name)
		}
	case "b":
		if len(m.worlds) > 0 {
			return m.backups()
		}
	case "q":
		return tea.Quit
	case "up", "k":
		m.selected = max(0, m.selected-1)
	case "down", "j":
		m.selected = max(0, min(len(m.worlds)-1, m.selected+1))
	case "s":
		switch {
		case len(m.worlds) == 0:
		case st.Phase == sup.Starting || st.Phase == sup.Running || st.Phase == sup.Preparing:
			m.stopOr("stop", "Stop", st)
		case st.Phase == sup.Stopped:
			if m.cfg.Owner.UUID == "" {
				m.askOwner() // without an owner nobody could join
				return nil
			}
			m.start(name)
		}
	case "r":
		if st.Phase == sup.Starting || st.Phase == sup.Running {
			m.stopOr("restart", "Restart", st)
		}
	case "c":
		if len(m.worlds) == 0 {
			break
		}
		m.screen, m.watching = console, name
		m.resize()
		m.showLines()
		m.view.GotoBottom()
	case "n":
		if !m.busy {
			m.addWorld()
		}
	case "?":
		m.screen = more
	}
	return nil
}

func (m *model) moreKey(s string) tea.Cmd {
	m.goHome()
	switch s {
	case "u":
		m.askOwner()
	case "f":
		if st := m.state(m.current()); st.PID != 0 {
			m.confirm("Force stop "+st.World+"?", "Anything since the last save will be lost.", func(m *model, _ string) tea.Cmd {
				m.send(sup.Request{Op: "kill", World: st.World})
				return nil
			}, nil)
		}
	}
	return nil
}

// stopOr checks first when it would disconnect somebody.
func (m *model) stopOr(op, verb string, st sup.State) {
	n := len(st.Players)
	if n == 0 {
		m.send(sup.Request{Op: op, World: st.World})
		return
	}
	m.confirm(verb+" "+st.World+"?", players(n)+" online: "+strings.Join(st.Players, ", "), func(m *model, _ string) tea.Cmd {
		m.send(sup.Request{Op: op, World: st.World})
		return nil
	}, nil)
}

// start checks first when the running worlds might not leave enough memory.
func (m *model) start(name string) {
	warning := sup.MemoryWarning(m.store, slices.Collect(maps.Values(m.states)), name)
	if warning == "" {
		m.send(sup.Request{Op: "start", World: name})
		return
	}
	m.confirm("Start "+name+" as well?", warning+" Running out would slow everything down or stop a world.", func(m *model, _ string) tea.Cmd {
		m.send(sup.Request{Op: "start", World: name})
		return nil
	}, nil)
}

// sharedPort asks which world keeps a port that several have. That was normal
// when only one could run at a time.
func (m *model) sharedPort() {
	if m.client != nil && m.client.Old() {
		return
	}
	names := m.store.SharedPort()
	if len(names) == 0 {
		return
	}
	port, at := m.store.Port(names[0]), 0
	var items []item
	for i, name := range names {
		it := item{label: name, run: func(m *model) tea.Cmd {
			m.separate = m.send(sup.Request{Op: "separate", World: name})
			return nil
		}}
		if !m.stopped(name) {
			at, it.detail = i, "running"
		}
		items = append(items, it)
	}
	m.pick(fmt.Sprintf("Which world keeps port %d?", port), items)
	m.list.selected = at
	m.list.note = "Several worlds can run at once now, so each needs its own port. Pick the one people already join: its address stays the same. The others get new ports, which won't change again."
}

func players(n int) string {
	if n == 1 {
		return "1 player"
	}
	return fmt.Sprintf("%d players", n)
}
