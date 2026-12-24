package store

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf16"
)

// Memory is the one setting kept outside server.properties.
const Memory = "memory"

type Setting struct{ Key, Value string }

// Hidden settings are left out of the list: the rest of the app relies on
// level-name, so changing it would make a world appear to vanish.
func hidden(key string) bool { return key == "level-name" }

// Secret reports whether a value shouldn't be shown on screen.
func Secret(key string) bool {
	return strings.Contains(key, "password") || strings.Contains(key, "secret")
}

func (s Store) propsFile(name string) string {
	return filepath.Join(s.WorldDir(name), "server.properties")
}

func splitProperty(line string) (key, value string, ok bool) {
	line = strings.TrimSpace(line)
	if line == "" || line[0] == '#' || line[0] == '!' {
		return "", "", false
	}
	k, v, ok := strings.Cut(line, "=")
	k = strings.TrimSpace(k)
	return k, modern(k, unescape(strings.TrimSpace(v))), ok
}

// Settings lists everything in a world's server.properties, sorted by name.
func (s Store) Settings(name string) ([]Setting, error) {
	b, err := os.ReadFile(s.propsFile(name))
	if err != nil {
		return nil, err
	}
	var out []Setting
	for line := range strings.Lines(string(b)) {
		if k, v, ok := splitProperty(line); ok && !hidden(k) {
			out = append(out, Setting{k, v})
		}
	}
	slices.SortFunc(out, func(a, b Setting) int { return strings.Compare(a.Key, b.Key) })
	return out, nil
}

// Property reads one value from a world's server.properties.
func (s Store) Property(name, key, fallback string) string {
	list, _ := s.Settings(name)
	for _, p := range list {
		if p.Key == key && p.Value != "" {
			return p.Value
		}
	}
	return fallback
}

// Set changes one setting, leaving every other line of the file alone.
func (s Store) Set(name, key, value string) error {
	w, err := s.World(name)
	if err != nil {
		return err
	}
	if key == Memory {
		if err := CheckSetting(key, value); err != nil {
			return err
		}
		w.MemoryMB, _ = strconv.Atoi(value)
		return WriteJSON(s.worldFile(w.Name), w)
	}
	b, err := os.ReadFile(s.propsFile(w.Name))
	if err != nil {
		return err
	}
	lines := strings.Split(strings.TrimRight(strings.ReplaceAll(string(b), "\r\n", "\n"), "\n"), "\n")
	at, current := -1, ""
	for i, line := range lines {
		if k, v, ok := splitProperty(line); ok && k == key {
			at, current = i, v
		}
	}
	if hidden(key) || at < 0 && !slices.Contains(common, key) {
		return fmt.Errorf("no setting called %q", key)
	}
	if err := check(key, value, current); err != nil {
		return err
	}
	line := key + "=" + escape(value)
	if at < 0 {
		lines = append(lines, line)
	} else {
		lines[at] = line
	}
	return s.writeProps(w.Name, strings.Join(lines, "\n")+"\n")
}

// common settings can be set before the server has written its full file.
var common = []string{"difficulty", "gamemode", "max-players", "view-distance", "white-list", "enforce-whitelist", "server-port", "server-ip", "motd", "online-mode"}

var choices = map[string][]string{
	"difficulty":                difficulties,
	"gamemode":                  gameModes,
	"level-type":                {"minecraft:normal", "minecraft:flat", "minecraft:large_biomes", "minecraft:amplified", "minecraft:single_biome_surface"},
	"op-permission-level":       {"0", "1", "2", "3", "4"},
	"function-permission-level": {"1", "2", "3", "4"},
	"region-file-compression":   {"deflate", "lz4", "none"},
	"text-filtering-version":    {"0", "1"},
}

var ranges = map[string][2]int{
	"max-players": {1, 1000}, "view-distance": {3, 32}, "simulation-distance": {3, 32}, "server-port": {1, 65535},
}

// Choices lists the values a setting can have, or nil if it's free text.
// Minecraft adds settings over time, so one that is true or false now counts.
func Choices(key, current string) []string {
	if c := choices[key]; c != nil {
		return c
	}
	switch key {
	case "white-list", "online-mode", "enforce-whitelist":
		return []string{"true", "false"}
	}
	if current == "true" || current == "false" {
		return []string{"true", "false"}
	}
	return nil
}

// CheckSetting validates a value for a world that doesn't exist yet.
func CheckSetting(key, value string) error {
	if key == Memory {
		if mb, err := strconv.Atoi(value); err != nil || mb < 1024 || mb > 65536 {
			return errors.New("memory must be between 1024 and 65536 MB")
		}
		return nil
	}
	return check(key, value, "")
}

// check catches mistakes that would stop the server starting or be ignored.
func check(key, value, current string) error {
	if strings.ContainsFunc(value, unicode.IsControl) {
		return errors.New("that contains characters a setting can't hold")
	}
	// Data packs can add world types of their own.
	if c := Choices(key, current); c != nil && key != "level-type" && !slices.Contains(c, value) {
		return fmt.Errorf("%s must be one of: %s", key, strings.Join(c, ", "))
	}
	n, err := strconv.Atoi(value)
	if r, ok := ranges[key]; ok && (err != nil || n < r[0] || n > r[1]) {
		return fmt.Errorf("%s must be between %d and %d", key, r[0], r[1])
	}
	if _, was := strconv.Atoi(current); was == nil && err != nil {
		return fmt.Errorf("%s must be a whole number", key)
	}
	return nil
}

// escape and unescape follow the Java properties format.
func escape(v string) string {
	var b strings.Builder
	for i, r := range v {
		switch {
		case r == '\\' || r == ' ' && i == 0:
			b.WriteString(`\` + string(r))
		case r > 126:
			for _, u := range utf16.Encode([]rune{r}) {
				fmt.Fprintf(&b, `\u%04x`, u)
			}
		default:
			b.WriteRune(r)
		}
	}
	return b.String()
}

func unescape(v string) string {
	if !strings.Contains(v, `\`) {
		return v
	}
	var out []rune
	r := []rune(v)
	for i := 0; i < len(r); i++ {
		if r[i] != '\\' || i+1 == len(r) {
			out = append(out, r[i])
			continue
		}
		i++
		if r[i] == 'u' && i+4 < len(r) {
			if n, err := strconv.ParseUint(string(r[i+1:i+5]), 16, 16); err == nil {
				i += 4
				if prev := len(out) - 1; prev >= 0 && utf16.IsSurrogate(out[prev]) {
					out[prev] = utf16.DecodeRune(out[prev], rune(n))
				} else {
					out = append(out, rune(n))
				}
				continue
			}
		}
		switch r[i] {
		case 'n':
			out = append(out, '\n')
		case 't':
			out = append(out, '\t')
		default:
			out = append(out, r[i])
		}
	}
	return string(out)
}

// SetVersion records the Minecraft version a world opens with from now on.
func (s Store) SetVersion(name, version string) error {
	w, err := s.World(name)
	if err != nil {
		return err
	}
	w.Version = version
	return WriteJSON(s.worldFile(w.Name), w)
}
