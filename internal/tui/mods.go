package tui

import (
	"context"
	"fmt"
	"slices"
	"strings"

	tea "charm.land/bubbletea/v2"

	"mcspawner/internal/fetch"
	"mcspawner/internal/store"
	sup "mcspawner/internal/supervisor"
)

// lookupMsg finishes a list that was waiting for something from the internet.
type lookupMsg struct {
	id   int
	show func(*model)
	err  error
}

// look shows an empty list until work is done. Leaving it cancels nothing, but
// the answer is then ignored.
func (m *model) look(title, note string, back func(*model), work func(ctx context.Context) (func(*model), error)) tea.Cmd {
	m.pick(title, nil)
	m.list.note, m.list.back, m.list.loading = note, back, true
	id := m.lookup
	return func() tea.Msg {
		show, err := work(context.Background())
		return lookupMsg{id, show, err}
	}
}

// movedOn reports whether the list that something was looked up for is gone.
func (m *model) movedOn(id int) bool {
	return m.screen != pick || !m.list.loading || id != m.lookup
}

func (m *model) looked(msg lookupMsg) {
	switch {
	case m.movedOn(msg.id):
	case msg.err != nil:
		m.list.loading = false
		m.list.note = "That didn't work: " + msg.err.Error()
	default:
		msg.show(m)
	}
}

// modSearch is the last search, so that you return to it after adding a mod.
type modSearch struct {
	world, query string // no world while looking for a modpack to make one from
	packs        bool
	found        fetch.Found
	row          int
	from         *modSearch // the search for mods this one came from, if any
}

func (m *model) worldMods(name string) []store.Mod {
	mods, err := m.store.Mods(name)
	if err != nil {
		m.say(err.Error(), true)
	}
	return mods
}

func (m *model) mods(name string) {
	w, err := m.store.World(name)
	if err != nil {
		m.say(err.Error(), true)
		return
	}
	if w.Fabric == "" {
		m.say(name+" is a vanilla world, so it can't have mods. Press n to create a Fabric world.", false)
		return
	}
	mods := m.worldMods(name)
	items := []item{
		{label: "Search for mods", run: func(m *model) tea.Cmd { m.askMods(name, ""); return nil }},
		{label: "Search for modpacks", run: func(m *model) tea.Cmd { m.askPacks(name, ""); return nil }},
	}
	if len(mods)+len(m.store.HandMods(name)) > 0 {
		items = append(items, item{label: "What players need", about: "A message for friends: what to install and how to join.", run: func(m *model) tea.Cmd { m.invited(name); return nil }})
	}
	packs := store.PacksIn(mods)
	for i, p := range packs {
		it := item{label: p.Title, detail: p.Number, about: "Players need this modpack too, in the same version.", run: func(m *model) tea.Cmd { m.pack(name, p); return nil }}
		if v := m.newerPack(name, p); v.ID != "" {
			it.detail, it.about = "↑ "+v.Number, "It's on "+p.Number+", and "+v.Number+" is available. Players have to change along with you."
		}
		if i == 0 {
			it.heading = "Modpacks"
		}
		items = append(items, it)
	}
	add := func(heading string, auto bool, pack string) {
		for _, mod := range mods {
			if from := mod.Pack; mod.Auto != auto || pack == "" && from != nil || pack != "" && (from == nil || from.Project != pack) {
				continue
			}
			detail := mod.Number
			if mod.Off {
				detail = "off"
			}
			items = append(items, item{label: mod.Title, detail: detail, heading: heading, about: playersNeed(mod.Client), run: func(m *model) tea.Cmd {
				m.mod(name, mod.Project)
				return nil
			}})
			heading = ""
		}
	}
	add("Mods", false, "")
	add("Needed by those mods", true, "")
	for _, p := range packs {
		add("From "+p.Title, false, p.Project)
	}
	for i, file := range m.store.HandMods(name) {
		it := item{label: file, about: "This file is in the world's own mods folder, so remove it there.", run: func(m *model) tea.Cmd { m.mods(name); return nil }}
		if i == 0 {
			it.heading = "Added by hand"
		}
		items = append(items, it)
	}
	m.pick("Mods for "+name, items)
	if len(items) == 2 {
		m.list.note = "No mods yet. They come from Modrinth, and only ones for Fabric on Minecraft " + w.Version + " will fit."
	}
	m.list.reload = func(m *model) { m.mods(name) }
	m.list.row, m.list.selected = &m.modRow, min(m.modRow, len(items)-1)
}

