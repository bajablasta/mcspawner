package store

import (
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
)

func (s Store) whitelistFile(name string) string {
	return filepath.Join(s.WorldDir(name), "whitelist.json")
}

// Whitelist lists who may join. A world that hasn't got a list yet will start
// with just the owner, so that is what it reports.
func (s Store) Whitelist(name string, owner Player) ([]Player, error) {
	var list []Player
	err := ReadJSON(s.whitelistFile(name), &list)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return nil, err
	}
	if len(list) == 0 && owner.UUID != "" {
		list = []Player{owner}
	}
	return list, nil
}

// Allow and Disallow edit the list of a world that isn't running.
func (s Store) Allow(name string, owner, p Player) error {
	list, err := s.Whitelist(name, owner)
	if err != nil || Listed(list, p) {
		return err
	}
	return WriteJSON(s.whitelistFile(name), append(list, p))
}

func (s Store) Disallow(name string, owner, p Player) error {
	list, err := s.Whitelist(name, owner)
	if err != nil {
		return err
	}
	return WriteJSON(s.whitelistFile(name), slices.DeleteFunc(list, func(x Player) bool { return strings.EqualFold(x.UUID, p.UUID) }))
}

func Listed(list []Player, p Player) bool {
	return slices.ContainsFunc(list, func(x Player) bool { return strings.EqualFold(x.UUID, p.UUID) })
}
