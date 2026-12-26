package store

import (
	"errors"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
)

// The server's own lists. Entries are kept as they are, since each version of
// Minecraft has its own fields.
const (
	whitelistFile = "whitelist.json"
	opsFile       = "ops.json"
)

type entry map[string]any

func entryFor(p Player) entry { return entry{"uuid": p.UUID, "name": p.Name} }

func (e entry) is(uuid string) bool {
	id, _ := e["uuid"].(string)
	return uuid != "" && strings.EqualFold(id, uuid)
}

// entries is empty if the world hasn't got that list yet.
func (s Store) entries(name, file string) ([]entry, error) {
	var list []entry
	err := ReadJSON(filepath.Join(s.WorldDir(name), file), &list)
	if errors.Is(err, os.ErrNotExist) {
		err = nil
	}
	return list, err
}

func (s Store) saveEntries(name, file string, list []entry) error {
	return WriteJSON(filepath.Join(s.WorldDir(name), file), append([]entry{}, list...))
}

func without(list []entry, uuid string) []entry {
	return slices.DeleteFunc(list, func(e entry) bool { return e.is(uuid) })
}

func has(list []entry, uuid string) bool {
	return slices.ContainsFunc(list, func(e entry) bool { return e.is(uuid) })
}

// Whitelist lists who may join. A world that hasn't got a list yet will start
// with just the owner, so that is what it reports.
func (s Store) Whitelist(name string, owner Player) ([]Player, error) {
	var list []Player
	err := ReadJSON(filepath.Join(s.WorldDir(name), whitelistFile), &list)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return nil, err
	}
	if len(list) == 0 && owner.UUID != "" {
		list = []Player{owner}
	}
	return list, nil
}

// IsOp reports whether a player is an operator, who can join a world whatever
// its whitelist says.
func (s Store) IsOp(name string, p Player) bool {
	ops, _ := s.entries(name, opsFile)
	return has(ops, p.UUID)
}

// Allow and Disallow edit the lists of a world that isn't running.
func (s Store) Allow(name string, owner, p Player) error {
	list, err := s.entries(name, whitelistFile)
	if err != nil {
		return err
	}
	for _, x := range []Player{owner, p} {
		if x.UUID != "" && !has(list, x.UUID) && (x == p || len(list) == 0) {
			list = append(list, entryFor(x))
		}
	}
	return s.saveEntries(name, whitelistFile, list)
}

func (s Store) Disallow(name string, p Player) error {
	for _, file := range []string{opsFile, whitelistFile} {
		list, err := s.entries(name, file)
		if err != nil {
			return err
		}
		if has(list, p.UUID) {
			if err := s.saveEntries(name, file, without(list, p.UUID)); err != nil {
				return err
			}
		}
	}
	return nil
}

// welcome lets the owner in as an operator, in place of who the owner was
// before. Otherwise the lists are left as they are, unless they're empty: the
// server creates them that way.
func (s Store) welcome(w World, owner Player) error {
	if owner.UUID == "" {
		return nil
	}
	allowed, err := s.entries(w.Name, whitelistFile)
	if err != nil {
		return nil // damaged, which the server deals with in its own way
	}
	changed := w.Owner != "" && !strings.EqualFold(w.Owner, owner.UUID)
	if w.Owner == "" { // from before that was written down
		changed = len(allowed) > 0 && !has(allowed, owner.UUID)
	}
	op := entryFor(owner)
	maps.Copy(op, entry{"level": 4, "bypassesPlayerLimit": false})
	for file, e := range map[string]entry{whitelistFile: entryFor(owner), opsFile: op} {
		list, err := s.entries(w.Name, file)
		if err != nil || len(list) > 0 && !changed {
			continue
		}
		list = append([]entry{e}, without(without(list, w.Owner), owner.UUID)...)
		if err := s.saveEntries(w.Name, file, list); err != nil {
			return err
		}
	}
	if w.Owner == owner.UUID {
		return nil
	}
	w.Owner = owner.UUID
	return WriteJSON(s.worldFile(w.Name), w)
}

func Listed(list []Player, p Player) bool {
	return slices.ContainsFunc(list, func(x Player) bool { return strings.EqualFold(x.UUID, p.UUID) })
}
