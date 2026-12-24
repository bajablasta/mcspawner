package supervisor

import (
	"context"
	"errors"
	"fmt"
	"io"
	"regexp"
	"strings"
	"time"

	"mcspawner/internal/fetch"
	"mcspawner/internal/store"
)

var playerRe = regexp.MustCompile(`^\w{1,16}$`)

// allow adds a player to a world's whitelist, or removes one. A running server
// is told directly, so it applies at once.
func (sv *supervisor) allow(world, player string, add bool) (string, error) {
	cfg, err := sv.store.LoadConfig()
	if err != nil {
		return "", err
	}
	w, err := sv.store.World(world)
	if err != nil {
		return "", err
	}
	if !playerRe.MatchString(player) {
		return "", fmt.Errorf("%q isn't a Minecraft username", player)
	}
	list, err := sv.store.Whitelist(w.Name, cfg.Owner)
	if err != nil {
		return "", err
	}
	var p store.Player
	for _, x := range list {
		if strings.EqualFold(x.Name, player) {
			p = x
		}
	}
	switch {
	case add && p.UUID != "":
		return p.Name + " is already allowed", nil
	case add:
		if p, err = fetch.LookupPlayer(context.Background(), player); err != nil {
			return "", err
		}
	case p.UUID == "":
		return "", fmt.Errorf("%s isn't on the whitelist", player)
	}

	verb, done := "remove", p.Name+" can no longer join "+w.Name
	if add {
		verb, done = "add", p.Name+" can now join "+w.Name
	}
	sv.mu.Lock()
	live := sv.state.World == w.Name && sv.state.Phase != Stopped
	switch {
	case !live && sv.state.Task != "":
		err = errors.New("busy: " + sv.state.Task)
	case !live && add:
		err = sv.store.Allow(w.Name, cfg.Owner, p)
	case !live:
		err = sv.store.Disallow(w.Name, cfg.Owner, p)
	case sv.state.Phase != Running:
		err = fmt.Errorf("%s is %s; try again in a moment", w.Name, sv.state.Phase)
	case sv.stdin == nil:
		err = errors.New("restart the server first, since its console is out of reach")
	default:
		_, err = io.WriteString(sv.stdin, "whitelist "+verb+" "+p.Name+"\n")
	}
	sv.mu.Unlock()
	if err != nil || !live {
		return done, err
	}
	// The server saves its list once it has made the change.
	for range 50 {
		if list, err := sv.store.Whitelist(w.Name, store.Player{}); err == nil && store.Listed(list, p) == add {
			return done, nil
		}
		time.Sleep(100 * time.Millisecond)
	}
	return "", errors.New("the server didn't confirm the change; check its console")
}