func playersNeed(client string) string {
	switch client {
	case fetch.Required:
		return "Players need this mod too, in the same version."
	case fetch.Optional:
		return "Players can join without this mod, but may want it."
	case fetch.Unsupported:
		return "Only the server needs this mod."
	}
	return "Its author hasn't said whether players need it too."
}

// mod is what can be done with a mod a world already has.
func (m *model) mod(name, project string) {
	mods := m.worldMods(name)
	i := slices.IndexFunc(mods, func(o store.Mod) bool { return o.Project == project })
	if i < 0 {
		m.mods(name)
		return
	}
	mod := mods[i]
	var users []string
	for _, o := range mods {
		if !o.Off && slices.Contains(o.Needs, project) {
			users = append(users, o.Title)
		}
	}
	back := func(m *model) { m.mods(name) }
	change := func(op, verb, warning string) func(*model) tea.Cmd {
		return func(m *model) tea.Cmd {
			if m.modsLocked(name, back) {
				return nil
			}
			if len(users) > 0 {
				warning = "Needed by " + strings.Join(users, ", ") + ", which won't start without it. " + warning
			}
			m.confirm(verb+" "+mod.Title+"?", warning, func(m *model, _ string) tea.Cmd {
				m.mods(name)
				m.send(sup.Request{Op: op, World: name, Value: project})
				return nil
			}, nil)
			m.question.back = back
			return nil
		}
	}
	lose := "Anything it added to the world can be lost for good, such as its blocks and items. The world is backed up first if it's been played."
	turn := item{label: "Turn off", run: change("mod-off", "Turn off", lose)}
	if mod.Off {
		turn = item{label: "Turn on", run: func(m *model) tea.Cmd {
			m.mods(name)
			if !m.modsLocked(name, back) {
				m.send(sup.Request{Op: "mod-on", World: name, Value: project})
			}
			return nil
		}}
	}
	m.pick(mod.Title, []item{
		turn,
		{label: "Change version", detail: mod.Number, run: func(m *model) tea.Cmd {
			return m.planMod(name, project, mod.Version, back, true)
		}},
		{label: "Remove", run: change("remove-mod", "Remove", lose)},
	})
	m.list.note, m.list.back = playersNeed(mod.Client), back
}

// modsLocked explains why nothing can change while a world is running.
func (m *model) modsLocked(name string, back func(*model)) bool {
	if m.stopped(name) {
		return false
	}
	back(m)
	m.say("Stop "+name+" before changing its mods.", true)
	return true
}

func (m *model) askMods(name, query string) {
	m.ask("Search for mods", "A name or a word, such as cobblemon or map. Leave it empty for the most popular.", query, func(m *model, query string) tea.Cmd {
		return m.searchMods(name, query)
	})
	m.question.back = func(m *model) { m.mods(name) }
}

func (m *model) searchMods(name, query string) tea.Cmd {
	return m.startSearch(modSearch{world: name, query: query}, func(m *model) { m.askMods(name, query) })
}

// gameOf is the Minecraft version a search is for, or empty for any.
func (m *model) gameOf(world string) (string, bool) {
	if world == "" {
		return "", true
	}
	w, err := m.store.World(world)
	if err != nil {
		m.say(err.Error(), true)
	}
	return w.Version, err == nil
}

func (s modSearch) page(ctx context.Context, game string, offset int) (fetch.Found, error) {
	if s.packs {
		return fetch.SearchPacks(ctx, s.query, game, offset)
	}
	return fetch.SearchMods(ctx, s.query, game, offset)
}

func (s modSearch) title() string {
	what := "mods"
	if s.packs {
		what = "modpacks"
	}
	if s.query == "" {
		return "Most popular " + what
	}
	return strings.ToUpper(what[:1]) + what[1:] + " matching " + s.query
}

