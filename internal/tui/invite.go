package tui

import (
	"fmt"
	"net"
	"slices"
	"strings"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"

	"mcspawner/internal/fetch"
	"mcspawner/internal/store"
)

const modrinthPage = "https://modrinth.com/"

// Invite is a message that tells players what they need to join a world.
func Invite(s store.Store, name string) (string, error) {
	var a away
	if find := findName(net.DefaultResolver, tailscaleIPs()); find != nil {
		a = find().(awayMsg).away
	}
	return invite(s, name, a)
}

func invite(s store.Store, name string, a away) (string, error) {
	w, err := s.World(name)
	if err != nil {
		return "", err
	}
	mods, err := s.Mods(w.Name)
	if err != nil {
		return "", err
	}
	var steps []string
	packs := store.PacksIn(mods)
	switch {
	case w.Fabric == "":
		steps = append(steps, "Install Minecraft "+w.Version+" (Java Edition) in your launcher.")
	case len(packs) == 0:
		steps = append(steps, "Install Fabric for Minecraft "+w.Version+":\nhttps://fabricmc.net/use/installer/")
	}
	for _, p := range packs {
		steps = append(steps, fmt.Sprintf("Install the modpack %s, version %s, for Minecraft %s:\n%smodpack/%s/version/%s\nIn Prism Launcher: Add Instance > Modrinth, search for it and pick that version.", p.Title, p.Number, w.Version, modrinthPage, p.Project, p.Version))
	}
	if extra := playersAdd(mods); len(extra) > 0 {
		text := "Add these mods, in exactly these versions:"
		for _, m := range extra {
			text += "\n- " + m.Title + " " + m.Number
			if m.Moved {
				text += " (instead of the modpack's version)"
			}
			if m.Version != "" {
				text += "\n  " + modrinthPage + "mod/" + m.Project + "/version/" + m.Version
			}
		}
		steps = append(steps, text)
	}
	if hand := s.HandMods(w.Name); w.Fabric != "" && len(hand) > 0 {
		steps = append(steps, "Ask me whether you need these files too: "+strings.Join(hand, ", "))
	}
	host := a.name
	if host == "" {
		host = a.ip
	}
	join := "Ask me for the address, then add it in Minecraft under Multiplayer > Add Server."
	if host != "" {
		join = "Connect to Tailscale. In Minecraft, choose Multiplayer > Add Server and enter:\n" + address(host, s.Port(w.Name))
		if a.name != "" {
			join += "\nIf that name doesn't work, use " + address(a.ip, s.Port(w.Name))
		}
	}
	steps = append(steps, join)
	out := "Join my Minecraft world: " + w.Name + "\n"
	for i, text := range steps {
		out += fmt.Sprintf("\n%d. %s\n", i+1, text)
	}
	return out, nil
}

func address(host string, port int) string {
	if port == 0 || port == store.FirstPort {
		return host
	}
	return fmt.Sprintf("%s:%d", host, port)
}

// playersAdd lists the mods that players need besides any modpack: ones they
// can't join without, or whose authors don't say, and whatever those need.
func playersAdd(mods []store.Mod) (out []store.Mod) {
	need := map[string]bool{}
	var follow func(m store.Mod)
	follow = func(m store.Mod) {
		if m.Off || need[m.Project] || m.Client == fetch.Unsupported {
			return
		}
		need[m.Project] = true
		for _, o := range mods {
			if slices.Contains(m.Needs, o.Project) {
				follow(o)
			}
		}
	}
	for _, m := range mods {
		if (m.Pack == nil || m.Moved) && m.Client != fetch.Optional && !m.Auto {
			follow(m)
		}
	}
	for _, m := range mods {
		if need[m.Project] && (m.Pack == nil || m.Moved) {
			out = append(out, m)
		}
	}
	return out
}

// invited shows the message for players and copies it.
func (m *model) invited(name string) {
	back := func(m *model) { m.mods(name) }
	text, err := invite(m.store, name, m.away)
	if err != nil {
		back(m)
		m.say(err.Error(), true)
		return
	}
	m.pick("What players need", []item{{label: "Copy this message", run: func(m *model) tea.Cmd {
		m.invited(name)
		m.say("Copied, if your terminal allows it. If not, run: "+store.App+` invite "`+name+`"`, false)
		return tea.SetClipboard(text)
	}}})
	notes := "You still have to let them in: share this computer with them in Tailscale, and add them to the world's whitelist."
	if list, err := m.store.Whitelist(name, m.cfg.Owner); err == nil && len(list) < 2 {
		notes += " Only you are on it now."
	}
	if m.away.ip == "" {
		notes += " Connect Tailscale and reopen this to put the address in."
	}
	// On a small screen the end is cut off, but it's still copied.
	lines := strings.Split(ansi.Hardwrap(m.wrap(text), m.inner(), false), "\n")
	if room := max(3, m.height-13-strings.Count(m.wrap(notes), "\n")); len(lines) > room {
		lines = append(lines[:room-1], "…")
	}
	m.list.note, m.list.back = notes+"\n\n"+strings.TrimSpace(strings.Join(lines, "\n")), back
}
