package store

import (
	"bytes"
	"compress/gzip"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
)

// ExportName suggests a singleplayer name that isn't taken yet.
func (s Store) ExportName(name string) string {
	try := name
	for i := 1; ; i++ {
		if _, err := os.Stat(filepath.Join(SavesDir(), try)); errors.Is(err, os.ErrNotExist) {
			return try
		}
		suffix := " server"
		if i > 1 {
			suffix = fmt.Sprintf(" server %d", i)
		}
		try = strings.TrimSpace(name[:min(len(name), 32-len(suffix))]) + suffix
	}
}

// Export copies a world into Minecraft's singleplayer folder. It never
// replaces a world that's already there. If check fails, nothing is added.
func (s Store) Export(name, target string, owner Player, progress func(int), check func() error) error {
	if err := ValidName(target); err != nil {
		return fmt.Errorf("name: %w", err)
	}
	src := filepath.Join(s.WorldDir(name), "world")
	if _, err := os.Stat(filepath.Join(src, "level.dat")); err != nil {
		return fmt.Errorf("start %s once first, so that Minecraft creates the world", name)
	}
	if _, err := os.Stat(SavesDir()); err != nil {
		return errors.New("couldn't find Minecraft's saves folder on this computer")
	}
	dest := filepath.Join(SavesDir(), target)
	taken := fmt.Errorf("you already have a singleplayer world called %q", target)
	if _, err := os.Stat(dest); err == nil {
		return taken
	}
	// Built next to the saves folder, so Minecraft never lists half a world.
	tmp := filepath.Join(filepath.Dir(SavesDir()), "."+App+"-export-"+target)
	if err := os.RemoveAll(tmp); err != nil {
		return err
	}
	defer os.RemoveAll(tmp)
	if err := copyTree(src, tmp, progress); err != nil {
		return err
	}
	if err := personalize(filepath.Join(tmp, "level.dat"), target, owner.UUID); err != nil {
		return fmt.Errorf("level.dat: %w", err)
	}
	os.Remove(filepath.Join(tmp, "level.dat_old"))
	if check != nil {
		if err := check(); err != nil {
			return err
		}
	}
	if _, err := os.Stat(dest); err == nil {
		return taken
	}
	return os.Rename(tmp, dest)
}

// personalize sets the name shown in Minecraft's world list. It also records
// whose player data belongs to the singleplayer owner, which worlds created by
// a server don't say. Everything else is kept byte for byte.
func personalize(path, title, uuid string) error {
	f, err := os.Open(path)
	if err != nil {
		return err
	}
	defer f.Close()
	gz, err := gzip.NewReader(f)
	if err != nil {
		return err
	}
	raw, err := io.ReadAll(gz)
	f.Close()
	if err != nil {
		return err
	}
	root, at, err := parseNBT(bytes.NewReader(raw))
	if err != nil {
		return err
	}
	data, ok := root["Data"].(map[string]any)
	if !ok {
		return errors.New("no world data")
	}
	var add bytes.Buffer
	tag := func(id byte, key string) {
		add.WriteByte(id)
		binary.Write(&add, binary.BigEndian, uint16(len(key)))
		add.WriteString(key)
	}
	tag(8, "LevelName")
	binary.Write(&add, binary.BigEndian, uint16(len(title)))
	add.WriteString(title)
	id, err := hex.DecodeString(strings.ReplaceAll(uuid, "-", ""))
	if _, has := data["singleplayer_uuid"]; !has && err == nil && len(id) == 16 {
		tag(11, "singleplayer_uuid")
		binary.Write(&add, binary.BigEndian, uint32(4))
		add.Write(id)
	}
	var out bytes.Buffer
	zw := gzip.NewWriter(&out)
	zw.Write(raw[:at.data])
	zw.Write(add.Bytes())
	zw.Write(raw[at.data:at.nameStart])
	zw.Write(raw[at.nameEnd:])
	if err := zw.Close(); err != nil {
		return err
	}
	return os.WriteFile(path, out.Bytes(), 0o644)
}
