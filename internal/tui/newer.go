package tui

import (
	"context"
	"slices"
	"time"

	tea "charm.land/bubbletea/v2"

	"mcspawner/internal/fetch"
	"mcspawner/internal/store"
)

// packKey is a modpack as a world has it.
type packKey struct{ project, version, game string }

// newerMsg has the modpacks that were looked up and what's newer, if anything.
type newerMsg map[packKey]fetch.ModVersion

type recheckPacksMsg struct{}

// loadPacks remembers which modpacks each world has, as drawing mustn't read
// files.
func (m *model) loadPacks() {
	m.packs = map[string][]store.Pack{}
	for _, w := range m.worlds {
		if w.Fabric != "" {
			mods, _ := m.store.Mods(w.Name)
			m.packs[w.Name] = store.PacksIn(mods)
		}
	}
}

// findNewer looks for new versions of modpacks that haven't been looked up
// yet. It fails quietly, like loadCatalog, and tries again within the hour.
func (m *model) findNewer() tea.Cmd {
	var keys []packKey
	for _, w := range m.worlds {
		for _, p := range m.packs[w.Name] {
			key := packKey{p.Project, p.Version, w.Version}
			if _, known := m.newer[key]; !known && !slices.Contains(keys, key) {
				keys = append(keys, key)
			}
		}
	}
	if len(keys) == 0 {
		return nil
	}
	if m.newer == nil {
		m.newer = newerMsg{}
	}
	for _, k := range keys {
		m.newer[k] = fetch.ModVersion{} // being looked up
	}
	return func() tea.Msg {
		found := newerMsg{}
		for _, k := range keys {
			ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
			if v, ok, err := fetch.NewerPack(ctx, k.project, k.version, k.game); err == nil && ok {
				found[k] = v
			}
			cancel()
		}
		return found
	}
}

func recheckPacks() tea.Cmd {
	return tea.Tick(time.Hour, func(time.Time) tea.Msg { return recheckPacksMsg{} })
}

// newerPack is the version a world's modpack could move to. Its number is
// empty if there's none.
func (m *model) newerPack(world string, p store.Pack) fetch.ModVersion {
	for _, w := range m.worlds {
		if w.Name == world {
			return m.newer[packKey{p.Project, p.Version, w.Version}]
		}
	}
	return fetch.ModVersion{}
}
