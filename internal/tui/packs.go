package tui

import (
	"context"
	"fmt"

	"strings"

	tea "charm.land/bubbletea/v2"

	"mcspawner/internal/fetch"
	"mcspawner/internal/store"
	sup "mcspawner/internal/supervisor"
)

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
	var items []item
	note := "Players need this modpack too, in the same version."
	if v := m.newerPack(name, p); v.ID != "" {
		note = v.Number + " is available. Players have to change to it along with you."
		items = append(items, item{label: "Update to " + v.Number, run: func(m *model) tea.Cmd {
			return m.planPack(name, p.Project, v.ID, back, false)
		}})
	}
	m.pick(p.Title, append(items, []item{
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
	}...))
	m.list.note, m.list.back = note, back
}

func (m *model) planPack(name, project, version string, back func(*model), pickVersion bool) tea.Cmd {
	game, ok := m.gameOf(name)
	if !ok {
		return nil
	}
	return m.look("Modpacks", "Looking up the modpack...", back, func(ctx context.Context) (func(*model), error) {
		p, err := fetch.PlanPack(ctx, project, version, game)
		if pickVersion && len(p.Versions) > 0 {
			err = nil // the version it has may be gone, but there are others to pick from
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
		for _, p := range store.PacksIn(m.worldMods(name)) {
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
			m.sendPack(sup.Request{Op: "add-pack", World: name, Value: p.Info.ID, Version: v.ID})
			return nil
		}}
	}
	m.pick(p.Info.Title, []item{use, {label: "Choose another version", run: func(m *model) tea.Cmd { m.packVersions(name, p, back); return nil }}})
	lines = append(lines, "Only the mods a server needs are added.",
		"Players need this modpack too, in the same version.",
		"Mods can do anything on this computer that you can, so only add ones you trust.")
	m.list.note, m.list.back = strings.Join(lines, "\n"), back
}

// packing is the last request to add a modpack, in case it has to be repeated
// with an answer.
type packing struct {
	id      int
	request sup.Request
}

func (m *model) sendPack(r sup.Request) { m.packing = packing{m.send(r), r} }

// settingsClash asks what to do about settings that were changed both here and
// in a new version of the modpack. Nothing has been changed yet.
func (m *model) settingsClash(files []string) {
	r := m.packing.request
	answer := func(settings string) func(*model) tea.Cmd {
		return func(m *model) tea.Cmd {
			r.Settings = settings
			m.sendPack(r)
			return nil
		}
	}
	m.pick("Which settings for "+r.World+"?", []item{
		{label: "Keep mine", about: "Whatever is new in the modpack's versions is left out.", run: answer(sup.Keep)},
		{label: "Use the modpack's", about: "The world is backed up first, with your settings in it.", run: answer(sup.Replace)},
	})
	short := files
	if len(files) > 4 {
		short = append(files[:3:3], fmt.Sprintf("and %d more", len(files)-3))
	}
	m.list.note = "You or a mod changed these files, and the modpack has new versions of them:\n" + strings.Join(short, "\n")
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
