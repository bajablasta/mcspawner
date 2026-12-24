package tui

import (
	"fmt"
	"strings"

	tea "charm.land/bubbletea/v2"

	"mcspawner/internal/store"
	sup "mcspawner/internal/supervisor"
)

func (m *model) allowed(name string) []store.Player {
	list, err := m.store.Whitelist(name, m.cfg.Owner)
	if err != nil {
		m.say(err.Error(), true)
	}
	return list
}

func (m *model) players(name string) {
	f := m.worldForm(name, func(m *model) { m.players(name) })
	on := f.get("white-list", "false") == "true"
	items := []item{
		{label: "Only allow listed players", detail: onOff(on), run: func(m *model) tea.Cmd { m.whitelist(f, on); return nil }},
		{label: "Add a player", run: func(m *model) tea.Cmd {
			m.ask("Minecraft username to allow", "They can join "+name+" once they can reach this computer.", "", func(m *model, player string) tea.Cmd {
				m.players(name)
				if player != "" {
					m.say("Looking up "+player, false)
					m.send(sup.Request{Op: "allow", World: name, Value: player})
				}
				return nil
			})
			m.question.back = f.open
			return nil
		}},
	}
	for i, p := range m.allowed(name) {
		you := strings.EqualFold(p.UUID, m.cfg.Owner.UUID)
		it := item{label: p.Name, detail: "enter to remove", run: func(m *model) tea.Cmd {
			if you {
				m.players(name)
				m.say("That's you, so you can't be removed here.", false)
				return nil
			}
			m.confirm("Remove "+p.Name+"?", "They won't be able to join "+name+" any more.", func(m *model, _ string) tea.Cmd {
				m.players(name)
				m.send(sup.Request{Op: "disallow", World: name, Value: p.Name})
				return nil
			}, nil)
			m.question.back = f.open
			return nil
		}}
		if you {
			it.detail = "you"
		}
		if i == 0 {
			it.heading = "Allowed players"
		}
		items = append(items, it)
	}
	m.pick("Whitelist for "+name, items)
	if !on {
		m.list.note = "The whitelist is off, so anyone who can reach this computer can join."
	}
	m.list.back = func(m *model) { m.settings(name) }
	m.list.reload = f.open
	m.list.row, m.list.selected = &m.playerRow, min(m.playerRow, len(items)-1)
}

// whitelistItem replaces the plain on/off row for worlds that already exist.
func (m *model) whitelistItem(name string, on bool) item {
	detail := onOff(on)
	if on {
		detail = fmt.Sprintf("on · %s", players(len(m.allowed(name))))
	}
	return item{label: "Whitelist", detail: detail, run: func(m *model) tea.Cmd {
		m.playerRow = 0
		m.players(name)
		return nil
	}}
}
