package tui

import (
	"fmt"
	"maps"
	"slices"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"

	"mcspawner/internal/store"
	sup "mcspawner/internal/supervisor"
)

// The basic terminal colors follow whatever theme the terminal uses.
var (
	bold   = lipgloss.NewStyle().Bold(true)
	dim    = lipgloss.NewStyle().Faint(true)
	accent = lipgloss.NewStyle().Foreground(lipgloss.Cyan)
	good   = lipgloss.NewStyle().Foreground(lipgloss.Green)
	warn   = lipgloss.NewStyle().Foreground(lipgloss.Yellow)
	danger = lipgloss.NewStyle().Foreground(lipgloss.Red)
)

const maxWidth = 60 // stays easy to read on a wide screen

func (m *model) resize() {
	m.view.SetWidth(max(1, m.width-2))
	m.view.SetHeight(max(1, m.height-5-strings.Count(m.noticeLine(), "\n")))
	m.input.SetWidth(max(1, m.width-6))
}

func (m *model) View() tea.View {
	var body string
	switch m.screen {
	case console:
		body = m.consoleView()
	case more:
		body = m.moreView()
	case pick:
		body = m.pickView()
	case ask:
		body = m.header() + "\n" + bold.Render(m.question.title) + "\n" + m.hint() + "\n" + m.input.View() + "\n\n" + m.keys("enter", "ok", "esc", "cancel")
	case confirm:
		body = m.header() + "\n" + bold.Render(m.question.title) + "\n" + m.hint() + "\n" + m.keys("y", "yes", "n", "no")
	default:
		body = m.homeView()
	}
	lines := strings.Split(body, "\n")
	for i, l := range lines {
		lines[i] = " " + ansi.Truncate(l, max(1, m.width-2), "…")
	}
	v := tea.NewView(strings.Join(lines, "\n"))
	v.AltScreen = true
	v.WindowTitle = store.App
	return v
}

func (m *model) inner() int { return max(10, min(maxWidth, m.width-2)) }

func (m *model) wrap(s string) string { return lipgloss.Wrap(s, m.inner(), " ") }

func (m *model) hint() string {
	if m.question.hint == "" {
		return ""
	}
	return dim.Render(m.wrap(m.question.hint)) + "\n"
}

func status(p sup.Phase) string {
	switch p {
	case sup.Running:
		return good.Render("● Running")
	case sup.Starting, sup.Preparing:
		return warn.Render("● Starting")
	case sup.Stopping:
		return warn.Render("● Stopping")
	case sup.Stopped:
		return dim.Render("○ Stopped")
	}
	return dim.Render("○ Connecting")
}

// header is the selected world's name and status plus one line of detail.
func (m *model) header() string {
	name, version := store.App, ""
	if len(m.worlds) > 0 {
		name, version = m.worlds[m.selected].Name, m.worlds[m.selected].Version
	}
	st := m.state(m.current())
	if st.Version != "" {
		version = st.Version
	}
	right := status(st.Phase)
	name = ansi.Truncate(name, max(1, m.inner()-lipgloss.Width(right)-2), "…")
	gap := max(2, m.inner()-lipgloss.Width(name)-lipgloss.Width(right))
	parts := []string{}
	if version != "" {
		if len(m.worlds) > 0 && m.worlds[m.selected].Fabric != "" {
			version += " Fabric"
		}
		parts = append(parts, version)
	}
	switch st.Phase {
	case sup.Running:
		parts = append(parts, "up "+uptime(time.Since(st.StartedAt)))
		if !st.Reattached {
			parts = append(parts, players(len(st.Players)))
		}
		if st.MemoryBytes > 0 {
			parts = append(parts, fmt.Sprintf("%.1f GB", float64(st.MemoryBytes)/(1<<30)))
		}
	case sup.Preparing, sup.Starting, sup.Stopping:
		parts = append(parts, st.Detail)
	}
	return bold.Render(name) + strings.Repeat(" ", gap) + right + "\n" + dim.Render(strings.Join(parts, " · ")) + "\n"
}

