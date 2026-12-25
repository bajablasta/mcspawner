package tui

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"

	tea "charm.land/bubbletea/v2"

	"mcspawner/internal/fetch"
	"mcspawner/internal/store"
	sup "mcspawner/internal/supervisor"
)

type versionsMsg struct {
	world, current      string
	releases, snapshots []string
	err                 error
}

// form is where a settings screen reads and writes: a world on disk, or a
// draft of one that hasn't been created yet.
type form struct {
	get  func(key, fallback string) string
	set  func(m *model, key, value string)
	open func(m *model) // shows the screen again
}

func (f form) choice(label, title, key, fallback string, values ...string) item {
	current := f.get(key, fallback)
	return item{label: label, detail: plain(current), run: func(m *model) tea.Cmd {
		m.choose(f, title, key, current, values, plain)
		return nil
	}}
}

func (f form) text(label, hint, key, fallback string) item {
	current := f.get(key, fallback)
	return item{label: label, detail: current, run: func(m *model) tea.Cmd {
		m.edit(f, label, hint, key, current)
		return nil
	}}
}

func (f form) difficulty() item {
	return f.choice("Difficulty", "Difficulty", "difficulty", "easy", "peaceful", "easy", "normal", "hard")
}

func (f form) gameMode(label, title string) item {
	return f.choice(label, title, "gamemode", "survival", "survival", "creative", "adventure", "spectator")
}

// server lists the options that a new and an existing world have in common.
func (f form) server() []item {
	on := f.get("white-list", "false") == "true"
	memory := f.get(store.Memory, "")
	return []item{
		f.text("Max players", "1 to 1000", "max-players", "20"),
		f.text("View distance", "3 to 32 chunks. Lower is easier on the computer and connection.", "view-distance", "10"),
		{label: "Whitelist", detail: onOff(on), run: func(m *model) tea.Cmd { m.whitelist(f, on); return nil }},
		{label: "Memory", detail: gigabytes(memory), run: func(m *model) tea.Cmd {
			var values []string
			for _, gb := range []int{2, 4, 6, 8, 12, 16} {
				values = append(values, fmt.Sprint(gb*1024))
			}
			m.choose(f, "Memory limit", store.Memory, memory, values, gigabytes)
			return nil
		}},
	}
}

func onOff(on bool) string {
	if on {
		return "on"
	}
	return "off"
}

func gigabytes(mb string) string {
	n, _ := strconv.Atoi(mb)
	return fmt.Sprintf("%g GB", float64(n)/1024)
}

// plain drops Minecraft's prefix: "minecraft:large_biomes" is "large biomes".
func plain(v string) string {
	return strings.ReplaceAll(strings.TrimPrefix(v, "minecraft:"), "_", " ")
}

// settings lists the options people change most, then links to the rest.
func (m *model) settings(name string) {
	w, err := m.store.World(name)
	if err != nil {
		m.say(err.Error(), true)
		return
	}
	f := m.worldForm(name, func(m *model) { m.settings(name) })
	items := append([]item{f.difficulty(), f.gameMode("Default game mode", "Game mode for new players")}, f.server()...)
	for i, it := range items {
		if it.label == "Whitelist" {
			items[i] = m.whitelistItem(name, it.detail == "on")
		}
	}
	port := f.text("Port", "Players have this in the address they saved, so only change it if you have to.", "server-port", fmt.Sprint(store.FirstPort))
	items = append(items, port,
		item{label: "Minecraft version", detail: w.Version, run: func(m *model) tea.Cmd { return m.versions(name, w.Version) }},
		item{label: "All settings", run: func(m *model) tea.Cmd { m.allRow = 0; m.allSettings(name); return nil }},
		item{label: "Delete world", run: func(m *model) tea.Cmd { m.deleteWorld(name); return nil }})
	m.pick("Settings for "+name, items)
	m.list.reload = f.open
	m.list.row, m.list.selected = &m.settingsRow, m.settingsRow
}

