package supervisor

import (
	"context"
	"errors"
	"fmt"

	"mcspawner/internal/fetch"
	"mcspawner/internal/store"
)

// blockIcon gives a world a block as its icon, a random one unless it's named. It uses the game files
// already on the computer, and otherwise downloads one.
func (sv *supervisor) blockIcon(ctx context.Context, w store.World, block string, report fetch.Progress) (string, error) {
	want := block
	try := func(jar string) (string, bool, error) {
		block, err := sv.store.SetBlockIcon(w.Name, jar, want)
		return block, err == nil, err
	}
	for _, jar := range store.InstalledGames(w.Version) {
		if block, ok, _ := try(jar); ok {
			return block, nil
		}
	}
	version := w.Version
	for {
		jar, err := fetch.ClientGame(ctx, sv.store, version, report)
		if err != nil {
			return "", err
		}
		block, ok, err := try(jar)
		if ok {
			return block, nil
		}
		// Old versions keep their pictures elsewhere, so borrow from the newest.
		if !errors.Is(err, store.ErrNoTextures) || version != w.Version {
			return "", err
		}
		if version, err = fetch.LatestRelease(ctx); err != nil {
			return "", err
		}
		if version == w.Version {
			return "", store.ErrNoTextures
		}
	}
}

// newIcon replaces a world's icon, whatever it had before, with the named block
// or else another random one.
func (sv *supervisor) newIcon(name, want string) (string, error) {
	sv.mu.Lock()
	w, err := sv.store.World(name)
	if err != nil {
		sv.mu.Unlock()
		return "", err
	}
	s := sv.server(w.Name)
	err = s.begin("Picking an icon for " + w.Name)
	live := s.live()
	sv.mu.Unlock()
	if err != nil {
		return "", err
	}
	defer s.end()
	block, err := sv.blockIcon(context.Background(), w, want, s.setTask)
	if err != nil {
		return "", err
	}
	sv.mu.Lock()
	sv.broadcast(Event{Reload: true}) // the settings screen names the block
	sv.mu.Unlock()
	msg := fmt.Sprintf("%s now has the %s icon", w.Name, block)
	if live {
		msg += ". Restart it to show it"
	}
	return msg, nil
}