func (m *model) homeView() string {
	var b strings.Builder
	b.WriteString(m.header() + "\n")
	st := m.state(m.current())
	if len(m.worlds) > 0 {
		// Shown while it's stopped too, since a world's address never changes.
		port := st.Port
		if port == 0 {
			port = m.worlds[m.selected].Port // never read files here: drawing happens all the time
		}
		suffix := ""
		if port != store.FirstPort && port != 0 {
			suffix = fmt.Sprintf(":%d", port)
		}
		b.WriteString(dim.Render("Join here: ") + accent.Render("localhost"+suffix) + "\n\n")
		b.WriteString(m.awayLines(suffix))
		if p := st.SavingProblem(); p != "" {
			b.WriteString("\n" + warn.Render(m.wrap(p)) + "\n")
		} else if st.Reattached {
			b.WriteString("\n" + dim.Render(m.wrap("Reconnected to a server that was already running. Restart it to use the console.")) + "\n")
		}
		b.WriteString("\n")
	}
	if n := m.newerNote(); n != "" {
		b.WriteString(n + "\n\n")
	}
	b.WriteString(dim.Render("Worlds") + "\n")
	if len(m.worlds) == 0 {
		b.WriteString("None yet. Press " + accent.Render("n") + " to create or import one.\n")
	}
	b.WriteString(m.worldRows())
	b.WriteString("\n")
	if n := m.noticeLine(); n != "" {
		b.WriteString(n + "\n\n")
	}
	var keys []string
	switch st.Phase {
	case sup.Running, sup.Starting:
		keys = append(keys, "s", "stop", "r", "restart")
	case sup.Preparing:
		keys = append(keys, "s", "cancel")
	case sup.Stopped:
		if len(m.worlds) > 0 {
			keys = append(keys, "s", "start")
		}
	}
	if len(m.worlds) > 0 {
		keys = append(keys, "c", "console")
		if m.worlds[m.selected].Fabric != "" {
			keys = append(keys, "m", "mods")
		}
		keys = append(keys, "b", "backups", "e", "settings", "x", "export")
	}
	keys = append(keys, "n", "add world", "?", "more", "q", "quit")
	return m.withArt(b.String(), m.keys(keys...))
}

// newerNote mentions a newer release for the world in the header. It never
// asks for anything; updating stays in settings.
func (m *model) newerNote() string {
	if len(m.worlds) > 0 && m.worlds[m.selected].Fabric != "" { // its mods tie it to its Minecraft version
		for _, p := range m.packs[m.current()] {
			if v := m.newerPack(m.current(), p); v.ID != "" {
				return warn.Render("↑ Modpack " + ansi.Truncate(v.Number, 14, "…") + " is available")
			}
		}
		return ""
	}
	st := m.state(m.current())
	version := st.Version
	if st.Phase == "" || st.Phase == sup.Stopped {
		if len(m.worlds) == 0 || m.worlds[m.selected].LastPlayed.IsZero() {
			return "" // nothing to update yet
		}
		version = m.worlds[m.selected].Version
	}
	id := m.catalog.NewerRelease(version)
	if id == "" {
		return ""
	}
	return warn.Render("↑ Minecraft " + id + " is available")
}

// worldRows shows each world's version and when it was last played, or what
// it's doing if it's running.
func (m *model) worldRows() string {
	when := make([]string, len(m.worlds))
	name, version, last := 0, 0, 0
	for i, w := range m.worlds {
		st := m.state(w.Name)
		switch {
		case st.Phase == sup.Running && len(st.Players) > 0:
			when[i] = "running · " + players(len(st.Players))
		case !m.stopped(w.Name):
			when[i] = string(st.Phase)
		case st.Task != "":
			when[i] = "busy"
		case w.Damaged:
			when[i] = "damaged"
		case st.Error != "":
			when[i] = "problem"
		case w.LastPlayed.IsZero():
			when[i] = "not played"
		default:
			when[i] = shortTime(w.LastPlayed)
		}
		name, version, last = max(name, len(w.Name)), max(version, len(w.Version)), max(last, lipgloss.Width(when[i]))
	}
	gap := "  "
	if 6+name+version+last <= m.inner() {
		// everything fits on one line
	} else if m.inner() < maxWidth {
		gap = "\n    " // a phone: the time goes underneath
		name = min(name, max(8, m.inner()-4-version))
	} else {
		name = max(8, m.inner()-6-version-last) // long names give way
	}
	var b strings.Builder
	for i, w := range m.worlds {
		label := fmt.Sprintf("%-*s", name, ansi.Truncate(w.Name, name, "…"))
		if i == m.selected {
			b.WriteString(accent.Render("› " + label))
		} else {
			b.WriteString("  " + label)
		}
		style := dim
		if st := m.state(w.Name); st.Phase == sup.Running {
			style = good
		} else if !m.stopped(w.Name) || st.Task != "" {
			style = warn
		} else if st.Error != "" {
			style = danger
		}
		b.WriteString("  " + dim.Render(fmt.Sprintf("%-*s", version, w.Version)) + gap + style.Render(when[i]) + "\n")
	}
	return b.String()
}

