package tui

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"charm.land/bubbles/v2/textinput"
	"charm.land/bubbles/v2/viewport"
	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"

	"mcspawner/internal/fetch"
	"mcspawner/internal/store"
	sup "mcspawner/internal/supervisor"
)

func phone(t *testing.T) *model {
	m := &model{store: store.Store{Root: t.TempDir()}, newer: newerMsg{}, input: textinput.New(), view: viewport.New(), away: away{ip: "100.64.123.123"}}
	m.view.SoftWrap = true
	m.worlds = []store.World{{Name: "Shaolin", Version: "26.4.1"}, {Name: "A really quite long world name", Version: "26.4-snapshot-6"}}
	m.event(sup.Event{Protocol: 1})
	m.states["shaolin"] = sup.State{Phase: sup.Running, World: "Shaolin", Version: "26.4.1", Port: 25565, PID: 1, Players: []string{"Alice"}, StartedAt: time.Now().Add(-134 * time.Minute), MemoryBytes: 3 << 30}
	m.Update(tea.WindowSizeMsg{Width: 36, Height: 24})
	m.event(sup.Event{Ready: true})
	m.event(sup.Event{World: "Shaolin", Log: []string{strings.Repeat("long log line ", 8)}})
	return m
}

// Every screen has to fit an iPhone-sized terminal without cutting off a key.
func TestFitsPhone(t *testing.T) {
	screens := map[string]struct {
		open func(m *model)
		want []string
	}{
		"home":          {func(m *model) {}, []string{"Running", "1 player", "localhost", "stop", "restart", "console", "backups", "settings", "export", "add world", "more", "quit"}},
		"stopped world": {func(m *model) { m.homeKey("j") }, []string{"Stopped", "localhost", "start", "running · 1 player", "26.4-snapshot-6"}},
		"shared port": {func(m *model) {
			for _, w := range m.worlds {
				m.store.CreateWorld(w.Name, w.Version)
				os.WriteFile(filepath.Join(m.store.WorldDir(w.Name), "server.properties"), nil, 0o644)
			}
			m.sharedPort()
		}, []string{"Which world keeps", "A really", "Shaolin", "running", "new ports"}},
		"automatic backup": {func(m *model) {
			m.store.CreateWorld("Shaolin", "26.4.1")
			m.store.Set("Shaolin", store.BackupFolder, t.TempDir())
			m.autoBackup("Shaolin")
		}, []string{"Folder", "How often", "every 3 hours", "newest 1", "back"}},
		"settings": {func(m *model) {
			m.store.CreateWorld("Shaolin", "26.4.1")
			m.homeKey("e")
		}, []string{"Settings for Shaolin", "Default game mode", "survival", "Whitelist", "Memory", "All settings"}},
		"new world": {func(m *model) { m.startDraft("Fresh", "26.4.1") }, []string{"New world: Fresh", "Game mode", "Hardcore", "Seed", "random", "World type", "Memory", "Create world"}},
		"whitelist": {func(m *model) {
			m.store.CreateWorld("Shaolin", "26.4.1")
			m.cfg.Owner = store.Player{UUID: "1", Name: "Me"}
			m.store.Allow("Shaolin", m.cfg.Owner, store.Player{UUID: "2", Name: "Sixteen_letters_"})
			m.players("Shaolin")
		}, []string{"Only allow listed", "Add a player", "Allowed players", "Me", "you", "Sixteen_letters_"}},
		"backups": {func(m *model) { m.homeKey("b") }, []string{"Backups of Shaolin", "Back up now", "choose", "back"}},
		"more":    {func(m *model) { m.homeKey("?") }, []string{"change username", "force stop", "back"}},
		"console": {func(m *model) { m.homeKey("c") }, []string{"long log line", "send", "scroll", "back"}},
		"confirm": {func(m *model) { m.homeKey("s") }, []string{"Stop Shaolin?", "1 player online: Alice", "yes", "no"}},
		"ask":     {func(m *model) { m.askOwner() }, []string{"username", "cancel"}},
	}
	for name, sc := range screens {
		m := phone(t)
		sc.open(m)
		out := ansi.Strip(m.View().Content)
		t.Logf("%s\n%s", name, out)
		lines := strings.Split(out, "\n")
		if len(lines) > 24 {
			t.Errorf("%s: %d lines", name, len(lines))
		}
		for _, l := range lines {
			if lipgloss.Width(l) > 36 {
				t.Errorf("%s: too wide: %q", name, l)
			}
		}
		for _, w := range sc.want {
			if !strings.Contains(out, w) {
				t.Errorf("%s: missing %q", name, w)
			}
		}
	}
}

