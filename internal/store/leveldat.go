package store

import (
	"bufio"
	"compress/gzip"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"math"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"
)

// LevelInfo is the part of a world's level.dat that matters for importing.
type LevelInfo struct {
	Version    string // as Mojang's downloads call it; empty for worlds older than Minecraft 1.9
	GameMode   string
	Difficulty string
	Hardcore   bool
	LastPlayed time.Time // when Minecraft last saved it
}

func ReadLevel(worldDir string) (LevelInfo, error) {
	var li LevelInfo
	f, err := os.Open(filepath.Join(worldDir, "level.dat"))
	if err != nil {
		return li, err
	}
	defer f.Close()
	gz, err := gzip.NewReader(f)
	if err != nil {
		return li, fmt.Errorf("level.dat: %w", err)
	}
	root, err := readNBT(gz)
	if err != nil {
		return li, fmt.Errorf("level.dat: %w", err)
	}
	data, ok := root["Data"].(map[string]any)
	if !ok {
		return li, errors.New("level.dat has no world data")
	}
	if v, ok := data["Version"].(map[string]any); ok {
		title, _ := v["Name"].(string)
		li.Version = versionID(title)
	}
	if ms, ok := data["LastPlayed"].(int64); ok && ms > 0 {
		li.LastPlayed = time.UnixMilli(ms)
	}
	modes := []string{"survival", "creative", "adventure", "spectator"}
	li.GameMode = pick(modes, data["GameType"], "survival")
	if d, ok := data["difficulty_settings"].(map[string]any); ok { // newer layout
		li.Difficulty, _ = d["difficulty"].(string)
		li.Hardcore = d["hardcore"] == int64(1)
	} else {
		li.Difficulty = pick([]string{"peaceful", "easy", "normal", "hard"}, data["Difficulty"], "normal")
		li.Hardcore = data["hardcore"] == int64(1)
	}
	switch li.Difficulty {
	case "peaceful", "easy", "normal", "hard":
	default:
		li.Difficulty = "normal"
	}
	return li, nil
}

var previewRe = regexp.MustCompile(`(?i)^([\d.]+) (Snapshot|Pre-Release|Release Candidate) (\d+)$`)

// versionID turns a version's title, which is what worlds are saved with, into
// its id: "26.4 Snapshot 9" is 26.4-snapshot-9 and "1.21 Pre-Release 1" is
// 1.21-pre1. For most versions they're the same.
func versionID(title string) string {
	m := previewRe.FindStringSubmatch(title)
	if m == nil || slices.Contains([]string{"1.14", "1.14.1", "1.14.2"}, m[1]) { // whose ids have spaces too
		return title
	}
	kind := map[string]string{"snapshot": "snapshot", "pre-release": "pre", "release candidate": "rc"}[strings.ToLower(m[2])]
	if strings.HasPrefix(m[1], "1.") {
		return m[1] + "-" + kind + m[3]
	}
	return m[1] + "-" + kind + "-" + m[3]
}

func pick(names []string, v any, fallback string) string {
	if i, ok := v.(int64); ok && i >= 0 && int(i) < len(names) {
		return names[i]
	}
	return fallback
}

// readNBT reads Minecraft's tag format. Whole numbers come back as int64 and
// numeric arrays are skipped, since nothing here needs them.
func readNBT(r io.Reader) (map[string]any, error) {
	m, _, err := parseNBT(r)
	return m, err
}

// offsets locate the spots in level.dat that an export edits.
type offsets struct{ data, nameStart, nameEnd int64 }

func parseNBT(r io.Reader) (map[string]any, offsets, error) {
	d := &nbt{r: bufio.NewReader(io.LimitReader(r, 64<<20))}
	if t := d.num(1); t != 10 && d.err == nil {
		return nil, offsets{}, errors.New("not a compound tag")
	}
	d.str()
	v, _ := d.value(10, 0).(map[string]any)
	if d.at.nameEnd == 0 {
		d.at.nameStart, d.at.nameEnd = d.at.data, d.at.data
	}
	return v, d.at, d.err
}

type nbt struct {
	pos int64
	at  offsets
	r   *bufio.Reader
	err error
}

func (d *nbt) num(size int) int64 {
	var b [8]byte
	if d.err == nil {
		_, d.err = io.ReadFull(d.r, b[8-size:])
	}
	if d.err != nil {
		return 0
	}
	d.pos += int64(size)
	shift := 64 - 8*size
	return int64(binary.BigEndian.Uint64(b[:])<<shift) >> shift
}

func (d *nbt) str() string {
	b := make([]byte, uint16(d.num(2)))
	if d.err == nil {
		_, d.err = io.ReadFull(d.r, b)
	}
	d.pos += int64(len(b))
	return string(b)
}

func (d *nbt) value(tag int64, depth int) any {
	if depth > 512 {
		d.err = errors.New("nested too deeply")
	}
	if d.err != nil {
		return nil
	}
	skip := func(size int64) {
		if n := int64(int32(d.num(4))); n > 0 && d.err == nil {
			_, d.err = io.CopyN(io.Discard, d.r, n*size)
			d.pos += n * size
		}
	}
	switch tag {
	case 1:
		return d.num(1)
	case 2:
		return d.num(2)
	case 3:
		return d.num(4)
	case 4:
		return d.num(8)
	case 5:
		return float64(math.Float32frombits(uint32(d.num(4))))
	case 6:
		return math.Float64frombits(uint64(d.num(8)))
	case 7:
		skip(1)
	case 8:
		return d.str()
	case 9:
		t, n := d.num(1), d.num(4)
		if t == 0 {
			return nil
		}
		var out []any
		for i := int64(0); i < n && d.err == nil; i++ {
			out = append(out, d.value(t, depth+1))
		}
		return out
	case 10:
		m := map[string]any{}
		if depth == 1 && d.at.data == 0 {
			d.at.data = d.pos
		}
		for d.err == nil {
			start := d.pos
			t := d.num(1)
			if t == 0 {
				break
			}
			k := d.str()
			m[k] = d.value(t, depth+1)
			if depth == 1 && k == "LevelName" {
				d.at.nameStart, d.at.nameEnd = start, d.pos
			}
		}
		return m
	case 11:
		skip(4)
	case 12:
		skip(8)
	default:
		d.err = fmt.Errorf("unknown tag %d", tag)
	}
	return nil
}