func (m *model) startSearch(s modSearch, back func(*model)) tea.Cmd {
	game, ok := m.gameOf(s.world)
	if !ok {
		return nil
	}
	return m.look(s.title(), "Searching...", back, func(ctx context.Context) (func(*model), error) {
		found, err := s.page(ctx, game, 0)
		return func(m *model) {
			s.found = found
			if found.Packs > 0 && len(found.Mods) > 0 {
				s.row = 1 // the first mod, below the row for modpacks
			}
			m.search = s
			m.foundMods()
		}, err
	})
}

// foundMods lists the last search. Everything that matched is in it: what
// can't be added says why.
func (m *model) foundMods() {
	s := &m.search
	game, ok := m.gameOf(s.world)
	if !ok {
		return
	}
	added := map[string]bool{}
	if s.world != "" {
		for _, o := range m.worldMods(s.world) {
			added[o.Project] = true
			for _, p := range o.Packs() {
				added[p.Project] = true
			}
		}
	}
	var items []item
	if s.found.Packs > 0 {
		items = append(items, item{label: "See modpacks", detail: fmt.Sprintf("%d found", s.found.Packs), about: "Whole sets of mods that go together.", run: func(m *model) tea.Cmd {
			from := *s
			return m.startSearch(modSearch{world: s.world, query: s.query, packs: true, from: &from}, (*model).foundMods)
		}})
	}
	section := func(heading string) {
		if items[len(items)-1].heading == "" {
			items[len(items)-1].heading = heading
		}
	}
	for i, f := range s.found.Mods {
		it := item{label: f.Title, detail: count(f.Downloads), about: "By " + f.Author + ". " + f.About, run: func(m *model) tea.Cmd {
			if s.packs {
				return m.planPack(s.world, f.ID, "", (*model).foundMods, false)
			}
			return m.planMod(s.world, f.ID, "", (*model).foundMods, false)
		}}
		if i == 0 && s.found.Packs > 0 {
			it.heading = "Mods"
		}
		if f.Server != fetch.Required && f.Server != fetch.Optional {
			it.about = "May not work on a server: its author hasn't said. " + f.About
		}
		if added[f.ID] {
			it.detail = "added"
		}
		items = append(items, it)
	}
	if s.found.Next > 0 {
		items = append(items, item{label: "Show more", detail: fmt.Sprintf("%d left", s.found.Total-s.found.Next), run: func(m *model) tea.Cmd { return m.moreMods() }})
	}
	exact := "" // the one that was asked for may be far down, so explain it here too
	cannot := func(f fetch.ModInfo, why string) item {
		if exact == "" && strings.EqualFold(f.Title, s.query) {
			exact = f.Title + " by " + f.Author + " can't be added here. " + why
		}
		return item{label: f.Title, detail: count(f.Downloads), about: why, run: func(m *model) tea.Cmd {
			m.foundMods()
			m.say(f.Title+" can't be added here. "+why, false)
			return nil
		}}
	}
	for i, f := range s.found.Players {
		why := "It does nothing on a server. Players can add it to their own game."
		if s.packs {
			why = "It's only for players' own games, not for a server."
		}
		items = append(items, cannot(f, why))
		if i == 0 {
			section("Only for players' own games")
		}
	}
	fit := "this world"
	if s.world == "" {
		fit = "a Fabric world"
	}
	for i, f := range s.found.Others {
		items = append(items, cannot(f.ModInfo, "It's "+f.Why+", so it doesn't fit "+fit+"."))
		if i == 0 {
			section(strings.TrimSpace("Not for Fabric " + game))
		}
	}
	m.pick(s.title(), items)
	if !slices.ContainsFunc(s.found.Mods, func(f fetch.ModInfo) bool { return strings.EqualFold(f.Title, s.query) }) {
		m.list.note = exact
	}
	if len(items) == 0 {
		m.list.note = "Nothing on Modrinth matches that. Try fewer words or another spelling."
	}
	m.list.back = func(m *model) {
		switch {
		case s.from != nil:
			m.search = *s.from
			m.foundMods()
		case s.packs:
			m.askPacks(s.world, s.query)
		default:
			m.askMods(s.world, s.query)
		}
	}
	m.list.reload = (*model).foundMods
	m.list.row, m.list.selected = &s.row, max(0, min(s.row, len(items)-1))
}

