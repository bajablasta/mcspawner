// Package tui is the terminal interface. It holds no server logic: closing it
// leaves the supervisor and the game running.
package tui

import (
	"context"
	"fmt"
	"net"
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
	lines                          []string

	state    sup.State
	worlds   []store.World
	selected int
	away     string // this computer's Tailscale address
	notice   string // short-lived problem or progress message
	bad      bool
	busy     bool
	width    int
	height   int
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
	latestMsg  struct {
		version string
		open    func(*model)
	}
	createdMsg      struct{ name string }
	catalogMsg      struct{ catalog fetch.Catalog }
	recheckMsg      struct{}
	createFailedMsg struct{ err error }
)

func Run(s store.Store) error {
	cfg, err := s.LoadConfig()
	if err != nil {
		return err
	}
	m := &model{store: s, cfg: cfg, input: textinput.New(), view: viewport.New(), away: tailscaleIP(), width: 60, height: 24}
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

func (m *model) Init() tea.Cmd { return tea.Batch(m.connect, loadCatalog, tick(), m.input.Focus()) }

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

// saveConfig keeps the active world the supervisor may have written meanwhile.
func (m *model) saveConfig() tea.Cmd {
	if disk, err := m.store.LoadConfig(); err == nil {
		m.cfg.ActiveWorld = disk.ActiveWorld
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
	m.worlds = worlds
	for i, w := range worlds {
		if w.Name == selectName {
			m.selected = i
		}
	}
	m.selected = max(0, min(m.selected, len(worlds)-1))
}

func (m *model) send(r sup.Request) {
	if m.client == nil {
		m.say("Still connecting", false)
		return
	}
	if _, err := m.client.Send(r); err != nil {
		m.say(err.Error(), true)
	}
}

func (m *model) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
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
		m.cfg.Owner = msg.player
		m.say("Hi "+msg.player.Name+". Your worlds will only let you in.", false)
		return m, m.saveConfig()
	case latestMsg:
		m.busy = false
		m.say("", false)
		msg.open(m)
	case catalogMsg:
		if len(msg.catalog) > 0 {
			m.catalog = msg.catalog
		}
		return m, tea.Tick(time.Hour, func(time.Time) tea.Msg { return recheckMsg{} })
	case recheckMsg:
		return m, loadCatalog
	case releasesMsg:
		m.showReleases(msg)
	case versionsMsg:
		m.showVersions(msg)
	case createFailedMsg:
		m.busy = false
		if m.screen == home {
			m.newWorldForm() // keeps everything that was picked
		}
		m.say(msg.err.Error(), true)
	case createdMsg:
		m.busy = false
		m.loadWorlds(msg.name)
		m.say("Created "+msg.name, false)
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
	case ev.State != nil:
		if ev.State.Phase != m.state.Phase {
			m.loadWorlds(ev.State.World)
			m.say("", false)
		}
		if ev.State.Task == "" && m.state.Task != "" { // files may have changed
			name := m.selectNext
			if name == "" && len(m.worlds) > 0 {
				name = m.worlds[m.selected].Name
			}
			m.selectNext = ""
			m.loadWorlds(name)
		}
		m.state = *ev.State
	case ev.Reply != 0:
		if m.screen == pick && m.list.reload != nil {
			at := m.list.selected
			m.list.reload(m)
			m.list.selected = max(0, min(at, len(m.list.items)-1))
		}
		if ev.Error != "" {
			m.say(ev.Error, true)
		} else if ev.Message != "" {
			m.say(ev.Message, false)
		}
	default:
		if ev.Reset {
			m.lines = nil
		}
		m.lines = append(m.lines, ev.Log...)
		if n := len(m.lines) - 1000; n > 0 {
			m.lines = append([]string(nil), m.lines[n:]...)
		}
		follow := m.view.AtBottom()
		m.view.SetContentLines(m.lines)
		if follow {
			m.view.GotoBottom()
		}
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
				m.say("", false)
				m.send(sup.Request{Op: "command", Text: text})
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
	active := m.state.Phase == sup.Starting || m.state.Phase == sup.Running
	switch s {
	case "enter":
		if m.canSwitch() {
			m.stopOr("switch", "Switch from", m.worlds[m.selected].Name)
		}
	case "e":
		if len(m.worlds) > 0 {
			m.settingsRow = 0
			m.settings(m.worlds[m.selected].Name)
		}
	case "x":
		if len(m.worlds) > 0 {
			m.export(m.worlds[m.selected].Name)
		}
	case "b":
		if len(m.worlds) > 0 {
			m.backups()
		}
	case "q":
		return tea.Quit
	case "up", "k":
		m.selected = max(0, m.selected-1)
	case "down", "j":
		m.selected = max(0, min(len(m.worlds)-1, m.selected+1))
	case "s":
		switch {
		case active || m.state.Phase == sup.Preparing:
			m.stopOr("stop", "Stop", "")
		case m.state.Phase == sup.Stopped && len(m.worlds) > 0:
			if m.cfg.Owner.UUID == "" {
				m.askOwner() // without an owner nobody could join
				return nil
			}
			m.send(sup.Request{Op: "start", World: m.worlds[m.selected].Name})
		}
	case "r":
		if active {
			m.stopOr("restart", "Restart", "")
		}
	case "c":
		m.screen = console
		m.resize()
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
		if m.state.PID != 0 {
			m.confirm("Force stop "+m.state.World+"?", "Anything since the last save will be lost.", func(m *model, _ string) tea.Cmd {
				m.send(sup.Request{Op: "kill"})
				return nil
			}, nil)
		}
	}
	return nil
}

// stopOr checks first when it would disconnect somebody.
func (m *model) stopOr(op, verb, world string) {
	n := len(m.state.Players)
	if n == 0 {
		m.send(sup.Request{Op: op, World: world})
		return
	}
	m.confirm(verb+" "+m.state.World+"?", players(n)+" online: "+strings.Join(m.state.Players, ", "), func(m *model, _ string) tea.Cmd {
		m.send(sup.Request{Op: op, World: world})
		return nil
	}, nil)
}

// canSwitch is true when another world than the active one is selected.
func (m *model) canSwitch() bool {
	return len(m.worlds) > 0 && m.worlds[m.selected].Name != m.state.World &&
		(m.state.Phase == sup.Running || m.state.Phase == sup.Starting)
}

func players(n int) string {
	if n == 1 {
		return "1 player"
	}
	return fmt.Sprintf("%d players", n)
}

// tailscaleIP finds this computer's address in the range Tailscale uses.
func tailscaleIP() string {
	_, cgnat, _ := net.ParseCIDR("100.64.0.0/10")
	addrs, _ := net.InterfaceAddrs()
	for _, a := range addrs {
		if n, ok := a.(*net.IPNet); ok && cgnat.Contains(n.IP) {
			return n.IP.String()
		}
	}
	return ""
}
