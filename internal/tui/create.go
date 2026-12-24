package tui

import (
	"context"
	"fmt"
	"maps"
	"strconv"

	tea "charm.land/bubbletea/v2"

	"mcspawner/internal/fetch"
	"mcspawner/internal/store"
)

// draft is a new world whose settings are still being picked.
type draft struct {
	name, version, memory string
	props                 map[string]string // only what differs from the defaults
	row                   int
}

const draftVersion = "version" // like store.Memory, not a server property

func (m *model) newWorld() {
	m.ask("Name for the new world", "", "", func(m *model, name string) tea.Cmd {
		err := store.ValidName(name)
		if err != nil {
			m.say("Name: "+err.Error(), true)
			return nil
		}
		if m.hasWorld(name) {
			m.say("You already have a world called "+name+".", true)
			return nil
		}
		m.say("Checking the latest version", false)
		m.busy = true
		return func() tea.Msg {
			v, err := fetch.LatestRelease(context.Background())
			if err != nil {
				return errMsg{err}
			}
			return latestMsg{version: v, open: func(m *model) { m.startDraft(name, v) }}
		}
	})
}

func (m *model) startDraft(name, version string) {
	m.draft = draft{name: name, version: version, memory: fmt.Sprint(store.DefaultMemoryMB), props: map[string]string{"white-list": "true"}}
	m.newWorldForm()
}

func (m *model) newWorldForm() {
	d := &m.draft
	f := form{
		get: func(key, fallback string) string {
			switch key {
			case draftVersion:
				return d.version
			case store.Memory:
				return d.memory
			}
			if v := d.props[key]; v != "" {
				return v
			}
			return fallback
		},
		set:  func(m *model, key, value string) { m.setDraft(key, value) },
		open: (*model).newWorldForm,
	}
	hardcore := d.props["hardcore"] == "true"
	difficulty := f.difficulty()
	if hardcore {
		difficulty = item{label: "Difficulty", detail: "hard (hardcore)", run: func(m *model) tea.Cmd { m.newWorldForm(); return nil }}
	}
	seed := f.text("Seed", "Leave empty for a random world.", "level-seed", "")
	if seed.detail == "" {
		seed.detail = "random"
	}
	items := []item{
		{label: "Minecraft version", detail: d.version, run: func(m *model) tea.Cmd {
			return m.pickVersion(versionPicker{world: d.name, current: d.version, note: "Your game must use the same version.", back: f.open, picked: func(m *model, id string) {
				m.setDraft(draftVersion, id)
			}})
		}},
		f.gameMode("Game mode", "Game mode"),
		difficulty,
		{label: "Hardcore", detail: onOff(hardcore), run: func(m *model) tea.Cmd {
			value := "true"
			if hardcore {
				value = "false"
			}
			m.setDraft("hardcore", value)
			m.newWorldForm()
			return nil
		}},
		seed,
		f.choice("World type", "World type", "level-type", "minecraft:normal", "minecraft:normal", "minecraft:flat", "minecraft:large_biomes", "minecraft:amplified"),
	}
	items = append(items, f.server()...)
	items = append(items, item{label: "Create world", run: func(m *model) tea.Cmd { return m.create() }})
	m.pick("New world: "+d.name, items)
	m.list.note = "Seed and world type can only be set now, before the world is created."
	m.list.row, m.list.selected = &d.row, d.row
}

// setDraft checks a value and redraws the form with it.
func (m *model) setDraft(key, value string) {
	switch key {
	case draftVersion:
		if value != "" {
			m.draft.version = value // looked up when the world is created
		}
	default:
		if err := store.CheckSetting(key, value); err != nil {
			m.say(err.Error(), true)
			return
		}
		if key == store.Memory {
			m.draft.memory = value
		} else {
			m.draft.props[key] = value
		}
	}
	m.newWorldForm()
}

func (m *model) create() tea.Cmd {
	d := m.draft
	mb, _ := strconv.Atoi(d.memory)
	props := maps.Clone(d.props)
	if props["hardcore"] == "true" {
		props["difficulty"] = "hard"
	}
	m.say("Creating "+d.name, false)
	m.busy = true
	return func() tea.Msg {
		if err := fetch.CheckVersion(context.Background(), d.version); err != nil {
			return createFailedMsg{err}
		}
		if err := m.store.CreateWorldWith(store.World{Name: d.name, Version: d.version, MemoryMB: mb}, props); err != nil {
			return createFailedMsg{err}
		}
		return createdMsg{d.name}
	}
}