func (m *model) moreView() string {
	owner := m.cfg.Owner.Name
	if owner == "" {
		owner = "not set"
	}
	s := m.header() + "\n" + dim.Render("Username  ") + owner + "\n" + dim.Render("Files     ") + m.store.Root + "\n\n"
	keys := []string{"u", "change username"}
	if m.state(m.current()).PID != 0 {
		keys = append(keys, "f", "force stop")
	}
	return s + m.keys(append(keys, "esc", "back")...) + "\n\n" +
		dim.Render(m.wrap("Quitting leaves your worlds running."))
}

func (m *model) consoleView() string {
	m.resize()
	right := status(m.state(m.watching).Phase)
	gap := max(2, m.width-2-lipgloss.Width(m.watching)-lipgloss.Width(right))
	s := bold.Render(m.watching) + strings.Repeat(" ", gap) + right + "\n"
	s += m.view.View() + "\n"
	s += m.noticeLine() + "\n"
	return s + m.input.View() + "\n" + m.keys("enter", "send", "↑↓", "scroll", "esc", "back")
}

func (m *model) autoProblem(name string) string {
	for _, w := range m.worlds {
		if w.Name == name && w.BackupFolder != "" {
			return w.AutoError
		}
	}
	return ""
}

// noticeLine shows the latest problem, whichever side it came from. Work on
// another world shows up when there's nothing to say about the selected one.
func (m *model) noticeLine() string {
	name := m.current()
	if m.screen == console {
		name = m.watching
	}
	st := m.state(name)
	other := ""
	for _, key := range slices.Sorted(maps.Keys(m.states)) {
		if t := m.states[key].Task; other == "" {
			other = t
		}
	}
	switch {
	case m.notice != "" && m.bad:
		return danger.Render(m.wrap(m.notice))
	case st.Task != "":
		return warn.Render(m.wrap(st.Task))
	case m.notice != "":
		return dim.Render(m.wrap(m.notice))
	case st.Error != "":
		return danger.Render(m.wrap(st.Error))
	case st.Phase == sup.Stopping && time.Since(st.StoppingAt) > time.Minute:
		return warn.Render(m.wrap("Still saving. If it's stuck, press ? to force stop."))
	case st.NeedsRestart:
		return warn.Render(m.wrap("Restart " + st.World + " to apply its new settings."))
	case m.autoProblem(name) != "":
		return warn.Render(m.wrap("The automatic backup failed: " + m.autoProblem(name)))
	case other != "":
		return warn.Render(m.wrap(other))
	}
	return ""
}

// keys lays out key/label pairs, moving to a new line when the width runs out.
func (m *model) keys(pairs ...string) string {
	var lines []string
	line := ""
	for i := 0; i+1 < len(pairs); i += 2 {
		item := accent.Render(pairs[i]) + " " + dim.Render(pairs[i+1])
		if line != "" && lipgloss.Width(line)+3+lipgloss.Width(item) > m.inner() {
			lines, line = append(lines, line), ""
		}
		if line != "" {
			line += "   "
		}
		line += item
	}
	return strings.Join(append(lines, line), "\n")
}

func uptime(d time.Duration) string {
	switch {
	case d < time.Minute:
		return fmt.Sprintf("%ds", max(0, int(d.Seconds())))
	case d < time.Hour:
		return fmt.Sprintf("%dm", int(d.Minutes()))
	}
	return fmt.Sprintf("%dh %dm", int(d.Hours()), int(d.Minutes())%60)
}
