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

// packsIn lists the modpacks that a world's mods came with.
func packsIn(mods []store.Mod) (packs []store.Pack) {
	for _, m := range mods {
		if m.Pack != nil && !slices.ContainsFunc(packs, func(p store.Pack) bool { return p.Project == m.Pack.Project }) {
			packs = append(packs, *m.Pack)
		}
	}
	return packs
}

// askPacks searches for modpacks to add to a world, or to make a new world
// from if there's no name.
func (m *model) askPacks(name, query string) {
	m.ask("Search for modpacks", "A name or a word, such as cobblemon. Leave it empty for the most popular.", query, func(m *model, query string) tea.Cmd {
		return m.startSearch(modSearch{world: name, query: query, packs: true}, func(m *model) { m.askPacks(name, query) })
	})
	m.question.back = func(m *model) {
		if name == "" {
			m.addWorld()
		} else {
			m.mods(name)
		}
	}
}

// pack is what can be done with a modpack a world already has.
func (m *model) pack(name string, p store.Pack) {
	back := func(m *model) { m.mods(name) }
	m.pick(p.Title, []item{
		{label: "Change version", detail: p.Number, run: func(m *model) tea.Cmd {
			return m.planPack(name, p.Project, p.Version, back, true)
		}},
		{label: "Remove", run: func(m *model) tea.Cmd {
			if m.modsLocked(name, back) {
				return nil
			}
			m.confirm("Remove "+p.Title+"?", "This removes its mods too. Anything they added to the world can be lost for good, such as blocks and items. The world is backed up first if it's been played.", func(m *model, _ string) tea.Cmd {
				m.mods(name)
				m.send(sup.Request{Op: "remove-mod", World: name, Value: p.Project})
				return nil
			}, nil)
			m.question.back = back
			return nil
		}},
	})
	m.list.note, m.list.back = "Players need this modpack too, in the same version.", back
}

func (m *model) planPack(name, project, version string, back func(*model), pickVersion bool) tea.Cmd {
	game, ok := m.gameOf(name)
	if !ok {
		return nil
	}
	return m.look("Modpacks", "Looking up the modpack...", back, func(ctx context.Context) (func(*model), error) {
		p, err := fetch.PlanPack(ctx, project, version, game)
		if err != nil && version != "" { // that version may be gone by now
			p, err = fetch.PlanPack(ctx, project, "", game)
		}
		return func(m *model) {
			if pickVersion {
				m.packVersions(name, p, back)
			} else {
				m.plannedPack(name, p, back)
			}
		}, err
	})
}

// packHere is the version of a modpack that a world has, or empty.
func (m *model) packHere(name, project string) string {
	if name != "" {
		for _, p := range packsIn(m.worldMods(name)) {
			if p.Project == project {
				return p.Version
			}
		}
	}
	return ""
}

func (m *model) plannedPack(name string, p fetch.PackPlan, back func(*model)) {
	v := p.Version
	lines := []string{p.Info.About}
	var use item
	if name == "" {
		use = item{label: "Use " + v.Number, detail: lastOf(v.GameVersions), run: func(m *model) tea.Cmd {
			m.askNewName(func(m *model, name string) tea.Cmd {
				m.startDraft(name, lastOf(v.GameVersions))
				m.draft.fabric, m.draft.memory = true, fmt.Sprint(store.PackMemoryMB)
				m.draft.pack = &store.Pack{Project: p.Info.ID, Title: p.Info.Title, Version: v.ID, Number: v.Number}
				m.newWorldForm()
				return nil
			})
			m.question.back = func(m *model) { m.plannedPack(name, p, back) }
			return nil
		}}
	} else {
		verb, have := "Add", m.packHere(name, p.Info.ID)
		switch have {
		case "":
			lines = append(lines, "If the world already has some of its mods, they change to the modpack's versions.")
		case v.ID:
			verb = "Reinstall"
		default:
			verb = "Change to"
			lines = append(lines, "Going back to an older version can damage a world. It's backed up first if it's been played.")
		}
		use = item{label: verb + " " + v.Number, run: func(m *model) tea.Cmd {
			if m.modsLocked(name, back) {
				return nil
			}
			m.goHome() // where its progress shows, as this can take a while
			m.send(sup.Request{Op: "add-pack", World: name, Value: p.Info.ID, Version: v.ID})
			return nil
		}}
	}
	m.pick(p.Info.Title, []item{use, {label: "Choose another version", run: func(m *model) tea.Cmd { m.packVersions(name, p, back); return nil }}})
	lines = append(lines, "Only the mods a server needs are added.",
		"Players need this modpack too, in the same version.",
		"Mods can do anything on this computer that you can, so only add ones you trust.")
	m.list.note, m.list.back = strings.Join(lines, "\n"), back
}

func (m *model) packVersions(name string, p fetch.PackPlan, back func(*model)) {
	have, at := m.packHere(name, p.Info.ID), 0
	var items []item
	for i, v := range p.Versions {
		detail := v.Published.Local().Format("Jan 2 2006")
		if name == "" {
			detail = lastOf(v.GameVersions) + " · " + detail
		}
		if v.Type != "release" {
			detail += " · " + v.Type
		}
		if v.ID == have {
			detail += " · current"
		}
		if v.ID == p.Version.ID {
			at = i
		}
		items = append(items, item{label: v.Number, detail: detail, run: func(m *model) tea.Cmd {
			return m.planPack(name, p.Info.ID, v.ID, back, false)
		}})
	}
	m.pick("Versions of "+p.Info.Title, items)
	m.list.note, m.list.back, m.list.selected = "Pick the version that players have.", back, at
}

func lastOf(list []string) string {
	if len(list) == 0 {
		return ""
	}
	return list[len(list)-1]
}