func (m *model) moreMods() tea.Cmd {
	s := m.search
	game, ok := m.gameOf(s.world)
	if !ok {
		return nil
	}
	return m.look(s.title(), "Searching...", (*model).foundMods, func(ctx context.Context) (func(*model), error) {
		next, err := s.page(ctx, game, s.found.Next)
		return func(m *model) {
			f := &m.search.found
			f.Mods = append(f.Mods, next.Mods...)
			f.Players = append(f.Players, next.Players...)
			f.Next = next.Next
			m.foundMods()
		}, err
	})
}

// planMod shows what adding a mod means before anything is downloaded.
func (m *model) planMod(name, project, version string, back func(*model), pickVersion bool) tea.Cmd {
	w, err := m.store.World(name)
	if err != nil {
		m.say(err.Error(), true)
		return nil
	}
	mods := m.worldMods(name)
	return m.look("Mods for "+name, "Looking up the mod...", back, func(ctx context.Context) (func(*model), error) {
		p, err := fetch.PlanMod(ctx, mods, project, version, w.Version)
		if pickVersion && len(p.Versions) > 0 {
			err = nil // the version it has may be gone, but there are others to pick from
		}
		return func(m *model) {
			if pickVersion {
				m.modVersions(name, p, mods, back)
			} else {
				m.plannedMod(name, p, mods, back)
			}
		}, err
	})
}

func (m *model) plannedMod(name string, p fetch.Plan, mods []store.Mod, back func(*model)) {
	verb, warn := "Add", ""
	if i := slices.IndexFunc(mods, func(o store.Mod) bool { return o.Project == p.Mod.Project }); i >= 0 {
		verb = "Change to"
		if mods[i].Version == p.Mod.Version {
			verb = "Reinstall"
		} else {
			warn = "Going back to an older version can damage a world. It's backed up first if it's been played."
		}
	}
	m.pick(p.Info.Title, []item{
		{label: verb + " " + p.Mod.Number, detail: sup.Size(p.Mod.Size), run: func(m *model) tea.Cmd {
			if m.modsLocked(name, back) {
				return nil
			}
			back(m)
			m.send(sup.Request{Op: "add-mod", World: name, Value: p.Mod.Project, Version: p.Mod.Version})
			return nil
		}},
		{label: "Choose another version", run: func(m *model) tea.Cmd { m.modVersions(name, p, mods, back); return nil }},
	})
	lines := []string{p.Info.About}
	if len(p.Extra) > 0 {
		var extra []string
		for _, e := range p.Extra {
			extra = append(extra, e.Title)
		}
		lines = append(lines, "Also adds what it needs: "+strings.Join(extra, ", ")+".")
	}
	if len(p.Missing) > 0 {
		lines = append(lines, "It also needs "+strings.Join(p.Missing, ", ")+", which isn't on Modrinth. Put that in the world's mods folder yourself.")
	}
	lines = append(lines, playersNeed(p.Mod.Client), "Mods can do anything on this computer that you can, so only add ones you trust.")
	if warn != "" {
		lines = append(lines, warn)
	}
	m.list.note, m.list.back = strings.Join(lines, "\n"), back
}

func (m *model) modVersions(name string, p fetch.Plan, mods []store.Mod, back func(*model)) {
	have := ""
	if i := slices.IndexFunc(mods, func(o store.Mod) bool { return o.Project == p.Info.ID }); i >= 0 {
		have = mods[i].Version
	}
	at := 0
	var items []item
	for i, v := range p.Versions {
		detail := v.Published.Local().Format("Jan 2 2006")
		if v.Type != "release" {
			detail += " · " + v.Type
		}
		if v.ID == have {
			detail += " · current"
		}
		if v.ID == p.Mod.Version {
			at = i
		}
		items = append(items, item{label: v.Number, detail: detail, run: func(m *model) tea.Cmd {
			return m.planMod(name, p.Info.ID, v.ID, back, false)
		}})
	}
	m.pick("Versions of "+p.Info.Title, items)
	m.list.note, m.list.back, m.list.selected = "If players need this mod, pick the version they have.", back, at
}

// count shortens a number of downloads.
func count(n int) string {
	switch {
	case n >= 1e6:
		return fmt.Sprintf("%.0fM", float64(n)/1e6)
	case n >= 1e3:
		return fmt.Sprintf("%.0fK", float64(n)/1e3)
	}
	return fmt.Sprint(n)
}