// Changing a setting, or backing out, returns to the row it came from.
func TestSettingsKeepsRow(t *testing.T) {
	m := phone(t)
	m.store.CreateWorld("Shaolin", "26.4.1")
	m.homeKey("e")
	for range 4 {
		m.pickKey("down")
	}
	m.pickKey("enter") // the whitelist screen
	m.pickKey("enter") // its on/off row
	if m.screen != confirm || m.question.title != "Turn off the whitelist?" {
		t.Fatalf("screen %d, %q", m.screen, m.question.title)
	}
	m.key(tea.KeyPressMsg{Code: 'n', Text: "n"})
	if m.screen != pick || m.list.title != "Whitelist for Shaolin" {
		t.Fatalf("screen %d, %q", m.screen, m.list.title)
	}
	m.pickKey("esc")
	if m.screen != pick || m.list.selected != 4 {
		t.Fatalf("screen %d, row %d", m.screen, m.list.selected)
	}
	if m.store.Property("Shaolin", "white-list", "") != "true" {
		t.Fatal("whitelist changed")
	}
}

func TestAddWorldSections(t *testing.T) {
	m := phone(t)
	old := time.Date(2024, 3, 9, 0, 0, 0, 0, time.Local)
	m.addWorldFrom([]store.Save{
		{Name: "New World", Info: store.LevelInfo{Version: "26.4-snapshot-6"}, Modified: time.Now()},
		{Name: "Shaolin", Info: store.LevelInfo{Version: "26.3"}, Modified: old},
	})
	out := ansi.Strip(m.View().Content)
	t.Log("\n" + out)
	for _, w := range []string{"Create a new world", "Import a world", "Shaolin", "26.3", "Mar 9 2024"} {
		if !strings.Contains(out, w) {
			t.Errorf("missing %q", w)
		}
	}
	m.addWorldFrom(nil)
	if out := ansi.Strip(m.View().Content); strings.Contains(out, "Import a world") || !strings.Contains(out, "No singleplayer worlds") {
		t.Error(out)
	}
}

func TestDraftBecomesWorld(t *testing.T) {
	m := phone(t)
	m.startDraft("Fresh", "26.4.1")
	m.setDraft("level-type", "minecraft:flat")
	m.setDraft("level-seed", "hello world")
	m.setDraft("hardcore", "true")
	m.setDraft("max-players", "0") // refused
	m.setDraft(store.Memory, "6144")
	d := m.draft
	if d.props["max-players"] != "" {
		t.Fatal("bad value accepted")
	}
	if err := m.store.CreateWorldWith(store.World{Name: d.name, Version: d.version, MemoryMB: 6144}, d.props); err != nil {
		t.Fatal(err)
	}
	for k, want := range map[string]string{"level-type": "minecraft:flat", "level-seed": "hello world", "hardcore": "true", "white-list": "true", "motd": "Fresh"} {
		if got := m.store.Property("Fresh", k, ""); got != want {
			t.Errorf("%s = %q", k, got)
		}
	}
	if w, _ := m.store.World("Fresh"); w.MemoryMB != 6144 {
		t.Errorf("%+v", w)
	}
}

func TestWorldRowsOnPhone(t *testing.T) {
	m := phone(t)
	m.worlds = []store.World{
		{Name: "New World", Version: "26.4.1", LastPlayed: time.Date(time.Now().Year(), 10, 27, 23, 12, 0, 0, time.Local)},
		{Name: "Shaolin", Version: "26.4.1"},
		{Name: "Untouched", Version: "26.4.1"},
	}
	out := ansi.Strip(m.worldRows())
	t.Log("\n" + out)
	for _, w := range []string{"New World", "Oct 27 11:12 PM", "running", "not played"} {
		if !strings.Contains(out, w) {
			t.Errorf("missing %q", w)
		}
	}
	for _, l := range strings.Split(out, "\n") {
		if lipgloss.Width(l) > 34 {
			t.Errorf("too wide: %q", l)
		}
	}
}

