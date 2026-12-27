package supervisor

import (
	"errors"
	"fmt"

	"mcspawner/internal/store"
)

// drawIcon gives a world a block with a mob's face as its icon, see
// SetBlockIcon. The pictures come from the Minecraft installed here. Without
// one, a world gets an egg instead, which can also be asked for by name.
func (sv *supervisor) drawIcon(w store.World, block, mob string) (string, error) {
	if block != store.EggIcon {
		for _, jar := range store.InstalledGames(w.Version) {
			if made, err := sv.store.SetBlockIcon(w.Name, jar, block, mob); err == nil {
				return made, nil
			}
		}
		if block != "" || mob != "" {
			return "", errors.New("choosing a block or mob needs Minecraft installed on this computer")
		}
	}
	return "egg", sv.store.SetEggIcon(w.Name)
}

// newIcon replaces a world's icon, whatever it had before, with the one that
// draw makes.
func (sv *supervisor) newIcon(name string, draw func(store.World) (string, error)) (string, error) {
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
	made, err := draw(w)
	if err != nil {
		return "", err
	}
	sv.mu.Lock()
	sv.broadcast(Event{Reload: true}) // the settings screen names the block
	sv.mu.Unlock()
	msg := fmt.Sprintf("%s's icon is now %s", w.Name, made)
	if live {
		msg += ". Restart it to show it"
	}
	return msg, nil
}
