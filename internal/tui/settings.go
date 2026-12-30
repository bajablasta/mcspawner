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

// form is where a settings screen reads and writes: a world on disk, or a
// draft of one that hasn't been created yet.
type form struct {
	get  func(key, fallback string) string
	set  func(m *model, key, value string)
	open func(m *model) // shows the screen again
}

func (f form) choice(label, title, key, fallback string, show func(string) string, values ...string) item {
	current := f.get(key, fallback)
	return item{label: label, detail: show(current), run: func(m *model) tea.Cmd {
		m.choose(f, title, key, current, values, show)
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
	return f.choice("Difficulty", "Difficulty", "difficulty", "easy", plain, "peaceful", "easy", "normal", "hard")
}

func (f form) gameMode(label, title string) item {
	return f.choice(label, title, "gamemode", "survival", plain, "survival", "creative", "adventure", "spectator")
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
		item{label: "Icon", detail: m.iconDetail(name), run: func(m *model) tea.Cmd { m.icon(name, w.Version); return nil }},
		item{label: "Automatic backup", detail: m.autoDetail(w), run: func(m *model) tea.Cmd { m.autoBackup(name); return nil }},
		item{label: "Minecraft version", detail: w.Version, run: func(m *model) tea.Cmd { return m.versions(name, w.Version) }},
		item{label: "All settings", run: func(m *model) tea.Cmd { m.allRow = 0; m.allSettings(name); return nil }},
		item{label: "Delete world", run: func(m *model) tea.Cmd { m.deleteWorld(name); return nil }})
	m.pick("Settings for "+name, items)
	m.list.reload = f.open
	m.list.row, m.list.selected = &m.settingsRow, m.settingsRow
}

// autoDetail says whether automatic backups are on, and how the last one went.
func (m *model) autoDetail(w store.World) string {
	last := m.store.Auto(w.Name)
	switch {
	case w.BackupFolder == "":
		return "off"
	case last.Error != "":
		return "failed"
	case last.Folder != w.BackupFolder || last.Time.IsZero():
		return "on, none yet"
	}
	return "last " + shortTime(last.Time)
}

// autoBackup has the settings for a world's automatic backups.
func (m *model) autoBackup(name string) {
	w, err := m.store.World(name)
	if err != nil {
		m.say(err.Error(), true)
		return
	}
	f := m.worldForm(name, func(m *model) { m.autoBackup(name) })
	folder, note := "none", "Choose a folder to turn these on, such as one that Google Drive, Proton Drive or iCloud syncs."
	if w.BackupFolder != "" {
		folder, note = "change", "Backed up to "+w.BackupFolder+" if the world has changed, and whenever you back up yourself. Restore one from Backups."
	}
	m.pick("Automatic backup of "+name, []item{
		{label: "Folder", detail: folder, run: func(m *model) tea.Cmd { m.autoFolder(name, w.BackupFolder); return nil }},
		f.choice("How often", "Back up at most", store.BackupHours, "", everyHours, "1", "3", "6", "12", "24"),
		f.choice("Keep", "Backups to keep in the folder", store.BackupKeep, "", newest, "1", "3", "5", "8", "10", "20"),
	})
	m.list.back = func(m *model) { m.settings(name) }
	m.list.reload = f.open
	m.list.note = note
}

func everyHours(n string) string {
	if n == "1" {
		return "every hour"
	}
	return "every " + n + " hours"
}

func newest(n string) string { return "newest " + n }

// autoFolder asks where a world's automatic backups should go.
func (m *model) autoFolder(name, current string) {
	m.ask("Automatic backup folder for "+name, "Paste the folder's full path, or leave it empty for no automatic backups.", current, func(m *model, typed string) tea.Cmd {
		m.autoBackup(name)
		m.send(sup.Request{Op: "set", World: name, Key: store.BackupFolder, Value: pastedPath(typed)})
		return nil
	})
	m.question.back = func(m *model) { m.autoBackup(name) }
}

// iconDetail says what a world's picture is.
func (m *model) iconDetail(name string) string {
	block, mob := m.store.IconBlock(name), m.store.IconMob(name)
	switch {
	case block != "" && mob != "":
		return plain(mob) + " on " + plain(block)
	case block != "":
		return plain(block)
	case m.store.HasEggIcon(name):
		return "egg"
	case m.store.IconImage(name) != nil:
		return "custom icon"
	case m.store.HasIcon(name):
		return "not a 64×64 PNG" // so Minecraft won't show it
	}
	return "none yet"
}

// icon offers the kinds of picture: an egg, a block with a mob on it, or one of
// the user's own. The second needs the pictures from a Minecraft installed here.
func (m *model) icon(name, version string) {
	egg := m.iconChoice(name, "Random egg", sup.Request{Op: "icon", World: name, Value: store.EggIcon})
	items := []item{egg}
	note := "A running world shows a new icon after a restart."
	if len(store.InstalledGames(version)) == 0 {
		note = "Mob and block needs Minecraft installed on this computer. " + note
	} else {
		items = append(items, item{label: "Mob and block", run: func(m *model) tea.Cmd { m.iconMobBlock(name, version); return nil }})
	}
	items = append(items, item{label: "Custom icon", run: func(m *model) tea.Cmd { m.iconFile(name, version); return nil }})
	current := -1
	switch {
	case m.store.HasEggIcon(name):
		current = 0
	case m.store.IconBlock(name) != "":
		if len(items) > 2 {
			current = 1
		}
	case m.store.HasIcon(name):
		current = len(items) - 1
	}
	m.pick("Icon for "+name, items)
	if current >= 0 {
		m.list.items[current].detail, m.list.selected = "current", current
	}
	m.list.back = func(m *model) { m.settings(name) }
	m.list.note = note
}

// iconFile asks which picture file to use.
func (m *model) iconFile(name, version string) {
	m.ask("Custom icon for "+name, "Paste the file's full path, or drag the file into this window. PNG, JPEG or GIF; the middle square is used.", "", func(m *model, typed string) tea.Cmd {
		path := pastedPath(typed)
		if path == "" {
			m.icon(name, version)
			return nil
		}
		m.settings(name)
		m.send(sup.Request{Op: "icon-file", World: name, Value: path})
		return nil
	})
	m.question.back = func(m *model) { m.icon(name, version) }
}

// pastedPath turns what was typed, pasted or dropped into a full path. The
// supervisor runs somewhere else, so a relative one would mean another file.
func pastedPath(typed string) string {
	p := strings.TrimSpace(typed)
	if len(p) > 1 && (p[0] == '"' || p[0] == '\'') && p[len(p)-1] == p[0] {
		p = p[1 : len(p)-1]
	}
	full := fullPath(p)
	// Dropping a file into a Mac or Linux terminal writes it as a shell would
	// need it. A name that exists as typed is taken as it is.
	if _, err := os.Stat(full); err != nil && filepath.Separator == '/' {
		full = fullPath(unshell(strings.TrimSpace(typed)))
	}
	return full
}

func fullPath(p string) string {
	if p == "" {
		return ""
	}
	if rest, ok := strings.CutPrefix(p, "~"); ok && (rest == "" || rest[0] == '/' || rest[0] == filepath.Separator) {
		if home, err := os.UserHomeDir(); err == nil {
			p = filepath.Join(home, rest)
		}
	}
	if abs, err := filepath.Abs(p); err == nil {
		p = abs
	}
	return p
}

// unshell undoes a shell's quotes and backslashes.
func unshell(word string) string {
	var out strings.Builder
	quote, escaped := rune(0), false
	for _, r := range word {
		switch {
		case escaped:
			out.WriteRune(r)
			escaped = false
		case r == '\\' && quote != '\'':
			escaped = true
		case r == quote:
			quote = 0
		case quote == 0 && (r == '\'' || r == '"'):
			quote = r
		default:
			out.WriteRune(r)
		}
	}
	return out.String()
}

func (m *model) iconMobBlock(name, version string) {
	back := func(m *model) { m.iconMobBlock(name, version) }
	part := func(v string) string {
		if v == "" {
			return "random"
		}
		return plain(v)
	}
	block, mob := m.store.IconBlock(name), m.store.IconMob(name)
	m.pick("Mob and block for "+name, []item{
		m.iconChoice(name, "Random", sup.Request{Op: "icon", World: name}),
		{label: "Block", detail: part(block), run: func(m *model) tea.Cmd {
			m.iconPick(name, "Icon block for "+name, "block", store.IconBlocks(), block, back,
				func(v string) sup.Request { return sup.Request{Op: "icon", World: name, Value: v} })
			return nil
		}},
		{label: "Mob", detail: part(mob), run: func(m *model) tea.Cmd {
			m.iconPick(name, "Icon mob for "+name, "mob", store.IconMobs(), mob, back,
				func(v string) sup.Request { return sup.Request{Op: "icon", World: name, Key: v} })
			return nil
		}},
	})
	m.list.back = func(m *model) { m.icon(name, version) }
	m.list.note = "A running world shows a new icon after a restart."
}

// iconChoice is a line that asks for a new picture and goes back to settings.
func (m *model) iconChoice(name, label string, r sup.Request) item {
	return item{label: label, run: func(m *model) tea.Cmd {
		m.settings(name)
		m.send(r)
		return nil
	}}
}

// iconPick lists what one half of a world's picture can be. Choosing one keeps
// the other half.
func (m *model) iconPick(name, title, kind string, values []string, current string, back func(*model), request func(string) sup.Request) {
	var items []item
	at := 0
	for _, v := range values {
		it := m.iconChoice(name, plain(v), request(v))
		if v == current {
			at, it.detail = len(items), "current"
		}
		items = append(items, it)
	}
	m.pick(title, items)
	m.list.selected = at
	m.list.back = back
	m.list.note = "Choosing a " + kind + " keeps the rest of the icon. A running world shows it after a restart."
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
			w, _ := m.store.World(name)
			switch key {
			case store.Memory:
				return fmt.Sprint(w.MemoryMB)
			case store.BackupHours:
				return fmt.Sprint(w.BackupHours)
			case store.BackupKeep:
				return fmt.Sprint(w.BackupKeep)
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
		title, hint = "Turn off account checks?", "Anyone who can reach this computer could then join using any name."
		if f.get("white-list", "") == "true" {
			hint = "The whitelist goes by account, so it will keep out everyone on it, you included. Without a whitelist, anyone who can reach this computer could join using any name."
		}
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
	back := func(m *model) { m.settings(name) }
	if _, err := store.ReadLevel(filepath.Join(m.store.WorldDir(name), "world")); errors.Is(err, os.ErrNotExist) {
		// There's no world data to damage yet, so offer everything.
		return m.pickVersion(versionPicker{world: name, current: current, note: "This world hasn't been started yet, so it can use any version.", back: back, picked: func(m *model, id string) {
			m.settings(name)
			if id != "" && id != current {
				m.send(sup.Request{Op: "update", World: name, Version: id})
			}
		}})
	}
	return m.look("Minecraft version for "+name, "Looking up versions...", back, func(ctx context.Context) (func(*model), error) {
		releases, snapshots, err := fetch.Versions(ctx, current)
		other := func(id string) bool { return id == current }
		releases, snapshots = slices.DeleteFunc(releases, other), slices.DeleteFunc(snapshots, other)
		return func(m *model) { m.listNewer(name, current, releases, snapshots) }, err
	})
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
	return m.look("Minecraft version for "+p.world, "Looking up versions...", p.back, func(ctx context.Context) (func(*model), error) {
		oldest := ""
		if p.importing {
			oldest = p.current
		}
		releases, snapshots, err := fetch.Versions(ctx, oldest)
		if p.fabric && err == nil {
			var games map[string]bool
			games, err = fetch.FabricGames(ctx)
			not := func(id string) bool { return !games[id] }
			releases, snapshots = slices.DeleteFunc(releases, not), slices.DeleteFunc(snapshots, not)
		}
		return func(m *model) { m.listVersions(p, releases, snapshots) }, err
	})
}

func (m *model) listVersions(p versionPicker, releases, snapshots []string) {
	title, mark := "Minecraft version for "+p.world, "current"
	if p.importing {
		mark = "last played"
	}
	items := []item{{label: "Type a version", run: func(m *model) tea.Cmd {
		m.ask(title, "A release or snapshot, such as 26.3 or 26.4-snapshot-6.", p.current, func(m *model, id string) tea.Cmd {
			p.picked(m, id)
			return nil
		})
		m.question.back = p.back
		return nil
	}}}
	at := 0
	add := func(heading string, ids []string) {
		for i, id := range ids {
			it := item{label: id, run: func(m *model) tea.Cmd { p.picked(m, id); return nil }}
			if i == 0 {
				it.heading = heading
			}
			if id == p.current {
				at, it.detail = len(items), mark
			}
			items = append(items, it)
		}
	}
	add("Releases", m.shown(releases, p.current))
	add("Snapshots", m.shown(snapshots, p.current))
	m.pick(title, items)
	if p.importing {
		at = 1
	}
	m.list.note, m.list.back, m.list.selected = p.note, p.back, min(at, len(items)-1)
	m.versionToggle(releases, snapshots, func(m *model) { m.listVersions(p, releases, snapshots) })
}

// listNewer offers the versions that a world that has been played can move to.
func (m *model) listNewer(name, current string, releases, snapshots []string) {
	var items []item
	add := func(heading string, ids []string) {
		for i, id := range ids {
			if i > 0 {
				heading = ""
			}
			items = append(items, item{label: id, heading: heading, run: func(m *model) tea.Cmd {
				m.confirm(fmt.Sprintf("Update %s to %s?", name, id), "It's backed up first. Afterwards, the only way back is that backup, and you'll need to play in "+id+".", func(m *model, _ string) tea.Cmd {
					m.send(sup.Request{Op: "update", World: name, Version: id})
					return nil
				}, nil)
				m.question.back = func(m *model) { m.settings(name) }
				return nil
			}})
		}
	}
	add("Releases", m.shown(releases, ""))
	add("Snapshots", m.shown(snapshots, ""))
	m.pick("Minecraft version for "+name, items)
	m.list.back = func(m *model) { m.settings(name) }
	m.list.note = "Now on " + current + "."
	if len(items) == 0 {
		m.list.note = name + " is on " + current + ", the newest version. A world that has been played can't go back to an older one."
	}
	m.versionToggle(releases, snapshots, func(m *model) { m.listNewer(name, current, releases, snapshots) })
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