func TestDraftVersionList(t *testing.T) {
	m := phone(t)
	m.startDraft("Fresh", "26.4.1")
	m.setDraft("level-seed", "7")
	m.pickKey("down")                       // past the type
	msg := m.pickKey("enter")().(lookupMsg) // needs the network, like the app
	if msg.err != nil {
		t.Skip(msg.err)
	}
	m.looked(msg)
	if m.list.items[m.list.selected].label != "26.4.1" {
		t.Fatalf("starts on %q", m.list.items[m.list.selected].label)
	}
	p := versionPicker{world: "Fresh", current: "26.4.1", back: (*model).newWorldForm, picked: func(m *model, id string) { m.setDraft(draftVersion, id) }}
	m.listVersions(p, []string{"26.4.1", "26.4", "26.3"}, []string{"26.5-snapshot-1", "26.4-rc-1"})
	if m.list.items[m.list.selected].label != "26.4.1" {
		t.Fatalf("starts on %q", m.list.items[m.list.selected].label)
	}
	out := ansi.Strip(m.View().Content)
	if !strings.Contains(out, "Releases") || !strings.Contains(out, "Snapshots") || !strings.Contains(out, "next section") {
		t.Fatal(out)
	}
	m.pickKey("tab")
	if got := m.list.items[m.list.selected].label; got != "26.5-snapshot-1" {
		t.Fatalf("tab went to %q", got)
	}
	m.pickKey("tab")
	m.pickKey("down")
	m.pickKey("down")
	m.pickKey("enter")
	if m.draft.version != "26.3" || m.draft.props["level-seed"] != "7" || m.list.title != "New world: Fresh" {
		t.Fatalf("%+v, %q", m.draft, m.list.title)
	}
}

func TestImportVersionList(t *testing.T) {
	m := phone(t)
	msg := m.importAs(store.Save{Name: "S", Info: store.LevelInfo{Version: "26.3"}}, "S")().(lookupMsg)
	if msg.err != nil {
		t.Skip(msg.err)
	}
	m.looked(msg)
	items := m.list.items
	var played []string
	for _, it := range items {
		if it.detail == "last played" {
			played = append(played, it.label)
		}
		if it.label == "26.2" || it.label == "26.3-rc-1" {
			t.Errorf("offered %s, which is older", it.label)
		}
	}
	if len(played) != 1 || played[0] != "26.3" {
		t.Fatal(played)
	}
	if m.list.selected != 1 || len(items) < 3 {
		t.Fatalf("starts at %d of %d", m.list.selected, len(items))
	}
}

func TestNewerNote(t *testing.T) {
	m := phone(t)
	m.catalog = fetch.Catalog{{ID: "26.6-snapshot-1"}, {ID: "26.5", Release: true}, {ID: "26.5-rc-1"}, {ID: "26.4.1", Release: true}}
	for version, want := range map[string]string{"26.4.1": "26.5 is available", "26.5-rc-1": "26.5 is available", "26.5": "", "26.6-snapshot-1": "", "unknown": ""} {
		m.states["shaolin"] = sup.State{Phase: sup.Running, World: "Shaolin", Version: version}
		if got := ansi.Strip(m.newerNote()); want == "" && got != "" || !strings.Contains(got, want) {
			t.Errorf("%s: %q", version, got)
		}
	}
	m.catalog = nil // offline
	if m.newerNote() != "" {
		t.Error("note without a catalog")
	}
}

func TestVersionToggle(t *testing.T) {
	m := phone(t)
	var rel, snap []string
	for i := range 20 {
		rel, snap = append(rel, fmt.Sprintf("r%d", i)), append(snap, fmt.Sprintf("s%d", i))
	}
	count := func() int { return len(m.list.items) }
	m.startDraft("Fresh", "r15")
	m.listVersions(versionPicker{world: "Fresh", current: "r15", back: (*model).newWorldForm, picked: func(*model, string) {}}, rel, snap)
	if count() != 1+8+1+8 || m.list.items[m.list.selected].label != "r15" {
		t.Fatalf("%d rows, on %s", count(), m.list.items[m.list.selected].label)
	}
	m.pickKey("a")
	if count() != 41 || m.list.items[m.list.selected].label != "r15" {
		t.Fatalf("%d rows, on %s", count(), m.list.items[m.list.selected].label)
	}
	m.pickKey("a")
	if count() != 18 || !strings.Contains(ansi.Strip(m.View().Content), "show all") {
		t.Fatalf("%d rows", count())
	}

	m.listNewer("W", "x", rel, snap[:2])
	if count() != 10 {
		t.Fatalf("%d rows", count())
	}
	m.pickKey("a")
	if count() != 22 {
		t.Fatalf("%d rows", count())
	}
}

