package tui

import (
	"fmt"
	"slices"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"

	"mcspawner/internal/store"
	sup "mcspawner/internal/supervisor"
)

// item is one row of a list screen.
type item struct {
	label, detail string
	run           func(m *model) tea.Cmd
	heading       string // starts a new section above this row
	id            string // finds the row again when the list changes
	about         string // shown under the rows while this one is selected
}

type list struct {
	title       string
	back        func(m *model) // parent list, or nil for home
	reload      func(m *model) // rebuilds the list after a change
	row         *int           // remembers the chosen row for when the list reopens
	items       []item
	note        string         // shown under the rows
	loading     bool           // the rows are still being looked up
	toggle      func(m *model) // switches between a short and a full list, or nil
	toggleLabel string
	selected    int
}

func (m *model) pick(title string, items []item) {
	m.screen, m.list = pick, list{title: title, items: items}
	m.lookup++ // whatever is still being looked up was for an earlier list
}

func (m *model) pickKey(s string) tea.Cmd {
	l := &m.list
	switch s {
	case "esc", "q":
		m.goHome()
		if l.back != nil {
			l.back(m)
		}
	case "up", "k":
		l.selected = max(0, l.selected-1)
	case "down", "j":
		l.selected = max(0, min(len(l.items)-1, l.selected+1))
	case "a":
		if l.toggle != nil {
			at := l.items[l.selected].label
			l.toggle(m)
			for i, it := range m.list.items { // stay on the same row if it's still there
				if it.label == at {
					m.list.selected = i
				}
			}
		}
	case "tab":
		l.nextSection()
	case "pgup":
		l.selected = max(0, l.selected-10)
	case "pgdown":
		l.selected = max(0, min(len(l.items)-1, l.selected+10))
	case "enter":
		if len(l.items) == 0 {
			return nil
		}
		run := l.items[l.selected].run
		if run == nil {
			return nil
		}
		if l.row != nil {
			*l.row = l.selected
		}
		m.goHome()
		return run(m)
	}
	return nil
}

// nextSection jumps to the next heading, going back to the first at the end.
func (l *list) nextSection() {
	n := len(l.items)
	for i := 1; i <= n; i++ {
		if at := (l.selected + i) % n; l.items[at].heading != "" {
			l.selected = at
			return
		}
	}
}

func (m *model) pickView() string {
	l := m.list
	col, detail := 0, 0
	for _, it := range l.items {
		if it.detail != "" { // rows without one can run past the column
			col = max(col, lipgloss.Width(it.label))
		}
		detail = max(detail, lipgloss.Width(it.detail))
	}
	col = min(col, max(12, m.inner()-4-detail, m.inner()*6/10)) // long labels and details share the width
	extra := 0
	for _, it := range l.items {
		if it.heading != "" {
			extra += 2
		}
	}
	note, about := "", 0
	if len(l.items) > 0 && slices.ContainsFunc(l.items, func(it item) bool { return it.about != "" }) {
		// Always as tall, so that the keys below don't jump around.
		lines := append(strings.Split(m.wrap(l.items[l.selected].about), "\n"), "", "")
		if len(lines) > 4 {
			lines[1] = ansi.Truncate(lines[1], m.inner()-1, "") + "…"
		}
		note, about = strings.Join(lines[:2], "\n"), 3
	}
	if l.note != "" {
		if note != "" {
			note += "\n"
		}
		note += m.wrap(l.note)
	}
	// Scroll when the list is taller than the screen. Only headings that show
	// take up space.
	room := m.height - 10 - about
	rows, first := 0, 0
	for rows = max(3, room); ; rows-- {
		first = max(0, min(l.selected-rows/2, len(l.items)-rows))
		tall := rows
		for _, it := range l.items[first:min(len(l.items), first+rows)] {
			if it.heading != "" {
				tall += 2
			}
		}
		if rows <= 3 || tall <= room {
			break
		}
	}
	var b strings.Builder
	b.WriteString(m.header() + "\n" + bold.Render(l.title) + "\n")
	for i := first; i < min(len(l.items), first+rows); i++ {
		it := l.items[i]
		if it.heading != "" {
			b.WriteString("\n" + bold.Render(it.heading) + "\n")
		}
		label := it.label
		if it.detail != "" {
			label = ansi.Truncate(label, col, "…")
			label += strings.Repeat(" ", col-lipgloss.Width(label))
		}
		if i == l.selected {
			b.WriteString(accent.Render("› " + label))
		} else {
			b.WriteString("  " + label)
		}
		b.WriteString("  " + dim.Render(it.detail) + "\n")
	}
	if note != "" {
		b.WriteString("\n" + dim.Render(note) + "\n")
	}
	if n := m.noticeLine(); n != "" {
		b.WriteString("\n" + n + "\n")
	}
	if len(l.items) == 0 {
		return b.String() + "\n" + m.keys("esc", "back")
	}
	keys := []string{"enter", "choose", "↑↓", "move"}
	if extra > 2 { // more than one section
		keys = append(keys, "tab", "next section")
	}
	if l.toggle != nil {
		keys = append(keys, "a", l.toggleLabel)
	}
	return b.String() + "\n" + m.keys(append(keys, "esc", "back")...)
}

// addWorld offers a new world or a copy of any singleplayer one.
func (m *model) addWorld() { m.addWorldFrom(store.Saves()) }