// deleteWorld wants the name typed out, so that it can't happen by accident.
func (m *model) deleteWorld(name string) {
	if !m.stopped(name) {
		m.settings(name)
		m.say("Stop "+name+" before deleting it.", true)
		return
	}
	m.ask("Type "+name+" to delete it", "A final backup is made first, so you can restore it later.", "", func(m *model, typed string) tea.Cmd {
		if !strings.EqualFold(typed, name) {
			m.settings(name)
			m.say("That didn't match, so nothing was deleted.", false)
			return nil
		}
		m.send(sup.Request{Op: "delete", World: name})
		return nil
	})
	m.question.back = func(m *model) { m.settings(name) }
}

// worldForm edits an existing world through the supervisor.
func (m *model) worldForm(name string, open func(*model)) form {
	return form{
		get: func(key, fallback string) string {
			if key == store.Memory {
				w, _ := m.store.World(name)
				return fmt.Sprint(w.MemoryMB)
			}
			return m.store.Property(name, key, fallback)
		},
		set: func(m *model, key, value string) {
			m.send(sup.Request{Op: "set", World: name, Key: key, Value: value})
		},
		open: open,
	}
}

func (m *model) choose(f form, title, key, current string, values []string, show func(string) string) {
	if current != "" && !slices.Contains(values, current) {
		values = append([]string{current}, values...) // such as a data pack's own world type
	}
	var items []item
	at := 0
	for i, v := range values {
		detail := meaning(key, v)
		if v == current {
			at, detail = i, strings.TrimPrefix(detail+" · current", " · ")
		}
		items = append(items, item{label: show(v), detail: detail, run: func(m *model) tea.Cmd {
			f.open(m)
			m.apply(f, key, v)
			return nil
		}})
	}
	m.pick(title, items)
	m.list.selected = at
	m.list.back = f.open
	if key == "level-type" {
		m.list.note = "This only affects a world that hasn't been started yet."
	}
}

// meaning explains values that are only numbers.
func meaning(key, value string) string {
	if key != "op-permission-level" && key != "function-permission-level" {
		return ""
	}
	return map[string]string{"0": "nothing extra", "1": "build near spawn", "2": "cheats", "3": "kick and ban", "4": "everything"}[value]
}

// edit asks for a value, then returns to the list it came from.
func (m *model) edit(f form, label, hint, key, value string) {
	m.ask(label, hint, value, func(m *model, text string) tea.Cmd {
		f.open(m)
		m.apply(f, key, text)
		return nil
	})
	m.question.back = f.open
}

// apply changes a setting, asking first if that would let strangers in or
// leave players with an address that no longer works.
func (m *model) apply(f form, key, value string) {
	title, hint := "", ""
	switch {
	case key == "server-port":
		if err := store.CheckSetting(key, value); err != nil {
			m.say(err.Error(), true)
			return
		}
		if value != f.get(key, fmt.Sprint(store.FirstPort)) {
			title, hint = "Change the port to "+value+"?", "Everyone who has saved this world's address will need the new one."
		}
	case value != "false" || f.get(key, "") == "false":
	case key == "online-mode":
		title, hint = "Turn off account checks?", "Anyone who can reach this computer could join using your name."
	case key == "white-list":
		title, hint = "Turn off the whitelist?", "Anyone with a Minecraft account who can reach this computer could join."
	}
	if title == "" {
		f.set(m, key, value)
		return
	}
	m.confirm(title, hint, func(m *model, _ string) tea.Cmd {
		f.open(m)
		f.set(m, key, value)
		return nil
	}, nil)
	m.question.back = f.open
}

func (m *model) whitelist(f form, on bool) {
	f.open(m)
	m.apply(f, "white-list", strconv.FormatBool(!on))
}

