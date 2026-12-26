package supervisor

import (
	"regexp"
	"slices"
	"strings"
	"unicode"
)

// These match the server's own messages only. Chat always carries extra text
// before the name, so a player can't fake a join by typing one.
var (
	readyRe = regexp.MustCompile(`^\[[^\]]+\] \[Server thread/INFO\]: Done \([^)]*\)! For help`)
	joinRe  = regexp.MustCompile(`^\[[^\]]+\] \[Server thread/INFO\]: (?:System chat: )?(\w+)(?: \(formerly known as \w+\))? joined the game$`)
	leaveRe = regexp.MustCompile(`^\[[^\]]+\] \[Server thread/INFO\]: (?:System chat: )?(\w+) left the game$`)
	savedRe = regexp.MustCompile(`^\[[^\]]+\] \[Server thread/INFO\]: (?:System chat: )?Saved the (?:game|world)$`) // "world" up to 1.12.2
	// Newer versions unpack shared libraries before they log anything else.
	unpackedRe = regexp.MustCompile(`^(?:Starting |\[|\d{4}-\d\d-\d\d )`)
	ansiRe     = regexp.MustCompile(`\x1b\[[0-9;?]*[ -/]*[@-~]`)
)

// apply updates the state from one log line and reports whether it changed.
func (st *State) apply(line string) bool {
	if st.Phase == Starting && readyRe.MatchString(line) {
		st.Phase, st.Detail = Running, ""
		return true
	}
	if m := joinRe.FindStringSubmatch(line); m != nil {
		if !slices.Contains(st.Players, m[1]) {
			st.Players = append(slices.Clone(st.Players), m[1])
		}
		return true
	}
	if m := leaveRe.FindStringSubmatch(line); m != nil {
		st.Players = slices.DeleteFunc(slices.Clone(st.Players), func(p string) bool { return p == m[1] })
		return true
	}
	return false
}

// clean removes escape sequences and control characters, since log lines can
// include text typed by players.
func clean(line string) string {
	line = ansiRe.ReplaceAllString(line, "")
	line = strings.ReplaceAll(line, "\t", "    ")
	return strings.Map(func(r rune) rune {
		if unicode.IsControl(r) {
			return -1
		}
		return r
	}, line)
}
