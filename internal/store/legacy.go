package store

import (
	"os"
	"slices"
	"strconv"
	"strings"
)

// Older versions of Minecraft spell some values differently and quietly ignore
// the names used since. The app always shows today's names; Prepare writes
// whichever ones a world's version understands.
var (
	gameModes    = []string{"survival", "creative", "adventure", "spectator"}
	difficulties = []string{"peaceful", "easy", "normal", "hard"}

	oldLevelTypes = map[string]string{
		"minecraft:normal": "default", "minecraft:flat": "flat", "minecraft:large_biomes": "largeBiomes", "minecraft:amplified": "amplified",
	}
)

// modern turns any spelling of a value into today's.
func modern(key, value string) string {
	switch key {
	case "gamemode":
		return numbered(gameModes, value)
	case "difficulty":
		return numbered(difficulties, value)
	case "level-type":
		for name, old := range oldLevelTypes {
			if strings.EqualFold(value, old) || "minecraft:"+value == name {
				return name
			}
		}
	}
	return value
}

func numbered(names []string, value string) string {
	if n, err := strconv.Atoi(value); err == nil && n >= 0 && n < len(names) {
		return names[n]
	}
	return value
}

// spelling is how a version of Minecraft expects one of today's values.
func spelling(key, value, version string) string {
	names := map[string][]string{"gamemode": gameModes, "difficulty": difficulties}[key]
	if i := slices.Index(names, value); i >= 0 && before(version, 14, "18w48") {
		return strconv.Itoa(i)
	}
	if old := oldLevelTypes[value]; key == "level-type" && old != "" && before(version, 19, "22w11") {
		return old
	}
	return value
}

// before reports whether a version is older than 1.<minor>, whose changes first
// appeared in the given snapshot. Versions since 26.1 are newer than all of it.
func before(version string, minor int, snapshot string) bool {
	if rest, ok := strings.CutPrefix(version, "1."); ok {
		digits := strings.IndexFunc(rest+".", func(r rune) bool { return r < '0' || r > '9' })
		n, err := strconv.Atoi(rest[:digits])
		return err == nil && n < minor
	}
	return len(version) >= 5 && version[2] == 'w' && version[:5] < snapshot
}

// SavesOnStop reports whether a server that was told to hold off saving still
// saves when it stops. Up to 1.8.9 they don't.
func SavesOnStop(version string) bool { return !before(version, 9, "16w08") }

// spell rewrites the settings that a world's version would misread.
func (s Store) spell(w World) error {
	b, err := os.ReadFile(s.propsFile(w.Name))
	if err != nil {
		return err
	}
	lines := strings.Split(strings.ReplaceAll(string(b), "\r\n", "\n"), "\n")
	changed := false
	for i, line := range lines {
		key, value, ok := splitProperty(line)
		if !ok {
			continue
		}
		_, raw, _ := strings.Cut(line, "=")
		if want := spelling(key, value, w.Version); want != unescape(strings.TrimSpace(raw)) {
			lines[i], changed = key+"="+escape(want), true
		}
	}
	if !changed {
		return nil
	}
	return writeFile(s.propsFile(w.Name), strings.Join(lines, "\n"))
}
