package tui

import (
	"errors"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"

	"mcspawner/internal/fetch"
	"mcspawner/internal/store"
)

func modded(t *testing.T) *model {
	m := phone(t)
	if err := m.store.CreateWorldWith(store.World{Name: "Mon", Version: "1.21.1", Fabric: "0.20.1"}, nil); err != nil {
		t.Fatal(err)
	}
	m.store.SaveMods("Mon", []store.Mod{
		{Project: "mon", Title: "Cobblemon", Number: "1.8.3F", Version: "v3", Client: fetch.Required, Needs: []string{"api"}},
		{Project: "api", Title: "Fabric API", Number: "0.116.19+1.21.1", Client: fetch.Optional, Auto: true},
		{Project: "map", Title: "A map with quite a long name", Number: "1.0", Off: true},
	})
	m.loadWorlds("Mon")
	return m
}

func modResults() fetch.Found {
	long := strings.Repeat("Adds a great many things to the game. ", 6)
	f := fetch.Found{Total: 90, Next: 50, Players: []fetch.ModInfo{{ID: "sodium", Title: "Sodium", Downloads: 5}}, Others: []fetch.OtherMod{{ModInfo: fetch.ModInfo{ID: "create", Title: "Create"}, Why: "not made for 1.21.1"}}}
	f.Mods = []fetch.ModInfo{{ID: "mon", Title: "Cobblemon", About: long, Downloads: 38e6, Server: fetch.Required}, {ID: "x", Title: "Unsaid", About: "Hm.", Downloads: 1200, Server: "unknown"}}
	for range 40 {
		f.Mods = append(f.Mods, fetch.ModInfo{ID: "y", Title: "Some other mod with a long name", About: long, Server: fetch.Optional})
	}
	return f
}

func TestModScreensFitPhone(t *testing.T) {
	plan := fetch.Plan{Info: fetch.ModInfo{Title: "Waystones", About: strings.Repeat("Teleport back to activated waystones. ", 3)}, Mod: store.Mod{Project: "way", Number: "21.1.0", Size: 5 << 20, Client: fetch.Required}, Extra: []store.Mod{{Title: "Balm"}}}
	results := func(m *model, row int) {
		m.search = modSearch{world: "Mon", query: "mon", found: modResults(), row: row}
		m.foundMods()
	}
	for name, sc := range map[string]struct {
		open func(m *model)
		want []string
	}{
		"home":    {func(m *model) {}, []string{"1.21.1 Fabric", "m mods"}},
		"mods":    {func(m *model) { m.homeKey("m"); m.pickKey("down"); m.pickKey("down"); m.pickKey("down") }, []string{"Search for mods", "Cobblemon", "1.8.3F", "off", "Needed by those mods", "Fabric API", "Players need this mod too"}},
		"mod":     {func(m *model) { m.mod("Mon", "mon") }, []string{"Turn off", "Change version", "Remove"}},
		"results": {func(m *model) { results(m, 0) }, []string{"Cobblemon", "added", "Unsaid", "1K", "Adds a great many", "…"}},
		"unsaid":  {func(m *model) { results(m, 1) }, []string{"May not work on a server"}},
		"more":    {func(m *model) { results(m, 42) }, []string{"Show more", "40 left"}},
		"players": {func(m *model) { results(m, 43) }, []string{"Only for players' own", "Sodium", "does nothing on a"}},
		"others":  {func(m *model) { results(m, 44) }, []string{"Not for Fabric 1.21.1", "Create", "not made for 1.21.1"}},
		"plan":    {func(m *model) { m.plannedMod("Mon", plan, nil, (*model).foundMods) }, []string{"Add 21.1.0", "5 MB", "Choose another version", "Balm", "Players need this", "Mods can do anything"}},
	} {
		m := modded(t)
		m.Update(tea.WindowSizeMsg{Width: 36, Height: 28})
		sc.open(m)
		out := ansi.Strip(m.View().Content)
		t.Logf("%s\n%s", name, out)
		lines := strings.Split(out, "\n")
		if len(lines) > 28 {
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

func TestModsNeedFabric(t *testing.T) {
	m := phone(t)
	m.store.CreateWorld("Shaolin", "26.4.1")
	m.homeKey("m")
	if m.screen != home || !strings.Contains(m.notice, "vanilla") {
		t.Errorf("%d, %q", m.screen, m.notice)
	}
}

// What was asked for has to be explained at the top, not only below the rest.
func TestExactMatchExplained(t *testing.T) {
	m := modded(t)
	for query, want := range map[string]string{"sodium": "Sodium by  can't be added here", "create": "not made for 1.21.1", "cobblemon": ""} {
		m.search = modSearch{world: "Mon", query: query, found: modResults()}
		m.foundMods()
		if !strings.Contains(m.list.note, want) || want == "" && m.list.note != "" {
			t.Errorf("%s: %q", query, m.list.note)
		}
	}
}

// Moving on while something loads mustn't pull the person back.
func TestLateLookup(t *testing.T) {
	m := modded(t)
	first, second := func(m *model) { m.pick("first", nil) }, func(m *model) { m.pick("second", nil) }
	m.look("", "", (*model).goHome, nil)
	old := m.lookup
	m.look("", "", (*model).goHome, nil)
	m.Update(lookupMsg{id: old, show: first})
	if !m.list.loading {
		t.Fatal("showed an answer to an earlier question")
	}
	m.Update(lookupMsg{id: m.lookup, show: second})
	if m.list.title != "second" {
		t.Fatal(m.list.title)
	}
	m.look("", "", (*model).goHome, nil)
	m.pickKey("esc")
	m.Update(lookupMsg{id: m.lookup, show: first})
	if m.screen != home {
		t.Fatal("came back by itself")
	}
	m.look("", "", (*model).goHome, nil)
	m.Update(lookupMsg{id: m.lookup, err: errors.New("no internet")})
	if out := ansi.Strip(m.View().Content); !strings.Contains(out, "no internet") {
		t.Fatal(out)
	}
}

// The form for a new world waits for the newest version, but not for somebody
// who has gone elsewhere since.
func TestNewWorldDoesntPopUp(t *testing.T) {
	m := modded(t)
	m.newWorld()
	if m.question.yes(m, "Fresh"); m.screen != pick || !m.list.loading {
		t.Fatal("doesn't show that it's looking")
	}
	id := m.lookup
	m.pickKey("esc")
	m.homeKey("c")
	m.Update(lookupMsg{id: id, show: func(m *model) { m.startDraft("Fresh", "26.4.1") }})
	if m.screen != console {
		t.Fatal("left the console by itself")
	}
}

// An answer can arrive just after the hourly recheck has forgotten the rest.
func TestLateNewerPack(t *testing.T) {
	m := modded(t)
	m.update(recheckPacksMsg{})
	key := packKey{"pack", "1", "1.21.1"}
	m.update(newerMsg{key: fetch.ModVersion{ID: "2"}})
	if m.newer[key].ID != "2" {
		t.Fatal(m.newer)
	}
}

func TestRemoveMod(t *testing.T) {
	m := modded(t)
	m.mod("Mon", "api")
	m.pickKey("down")
	m.pickKey("down")
	m.pickKey("enter")
	if m.screen != confirm || !strings.Contains(m.question.hint, "Needed by Cobblemon") || !strings.Contains(m.question.hint, "blocks and items") {
		t.Fatalf("%d, %q", m.screen, m.question.hint)
	}
	m.key(tea.KeyPressMsg{Code: 'n', Text: "n"})
	if m.screen != pick || m.list.title != "Mods for Mon" {
		t.Fatal(m.list.title)
	}
}