func TestDeleteNeedsTheName(t *testing.T) {
	m := phone(t)
	m.store.CreateWorld("Shaolin", "26.4.1")
	m.deleteWorld("Shaolin")
	if m.screen != pick || !m.bad {
		t.Fatal("offered to delete a running world")
	}
	m.event(sup.Event{State: &sup.State{Phase: sup.Stopped, World: "Shaolin"}})
	m.deleteWorld("Shaolin")
	m.input.SetValue("Shaolim")
	m.key(tea.KeyPressMsg{Code: tea.KeyEnter})
	if m.screen != pick || !strings.Contains(m.notice, "nothing was deleted") {
		t.Fatalf("screen %d, %q", m.screen, m.notice)
	}
}

// Settings with a fixed set of values are picked from a list, never typed.
func TestAllSettingsOffersChoices(t *testing.T) {
	m := phone(t)
	m.store.CreateWorldWith(store.World{Name: "W", Version: "26.4.1", MemoryMB: 2048}, map[string]string{"online-mode": "true", "white-list": "true", "hardcore": "false", "difficulty": "easy", "motd": "hi"})
	open := func(key string) {
		t.Helper()
		m.allSettings("W")
		for i, it := range m.list.items {
			if it.label == key {
				m.list.selected = i
				m.pickKey("enter")
				return
			}
		}
		t.Fatalf("no %s", key)
	}
	labels := func() (out []string) {
		for _, it := range m.list.items {
			out = append(out, it.label)
		}
		return out
	}
	open("hardcore")
	if got := fmt.Sprint(labels()); m.screen != pick || got != "[true false]" || m.list.selected != 1 {
		t.Fatalf("screen %d, %s, on row %d", m.screen, got, m.list.selected)
	}
	open("difficulty")
	if got := fmt.Sprint(labels()); m.screen != pick || got != "[peaceful easy normal hard]" {
		t.Fatalf("screen %d, %s", m.screen, got)
	}
	open("motd")
	if m.screen != ask {
		t.Fatal("free text can't be typed")
	}
	for _, key := range []string{"online-mode", "white-list"} {
		open(key)
		m.pickKey("down")
		m.pickKey("enter")
		if m.screen != confirm {
			t.Errorf("turned off %s without asking", key)
		}
	}
}

// With several worlds running, keys and the console belong to the selected one.
func TestSeveralRunning(t *testing.T) {
	m := phone(t)
	m.worlds = nil
	for _, w := range []string{"Shaolin", "Skyblock", "Third"} {
		if err := m.store.CreateWorld(w, "26.4.1"); err != nil {
			t.Fatal(err)
		}
	}
	m.loadWorlds("Shaolin")
	m.event(sup.Event{State: &sup.State{Phase: sup.Running, World: "Skyblock", Version: "26.4.1", Port: 25566, Players: []string{"Bob", "Cy"}, StartedAt: time.Now()}})
	m.event(sup.Event{World: "Skyblock", Log: []string{"hello from skyblock"}})
	if m.current() != "Shaolin" {
		t.Fatal("another world starting moved the selection")
	}
	show := func() string { return ansi.Strip(m.View().Content) }
	m.homeKey("j")
	out := show()
	t.Log("\n" + out)
	for _, w := range []string{"localhost:25566", "100.64.123.123:25566", "running · 2 players", "running · 1 player", "not played"} {
		if !strings.Contains(out, w) {
			t.Errorf("missing %q", w)
		}
	}
	m.homeKey("c")
	if out := show(); !strings.Contains(out, "hello from skyblock") || strings.Contains(out, "long log line") {
		t.Error("wrong console:\n" + out)
	}
	m.event(sup.Event{World: "Shaolin", Log: []string{"not for you"}})
	if strings.Contains(show(), "not for you") {
		t.Error("consoles got mixed up")
	}
	m.key(tea.KeyPressMsg{Code: tea.KeyEscape})
	m.homeKey("s")
	if m.question.title != "Stop Skyblock?" {
		t.Errorf("asked %q", m.question.title)
	}
	m.key(tea.KeyPressMsg{Code: 'n', Text: "n"})

	// A changed port only counts after a restart, so keep showing the real one.
	m.store.Set("Skyblock", "server-port", "30000")
	if !strings.Contains(show(), "localhost:25566") {
		t.Error("shows an address that doesn't work yet")
	}
	m.settings("Skyblock")
	i := slices.IndexFunc(m.list.items, func(it item) bool { return it.label == "Port" })
	if i < 0 || m.list.items[i].detail != "30000" {
		t.Fatal("no port in settings")
	}
	m.apply(m.worldForm("Skyblock", func(*model) {}), "server-port", "30001")
	if m.screen != confirm {
		t.Error("changed the port without asking")
	}
}