func (m *model) addWorldFrom(saves []store.Save) {
	items := []item{
		{label: "Create a new world", run: func(m *model) tea.Cmd { m.newWorld(); return nil }},
		{label: "Create one from a modpack", run: func(m *model) tea.Cmd { m.askPacks("", ""); return nil }},
	}
	name, wide, when := 0, 0, 0
	for _, v := range saves {
		name, wide = max(name, lipgloss.Width(v.Name)), max(wide, len(v.Info.Version))
		when = max(when, len(shortTime(v.Modified)))
	}
	if 6+name+wide+when > m.inner() {
		wide = 0 // too narrow to line up the dates
	}
	for i, v := range saves {
		it := item{
			label:  v.Name,
			detail: fmt.Sprintf("%-*s  %s", wide, v.Info.Version, shortTime(v.Modified)),
			run:    func(m *model) tea.Cmd { return m.importSave(v) },
		}
		if i == 0 {
			it.heading = "Import a world"
		}
		items = append(items, it)
	}
	for i, d := range m.store.DeletedWorlds() {
		it := item{label: d.Name, detail: shortTime(d.Last.Time), run: func(m *model) tea.Cmd { m.undelete(d); return nil }}
		if i == 0 {
			it.heading = "Restore a deleted world"
		}
		items = append(items, it)
	}
	m.pick("Add a world", items)
	if len(saves) == 0 {
		m.list.note = "No singleplayer worlds found to import."
	}
}

func (m *model) undelete(d store.DeletedWorld) {
	restore := func(m *model, name string) {
		m.selectNext = name
		m.send(sup.Request{Op: "undelete", File: d.Dir, World: name})
	}
	if !m.hasWorld(d.Name) {
		restore(m, d.Name)
		return
	}
	m.ask("Name for the restored world", "You already have a world called "+d.Name+".", "", func(m *model, name string) tea.Cmd {
		if name == "" {
			m.addWorld()
			return nil
		}
		restore(m, name)
		return nil
	})
	m.question.back = (*model).addWorld
}

func (m *model) importSave(v store.Save) tea.Cmd {
	name := store.CleanName(v.Name)
	if name != "" && !m.hasWorld(name) {
		return m.importAs(v, name)
	}
	hint := "Letters, numbers, spaces, - and _ only."
	if name != "" {
		hint = "You already have a world called " + name + "."
	}
	m.ask("Name for the imported world", hint, "", func(m *model, name string) tea.Cmd {
		if err := store.ValidName(name); err != nil {
			m.say("Name: "+err.Error(), true)
			return nil
		}
		return m.importAs(v, name)
	})
	return nil
}

func (m *model) importAs(v store.Save, name string) tea.Cmd {
	return m.pickVersion(versionPicker{
		world: name, current: v.Info.Version, importing: true,
		note: "This makes a copy, and a newer version upgrades it. Your singleplayer world isn't changed.",
		back: (*model).addWorld,
		picked: func(m *model, version string) {
			if version == "" {
				m.addWorld()
				return
			}
			m.selectNext = name
			m.send(sup.Request{Op: "import", World: name, Source: v.Path, Version: version})
		},
	})
}

func (m *model) hasWorld(name string) bool {
	for _, w := range m.worlds {
		if strings.EqualFold(w.Name, name) {
			return true
		}
	}
	return false
}

// backups lists what a world can go back to. The automatic ones are added once
// they're found, since their folder may be on a drive that takes long to answer.
func (m *model) backups() tea.Cmd {
	name := m.worlds[m.selected].Name
	list, err := m.store.Backups(name)
	if err != nil {
		m.say(err.Error(), true)
		return nil
	}
	m.listBackups(name, list)
	m.list.loading, m.list.note = true, "Looking for automatic backups..."
	id, s := m.lookup, m.store
	return func() tea.Msg {
		autos, err := s.AutoBackups(name)
		return lookupMsg{id: id, show: func(m *model) {
			at := m.list.items[m.list.selected].id
			m.listBackups(name, store.MergeBackups(list, autos))
			m.list.selected = max(0, slices.IndexFunc(m.list.items, func(it item) bool { return it.id == at }))
			if err != nil {
				m.list.note = "Some automatic backups may be missing here: " + err.Error()
			}
		}}
	}
}

func (m *model) listBackups(name string, list []store.Backup) {
	items := []item{{label: "Back up now", run: func(m *model) tea.Cmd {
		m.send(sup.Request{Op: "backup", World: name})
		return nil
	}}}
	for _, b := range list {
		when := shortTime(b.Time)
		detail := sup.Size(b.Size)
		if b.Kind != store.Manual {
			detail += " · " + map[string]string{store.BeforeSwitch: "on switch", store.BeforeRestore: "pre-restore", store.BeforeUpdate: "pre-update", store.BeforeMods: "pre-mods", store.BeforeDelete: "on delete", store.Auto: "automatic", store.ManualCopy: "manual copy"}[b.Kind]
		}
		items = append(items, item{id: b.File, label: when, detail: strings.TrimSuffix(detail, " · "), run: func(m *model) tea.Cmd {
			m.confirmRestore(name, b.File, when)
			return nil
		}})
	}
	m.pick("Backups of "+name, items)
}

func (m *model) confirmRestore(name, file, when string) {
	if !m.stopped(name) {
		m.say("Stop "+name+" before restoring it.", true)
		return
	}
	m.confirm(fmt.Sprintf("Restore %s to %s?", name, when), "The world as it is now is backed up first.", func(m *model, _ string) tea.Cmd {
		m.send(sup.Request{Op: "restore", World: name, File: file})
		return nil
	}, nil)
}

func shortTime(t time.Time) string {
	if t.Year() != time.Now().Year() {
		return t.Format("Jan 2 2006 3:04 PM")
	}
	return t.Format("Jan 2 3:04 PM")
}
