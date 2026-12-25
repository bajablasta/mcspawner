package tui

import (
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"

	"mcspawner/internal/fetch"
	"mcspawner/internal/store"
	sup "mcspawner/internal/supervisor"
)

func TestPackScreensFitPhone(t *testing.T) {
	const title = "Cobblemon Official Modpack [Fabric]"
	v := func(n string) fetch.ModVersion {
		return fetch.ModVersion{ID: "id" + n, Number: n, Type: "release", GameVersions: []string{"1.21", "1.21.1"}}
	}
	plan := fetch.PackPlan{Info: fetch.ModInfo{ID: "pack", Title: title, About: "The official modpack of the Cobblemon mod, for Fabric!"}, Version: v("1.8.4"), Versions: []fetch.ModVersion{v("1.8.4"), v("1.8.3")}}
	found := fetch.Found{Mods: []fetch.ModInfo{{ID: "pack", Title: title, Downloads: 11e6, Server: fetch.Required}}, Players: []fetch.ModInfo{{Title: "Fabulously Optimized"}}, Others: []fetch.OtherMod{{ModInfo: fetch.ModInfo{Title: "Forge pack"}, Why: "not made for Fabric"}}}
	add := func(m *model) {
		mods := m.worldMods("Mon")
		m.store.SaveMods("Mon", append(mods, store.Mod{Project: "emi", Title: "EMI", Number: "1.1", Pack: &store.Pack{Project: "pack", Title: title, Version: "id1.8.3", Number: "1.8.3"}}))
	}
	newer := func(m *model) {
		add(m)
		m.loadWorlds("Mon")
		m.findNewer()
		m.Update(newerMsg{{"pack", "id1.8.3", "1.21.1"}: v("1.8.4")})
	}
	results := func(m *model, world string) {
		m.search = modSearch{world: world, query: "cobblemon", packs: true, found: found}
		m.foundMods()
	}
	for name, sc := range map[string]struct {
		open func(m *model)
		want []string
	}{
		"add world": {func(m *model) { m.addWorldFrom(nil) }, []string{"Create one from a modpack"}},
		"in mods": {func(m *model) {
			m.search = modSearch{world: "Mon", query: "mon", found: modResults(), row: 1}
			m.search.found.Packs = 214
			m.foundMods()
		}, []string{"See modpacks", "214 found", "› Cobblemon"}},
		"results":    {func(m *model) { results(m, "Mon") }, []string{"Modpacks matching cobblemon", "11M", "Only for players' own", "Not for Fabric 1.21.1"}},
		"new":        {func(m *model) { results(m, "") }, []string{"Modpacks matching cobblemon", "Not for Fabric"}},
		"mods":       {func(m *model) { add(m); m.mods("Mon") }, []string{"Search for modpacks", "What players need", "1.8.3"}},
		"mods end":   {func(m *model) { add(m); m.mods("Mon"); m.pickKey("pgdown") }, []string{"From Cobblemon Official", "EMI"}},
		"newer":      {func(m *model) { newer(m) }, []string{"↑ Modpack 1.8.4 is available"}},
		"newer mods": {func(m *model) { newer(m); m.mods("Mon") }, []string{"↑ 1.8.4"}},
		"newer pack": {func(m *model) { newer(m); m.pack("Mon", store.PacksIn(m.worldMods("Mon"))[0]) }, []string{"Update to 1.8.4", "Change version", "1.8.4 is available"}},
		"clash": {func(m *model) {
			m.packing.id, m.packing.request.World = 7, "Mon"
			m.event(sup.Event{Reply: 7, Error: "no", Clash: []string{"config/cobblemon/main.json", "config/b.json", "config/c.json", "config/d.json", "config/e.json"}})
		}, []string{"Which settings for Mon?", "Keep mine", "Use the modpack's", "main.json", "and 2 more"}},
		"invite":   {func(m *model) { add(m); m.invited("Mon") }, []string{"What players need", "Copy this message", "whitelist", "Only you", "Join my Minecraft", "…"}},
		"pack":     {func(m *model) { add(m); m.pack("Mon", store.PacksIn(m.worldMods("Mon"))[0]) }, []string{"Change version", "1.8.3", "Remove"}},
		"plan":     {func(m *model) { m.plannedPack("Mon", plan, (*model).foundMods) }, []string{"Add 1.8.4", "Choose another version", "Only the mods a server needs", "Players need this modpack too", "ones you trust"}},
		"change":   {func(m *model) { add(m); m.plannedPack("Mon", plan, (*model).foundMods) }, []string{"Change to 1.8.4", "damage a world"}},
		"plan new": {func(m *model) { m.plannedPack("", plan, (*model).foundMods) }, []string{"Use 1.8.4", "1.21.1"}},
		"versions": {func(m *model) { add(m); m.packVersions("Mon", plan, (*model).foundMods) }, []string{"1.8.4", "current"}},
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

	// From a modpack to the settings of a new world.
	m := modded(t)
	m.plannedPack("", plan, (*model).foundMods)
	m.pickKey("enter")
	if m.screen != ask {
		t.Fatal("didn't ask for a name")
	}
	m.input.SetValue("Fresh")
	m.key(tea.KeyPressMsg{Code: tea.KeyEnter})
	out := ansi.Strip(m.View().Content)
	if m.draft.pack == nil || m.draft.pack.Version != "id1.8.4" || m.draft.version != "1.21.1" || m.draft.memory != "6144" || !strings.Contains(out, "Modpack") || strings.Contains(out, "Type") {
		t.Errorf("%+v\n%s", m.draft, out)
	}

	// Going back from modpacks returns to the mods that were found.
	m = modded(t)
	from := modSearch{world: "Mon", query: "mon", found: modResults()}
	m.search = modSearch{world: "Mon", query: "mon", packs: true, found: found, from: &from}
	m.foundMods()
	m.pickKey("esc")
	if m.list.title != "Mods matching mon" {
		t.Error(m.list.title)
	}
}