// The question about shared ports waits for the home screen instead of getting
// lost, and comes back if there's another port to sort out.
func TestSharedPortIsAsked(t *testing.T) {
	m := phone(t)
	for name, port := range map[string]string{"A": "25565", "B": "25565", "C": "25570", "D": "25570"} {
		m.store.CreateWorld(name, "26.4.1")
		os.WriteFile(filepath.Join(m.store.WorldDir(name), "server.properties"), []byte("server-port="+port+"\n"), 0o644)
	}
	m.askOwner()
	m.Update(tickMsg{})
	if m.screen != ask {
		t.Fatal("interrupted another question")
	}
	m.Update(tea.KeyPressMsg{Code: tea.KeyEscape})
	if m.screen != pick || m.list.title != "Which world keeps port 25565?" {
		t.Fatalf("%d %q", m.screen, m.list.title)
	}
	m.store.SeparatePorts("A")
	m.goHome()
	m.separate = 7
	m.Update(eventMsg{event: sup.Event{Reply: 7, Message: "done"}})
	if m.screen != pick || m.list.title != "Which world keeps port 25570?" {
		t.Fatalf("%d %q", m.screen, m.list.title)
	}
	m.Update(tea.KeyPressMsg{Code: tea.KeyEscape})
	m.Update(tickMsg{})
	if m.screen != home {
		t.Fatal("keeps asking after esc")
	}
}

func TestReconnecting(t *testing.T) {
	m := phone(t)
	m.event(sup.Event{Protocol: 1})
	if out := ansi.Strip(m.View().Content); strings.Contains(out, "Stopped") || !strings.Contains(out, "Connecting") {
		t.Fatal(out)
	}
}

// Something finishing elsewhere mustn't change which console is open.
func TestConsoleStaysOnItsWorld(t *testing.T) {
	m := phone(t)
	m.store.CreateWorld("Shaolin", "26.4.1")
	m.store.CreateWorld("New", "26.4.1")
	m.loadWorlds("Shaolin")
	m.homeKey("c")
	m.selectNext = "New"
	m.event(sup.Event{State: &sup.State{Phase: sup.Stopped, World: "New", Task: "Importing New"}})
	m.event(sup.Event{State: &sup.State{Phase: sup.Stopped, World: "New"}})
	m.event(sup.Event{State: &sup.State{Phase: sup.Stopped, World: "Shaolin", Error: "it crashed"}})
	if out := ansi.Strip(m.View().Content); m.current() != "Shaolin" || !strings.Contains(out, "it crashed") {
		t.Fatalf("on %s:\n%s", m.current(), out)
	}
}

func TestFailedCreateKeepsDraft(t *testing.T) {
	m := phone(t)
	m.startDraft("Fresh", "26.4.1")
	m.setDraft("level-seed", "7")
	m.create() // not connected
	if m.screen != pick || m.list.title != "New world: Fresh" || m.notice == "" {
		t.Fatalf("%d %q %q", m.screen, m.list.title, m.notice)
	}
	m.goHome()
	m.creating, m.busy = 3, true
	m.event(sup.Event{Reply: 3, Error: "no internet"})
	if m.busy || m.screen != pick || m.draft.props["level-seed"] != "7" || m.notice != "no internet" {
		t.Fatalf("%v %d %q", m.busy, m.screen, m.notice)
	}
}