func (m *model) allSettings(name string) {
	f := m.worldForm(name, func(m *model) { m.allSettings(name) })
	list, err := m.store.Settings(name)
	if err != nil {
		m.say(err.Error(), true)
		return
	}
	var items []item
	for _, p := range list {
		shown, value, hint := p.Value, p.Value, ""
		if store.Secret(p.Key) && value != "" {
			shown, value, hint = "hidden", "", "The current value is hidden. Enter a new one, or esc to keep it."
		}
		items = append(items, item{label: p.Key, detail: shown, run: func(m *model) tea.Cmd {
			if values := store.Choices(p.Key, p.Value); values != nil {
				m.choose(f, p.Key, p.Key, p.Value, values, plain)
			} else {
				m.edit(f, p.Key, hint, p.Key, value)
			}
			return nil
		}})
	}
	m.pick("All settings for "+name, items)
	m.list.row, m.list.selected = &m.allRow, min(m.allRow, len(items)-1)
	m.list.back = func(m *model) { m.settings(name) }
	m.list.reload = f.open
}

func (m *model) versions(name, current string) tea.Cmd {
	if w, _ := m.store.World(name); w.Fabric != "" {
		m.settings(name)
		m.say("The version of a Fabric world can't be changed yet, since its mods have to match.", false)
		return nil
	}
	if !m.stopped(name) {
		m.settings(name)
		m.say("Stop "+name+" before changing its version.", true)
		return nil
	}
	if _, err := store.ReadLevel(filepath.Join(m.store.WorldDir(name), "world")); errors.Is(err, os.ErrNotExist) {
		// There's no world data to damage yet, so offer everything.
		back := func(m *model) { m.settings(name) }
		return m.pickVersion(versionPicker{world: name, current: current, note: "This world hasn't been started yet, so it can use any version.", back: back, picked: func(m *model, id string) {
			m.settings(name)
			if id != "" && id != current {
				m.send(sup.Request{Op: "update", World: name, Version: id})
			}
		}})
	}
	m.versionList(name, nil, "Looking up versions...")
	m.list.loading = true
	return func() tea.Msg {
		v := versionsMsg{world: name, current: current}
		v.releases, v.snapshots, v.err = fetch.Versions(context.Background(), current)
		other := func(id string) bool { return id == current }
		v.releases, v.snapshots = slices.DeleteFunc(v.releases, other), slices.DeleteFunc(v.snapshots, other)
		return v
	}
}

type releasesMsg struct {
	releases, snapshots []string
	err                 error
	show                func(m *model, releases, snapshots []string)
}

type versionPicker struct {
	world, note string
	current     string // marked in the list, and where it starts
	importing   bool   // current is what the world was last played in
	fabric      bool   // leave out what Fabric doesn't support
	back        func(*model)
	picked      func(*model, string)
}

// pickVersion lists releases and lets other versions be typed in. An import
// only gets versions that won't damage the world, starting at the newest.
func (m *model) pickVersion(p versionPicker) tea.Cmd {
	title, current, mark := "Minecraft version for "+p.world, p.current, "current"
	back, picked := p.back, p.picked
	if p.importing {
		mark = "last played"
	}
	m.pick(title, nil)
	m.list.note, m.list.back, m.list.loading = "Looking up versions...", back, true
	var show func(m *model, releases, snapshots []string)
	show = func(m *model, releases, snapshots []string) {
		items := []item{{label: "Type a version", run: func(m *model) tea.Cmd {
			m.ask(title, "A release or snapshot, such as 26.3 or 26.4-snapshot-6.", current, func(m *model, id string) tea.Cmd {
				picked(m, id)
				return nil
			})
			m.question.back = back
			return nil
		}}}
		at := 0
		add := func(heading string, ids []string) {
			for i, id := range ids {
				it := item{label: id, run: func(m *model) tea.Cmd { picked(m, id); return nil }}
				if i == 0 {
					it.heading = heading
				}
				if id == current {
					at, it.detail = len(items), mark
				}
				items = append(items, it)
			}
		}
		add("Releases", m.shown(releases, current))
		add("Snapshots", m.shown(snapshots, current))
		m.pick(title, items)
		if p.importing {
			at = 1
		}
		m.list.note, m.list.back, m.list.selected = p.note, back, min(at, len(items)-1)
		m.versionToggle(releases, snapshots, func(m *model) { show(m, releases, snapshots) })
	}
	return func() tea.Msg {
		oldest := ""
		if p.importing {
			oldest = current
		}
		releases, snapshots, err := fetch.Versions(context.Background(), oldest)
		if p.fabric && err == nil {
			var games map[string]bool
			games, err = fetch.FabricGames(context.Background())
			not := func(id string) bool { return !games[id] }
			releases, snapshots = slices.DeleteFunc(releases, not), slices.DeleteFunc(snapshots, not)
		}
		return releasesMsg{releases, snapshots, err, show}
	}
}

