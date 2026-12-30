package store

import (
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf16"
)

// Memory is kept outside server.properties, like the settings for automatic backups.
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
	props := parseProps(string(b))
	var out []Setting
	for _, k := range slices.Sorted(maps.Keys(props)) {
		if !hidden(k) {
			out = append(out, Setting{k, props[k]})
		}
	}
	return out, nil
}

// parseProps reads a server.properties file. If a setting is in it twice, the
// last one counts, as it does for Minecraft.
func parseProps(text string) map[string]string {
	props := map[string]string{}
	for line := range strings.Lines(text) {
		if k, v, ok := splitProperty(line); ok {
			props[k] = v
		}
	}
	return props
}

// readProps is empty if there's no file.
func (s Store) readProps(name string) map[string]string {
	b, _ := os.ReadFile(s.propsFile(name))
	return parseProps(string(b))
}

// Property reads one value from a world's server.properties.
func (s Store) Property(name, key, fallback string) string {
	if v := s.readProps(name)[key]; v != "" {
		return v
	}
	return fallback
}

// Set changes one setting, leaving every other line of the file alone.
func (s Store) Set(name, key, value string) error {
	w, err := s.World(name)
	if err != nil {
		return err
	}
	if key == Memory || key == BackupHours || key == BackupKeep {
		if err := CheckSetting(key, value); err != nil {
			return err
		}
		n, _ := strconv.Atoi(value)
		switch key {
		case Memory:
			w.MemoryMB = n
		case BackupHours:
			w.BackupHours = n
		case BackupKeep:
			w.BackupKeep = n
		}
		return s.saveSettings(w, key)
	}
	if key == BackupFolder {
		if value != "" {
			value = filepath.Clean(value)
		}
		w.BackupFolder = value // see CheckBackupFolder
		return s.saveSettings(w, key)
	}
	if IsPort(key) {
		placing.Lock()
		defer placing.Unlock()
	}
	b, err := os.ReadFile(s.propsFile(w.Name))
	if err != nil {
		return err
	}
	props := parseProps(string(b))
	current, known := props[key]
	if hidden(key) || !known && !slices.Contains(common, key) {
		return fmt.Errorf("no setting called %q", key)
	}
	if err := check(key, value, current); err != nil {
		return err
	}
	if _, number := ranges[key]; number {
		n, _ := strconv.Atoi(value)
		value = strconv.Itoa(n) // "025565" is 25565
	}
	text := putProperty(string(b), key, value)
	if IsPort(key) {
		if err := s.checkPorts(w.Name, props, parseProps(text)); err != nil {
			return err
		}
	}
	return writeFile(s.propsFile(w.Name), text)
}

// saveSettings writes the ones kept outside server.properties.
func (s Store) saveSettings(w World, key string) error {
	if err := WriteJSON(s.worldFile(w.Name), w); err != nil || !IsBackup(key) {
		return err
	}
	return s.changeAuto(w.Name, func(d *AutoBackup) {
		d.Chosen = &AutoSettings{w.BackupFolder, w.BackupHours, w.BackupKeep}
		if key == BackupFolder { // starts over, even if it's the same one
			d.Time, d.Saved, d.Error = time.Time{}, time.Time{}, ""
		}
	})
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
	BackupHours: {1, 168}, BackupKeep: {1, 100},
	"max-players": {1, 1000}, "view-distance": {3, 32}, "simulation-distance": {3, 32}, "server-port": {1, 65535}, "rcon.port": {1, 65535}, "query.port": {1, 65535},
}

// texts can hold anything, even if what's in them now is a number or "true".
var texts = []string{"motd", "level-seed", "server-ip", "rcon.password", "resource-pack", "resource-pack-id", "resource-pack-prompt", "resource-pack-sha1",
	"generator-settings", "initial-enabled-packs", "initial-disabled-packs", "bug-report-link", "text-filtering-config", "management-server-secret"}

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
	if !slices.Contains(texts, key) && (current == "true" || current == "false") {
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
	if _, was := strconv.Atoi(current); was == nil && err != nil && !slices.Contains(texts, key) {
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
