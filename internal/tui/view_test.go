package tui

import (
	"fmt"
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
	m := &model{store: store.Store{Root: t.TempDir()}, input: textinput.New(), view: viewport.New(), away: "100.64.123.123"}
	m.view.SoftWrap = true
	m.worlds = []store.World{{Name: "Shaolin", Version: "26.4.1"}, {Name: "A really quite long world name", Version: "26.4-snapshot-6"}}
	m.state = sup.State{Phase: sup.Running, World: "Shaolin", Version: "26.4.1", PID: 1, Players: []string{"Alice"}, StartedAt: time.Now().Add(-134 * time.Minute), MemoryBytes: 3 << 30}
	m.Update(tea.WindowSizeMsg{Width: 36, Height: 24})
	m.event(sup.Event{Log: []string{strings.Repeat("long log line ", 8)}})
	return m
}

// Every screen has to fit an iPhone-sized terminal without cutting off a key.
func TestFitsPhone(t *testing.T) {
	screens := map[string]struct {
		open func(m *model)
		want []string
	}{
		"home":   {func(m *model) {}, []string{"Running", "1 player", "localhost", "stop", "restart", "console", "backups", "settings", "export", "add world", "more", "quit"}},
		"switch": {func(m *model) { m.selected = 1; m.homeKey("enter") }, []string{"Switch from Shaolin?", "yes"}},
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
	msg := m.pickKey("enter")().(releasesMsg) // needs the network, like the app
	if msg.err != nil {
		t.Skip(msg.err)
	}
	msg.releases, msg.snapshots = []string{"26.4.1", "26.4", "26.3"}, []string{"26.5-snapshot-1", "26.4-rc-1"}
	m.showReleases(msg)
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
	msg := m.importAs(store.Save{Name: "S", Info: store.LevelInfo{Version: "26.3"}}, "S")().(releasesMsg)
	if msg.err != nil {
		t.Skip(msg.err)
	}
	m.showReleases(msg)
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
		m.state.Version = version
		if got := ansi.Strip(m.newerNote()); want == "" && got != "" || !strings.Contains(got, want) {
			t.Errorf("%s: %q", version, got)
		}
	}
	m.state.Version, m.catalog = "26.4.1", nil // offline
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
	msg := m.pickVersion(versionPicker{world: "Fresh", current: "r15", back: (*model).newWorldForm, picked: func(*model, string) {}})().(releasesMsg)
	msg.releases, msg.snapshots, msg.err = rel, snap, nil
	m.showReleases(msg)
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

	m.versionList("W", nil, "")
	m.list.loading = true
	m.showVersions(versionsMsg{world: "W", current: "x", releases: rel, snapshots: snap[:2]})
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
	m.state = sup.State{Phase: sup.Running, World: "Shaolin"}
	m.store.CreateWorld("Shaolin", "26.4.1")
	m.deleteWorld("Shaolin")
	if m.screen != pick || !m.bad {
		t.Fatal("offered to delete a running world")
	}
	m.state.Phase = sup.Stopped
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