func (m *model) showReleases(r releasesMsg) {
	switch {
	case m.screen != pick || !m.list.loading: // moved on while it was loading
	case r.err != nil:
		m.list.note = "Couldn't look up versions: " + r.err.Error()
	default:
		r.show(m, r.releases, r.snapshots)
	}
}

func (m *model) versionList(name string, items []item, note string) {
	m.pick("Minecraft version for "+name, items)
	m.list.note = note
	m.list.back = func(m *model) { m.settings(name) }
}

func (m *model) showVersions(v versionsMsg) {
	if m.screen != pick || !m.list.loading {
		return // moved on while the list was loading
	}
	if v.err != nil {
		m.versionList(v.world, nil, "Couldn't look up versions: "+v.err.Error())
		return
	}
	if len(v.releases)+len(v.snapshots) == 0 {
		m.versionList(v.world, nil, v.world+" is on "+v.current+", the newest version. A world that has been played can't go back to an older one.")
		return
	}
	m.listNewer(v)
}

func (m *model) listNewer(v versionsMsg) {
	var items []item
	add := func(heading string, ids []string) {
		for i, id := range ids {
			if i > 0 {
				heading = ""
			}
			items = append(items, item{label: id, heading: heading, run: func(m *model) tea.Cmd {
				m.confirm(fmt.Sprintf("Update %s to %s?", v.world, id), "It's backed up first. Afterwards, the only way back is that backup, and you'll need to play in "+id+".", func(m *model, _ string) tea.Cmd {
					m.send(sup.Request{Op: "update", World: v.world, Version: id})
					return nil
				}, nil)
				m.question.back = func(m *model) { m.settings(v.world) }
				return nil
			}})
		}
	}
	add("Releases", m.shown(v.releases, ""))
	add("Snapshots", m.shown(v.snapshots, ""))
	m.versionList(v.world, items, "Now on "+v.current+".")
	m.versionToggle(v.releases, v.snapshots, func(m *model) { m.listNewer(v) })
}

const recentVersions = 8

// shown cuts a section to its newest versions unless the full list is on. The
// current version always stays in, however old it is.
func (m *model) shown(ids []string, current string) []string {
	if m.allVersions || len(ids) <= recentVersions {
		return ids
	}
	short := slices.Clone(ids[:recentVersions])
	if slices.Contains(ids[recentVersions:], current) {
		short = append(short, current)
	}
	return short
}

// versionToggle offers the switch when there is anything to hide.
func (m *model) versionToggle(releases, snapshots []string, redraw func(*model)) {
	if max(len(releases), len(snapshots)) <= recentVersions {
		return
	}
	m.list.toggleLabel = "show all"
	if m.allVersions {
		m.list.toggleLabel = fmt.Sprintf("newest %d only", recentVersions)
	}
	m.list.toggle = func(m *model) {
		m.allVersions = !m.allVersions
		redraw(m)
	}
}

func (m *model) export(name string) {
	hint := "This makes a copy. Changes in one don't reach the other."
	if w, _ := m.store.World(name); w.Fabric != "" {
		hint += " Only open it in a game with Fabric and the same mods, or it could lose what they added."
	}
	m.ask("Export to Singleplayer as", hint, m.store.ExportName(name), func(m *model, target string) tea.Cmd {
		m.send(sup.Request{Op: "export", World: name, Target: strings.TrimSpace(target)})
		return nil
	})
}