func TestStoppedConsoleSendsNothing(t *testing.T) {
	m := phone(t)
	m.homeKey("j")
	m.homeKey("c")
	m.input.SetValue("stop")
	m.key(tea.KeyPressMsg{Code: tea.KeyEnter})
	if !m.bad || !strings.Contains(m.notice, "isn't running") || m.input.Value() != "stop" {
		t.Fatalf("%q", m.notice)
	}
}

func TestBadPortIsRefusedAtOnce(t *testing.T) {
	m := phone(t)
	m.store.CreateWorld("Shaolin", "26.4.1")
	m.apply(m.worldForm("Shaolin", func(*model) {}), "server-port", "")
	if m.screen == confirm || !m.bad {
		t.Fatal("asked to confirm an empty port")
	}
}

func TestDamagedWorldStaysListed(t *testing.T) {
	m := phone(t) // its worlds aren't on disk
	m.loadWorlds("")
	if m.current() != "Shaolin" {
		t.Fatal("can't select a running world to stop it")
	}
}

// Another window or a command may change a stopped world's port.
func TestPortChangedElsewhere(t *testing.T) {
	m := phone(t)
	m.store.CreateWorld("A", "26.4.1")
	m.states = map[string]sup.State{}
	m.loadWorlds("A")
	m.store.Set("A", "server-port", "25580")
	m.event(sup.Event{Reload: true})
	if out := ansi.Strip(m.View().Content); !strings.Contains(out, "localhost:25580") {
		t.Fatal(out)
	}
}

// A world that can't be read still has backups to go back to.
func TestDamagedWorld(t *testing.T) {
	m := phone(t)
	m.store.CreateWorld("Broken", "26.4.1")
	os.WriteFile(filepath.Join(m.store.WorldDir("Broken"), "mcsm.json"), []byte("{"), 0o644)
	m.states = map[string]sup.State{}
	m.loadWorlds("Broken")
	if out := ansi.Strip(m.View().Content); m.current() != "Broken" || !strings.Contains(out, "damaged") {
		t.Fatal(out)
	}
	if m.homeKey("e"); !strings.Contains(m.notice, "restore one of its backups") {
		t.Error(m.notice)
	}
	if m.homeKey("b"); m.list.title != "Backups of Broken" {
		t.Error(m.list.title)
	}
}

func TestNotSavingIsShown(t *testing.T) {
	m := phone(t)
	st := m.states["shaolin"]
	st.Reattached, st.NotSaving = true, true
	m.states["shaolin"] = st
	if out := ansi.Strip(m.View().Content); !strings.Contains(out, "isn't saving") {
		t.Fatal(out)
	}
}

func TestAccountChecksWarning(t *testing.T) {
	m := phone(t)
	m.store.CreateWorld("Shaolin", "26.4.1")
	m.apply(m.worldForm("Shaolin", (*model).goHome), "online-mode", "false")
	if m.screen != confirm || !strings.Contains(m.question.hint, "you included") {
		t.Fatal(m.question.hint)
	}
}

func TestNewOwnerIsExplained(t *testing.T) {
	m := phone(t)
	m.cfg.Owner = store.Player{UUID: "1", Name: "Typo"}
	m.update(ownerMsg{store.Player{UUID: "2", Name: "Me"}})
	if !strings.Contains(m.notice, "instead of Typo") {
		t.Fatal(m.notice)
	}
}

// The backups here can be used while the automatic ones are looked for.
func TestBackupsShowsAutomaticOnesLater(t *testing.T) {
	m := phone(t)
	m.store.CreateWorld("Shaolin", "26.4.1")
	if _, err := m.store.Backup("Shaolin", store.Manual, func(int) {}, nil); err != nil {
		t.Fatal(err)
	}
	folder := t.TempDir()
	os.WriteFile(filepath.Join(m.store.Root, "auto.json"), []byte(fmt.Sprintf(`{"shaolin": {"folder": %q, "dirs": {%q: %q}}}`, folder, folder, folder)), 0o644)
	os.WriteFile(filepath.Join(folder, "2026-01-01_00-00-00_auto.zip"), nil, 0o644)
	found := m.backups()
	if len(m.list.items) != 2 {
		t.Fatalf("%d rows at first", len(m.list.items))
	}
	m.list.selected = 1
	m.Update(found())
	if len(m.list.items) != 3 || m.list.selected != 1 || !strings.Contains(m.list.items[2].detail, "automatic") {
		t.Errorf("%+v, on %d", m.list.items, m.list.selected)
	}
}
