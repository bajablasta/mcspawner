package store

import (
	"archive/zip"
	"bytes"
	"encoding/binary"
	"errors"
	"fmt"
	"hash/crc32"
	"image"
	"image/color"
	"image/png"
	"math/rand/v2"
	"os"
	"path/filepath"
	"slices"
	"strings"
)

// iconSize is the only size Minecraft accepts for server-icon.png.
const iconSize = 64

// iconBlocks are textures that look like a block when seen by themselves. Ones
// that the game tints, such as grass and leaves, are grey in the files.
var iconBlocks = strings.Fields(`
	amethyst_block birch_log bookshelf bricks carved_pumpkin cherry_log cherry_planks
	cobblestone copper_block crafting_table_front crimson_planks crying_obsidian
	diamond_block diamond_ore emerald_block emerald_ore end_stone furnace_front
	glowstone gold_block gold_ore hay_block_side honeycomb_block iron_block iron_ore
	jack_o_lantern jukebox_top lapis_block lapis_ore magma melon_side mossy_cobblestone
	netherrack note_block oak_log oak_planks obsidian prismarine_bricks pumpkin_side
	purpur_block redstone_block redstone_ore sculk sea_lantern shroomlight sponge
	spruce_planks stone_bricks target_side tnt_side`)

// iconMark labels the block inside an icon's file, so that a picture somebody
// saves over it is no longer taken for that block.
const iconMark = "mcspawner-block\x00"

// IconBlock says which block a world's icon shows, or "" for another picture.
func (s Store) IconBlock(name string) string {
	data, _ := os.ReadFile(s.iconFile(name))
	_, after, found := bytes.Cut(data, []byte("tEXt"+iconMark))
	if !found {
		return ""
	}
	for _, b := range iconBlocks {
		if bytes.HasPrefix(after, append([]byte(b), 0)) {
			return b
		}
	}
	return ""
}

// IconMob says whose face is on a world's icon, or "" for none.
func (s Store) IconMob(name string) string {
	data, _ := os.ReadFile(s.iconFile(name))
	_, after, found := bytes.Cut(data, []byte("tEXt"+iconMark))
	if !found {
		return ""
	}
	_, after, _ = bytes.Cut(after, []byte{0}) // the block
	for _, f := range mobFaces {
		if bytes.HasPrefix(after, []byte(f.name+"\x00")) {
			return f.name
		}
	}
	return ""
}

// mark adds the block's name to a PNG, as a text chunk after its header. The
// name ends with a zero so that it can't be read as the start of another.
func mark(icon []byte, block, mob string) []byte {
	const header = 8 + 25 // the signature and the IHDR chunk
	chunk := []byte("tEXt" + iconMark + block + "\x00" + mob + "\x00")
	out := slices.Clone(icon[:header])
	out = binary.BigEndian.AppendUint32(out, uint32(len(chunk)-4))
	out = append(out, chunk...)
	out = binary.BigEndian.AppendUint32(out, crc32.ChecksumIEEE(chunk))
	return append(out, icon[header:]...)
}

// ErrNoTextures means a game file has none of the blocks, as before 1.13.
var ErrNoTextures = errors.New("there are no block textures in that file")

func (s Store) iconFile(name string) string {
	return filepath.Join(s.WorldDir(name), "server-icon.png")
}

func (s Store) HasIcon(name string) bool {
	_, err := os.Stat(s.iconFile(name))
	return !errors.Is(err, os.ErrNotExist)
}

// InstalledGames lists the game files that the Minecraft launcher has on this
// computer, with the one for the given version first.
func InstalledGames(version string) []string {
	dir := filepath.Join(minecraftDir(), "versions")
	entries, _ := os.ReadDir(dir)
	var out []string
	for _, e := range entries {
		jar := filepath.Join(dir, e.Name(), e.Name()+".jar")
		if _, err := os.Stat(jar); err != nil {
			continue
		}
		if e.Name() == version {
			out = append([]string{jar}, out...)
		} else {
			out = append(out, jar)
		}
	}
	return out
}

// IconImage is a world's picture, or nil if there's none that Minecraft would
// show.
func (s Store) IconImage(name string) image.Image {
	data, err := os.ReadFile(s.iconFile(name))
	if err != nil {
		return nil
	}
	size, err := png.DecodeConfig(bytes.NewReader(data))
	if err != nil || size.Width != iconSize || size.Height != iconSize {
		return nil
	}
	img, err := png.Decode(bytes.NewReader(data))
	if err != nil {
		return nil
	}
	return img
}

// IconBlocks lists the blocks that a world's icon can be.
func IconBlocks() []string { return slices.Clone(iconBlocks) }

// IconMobs lists the mobs whose face can be on a world's icon.
func IconMobs() []string {
	var names []string
	for _, f := range mobFaces {
		names = append(names, f.name)
	}
	return names
}

// SetBlockIcon gives a world an icon made from a game file, a block with a mob's
// face on it, and says which. With neither named, both are random and different
// from before. Naming one of them uses it and keeps the other.
func (s Store) SetBlockIcon(name, jar, block, mob string) (string, error) {
	if block != "" && !slices.Contains(iconBlocks, block) {
		return "", fmt.Errorf("there's no block called %q to use as an icon", block)
	}
	if mob != "" && !slices.Contains(IconMobs(), mob) {
		return "", fmt.Errorf("there's no mob called %q to use on an icon", mob)
	}
	random := block == "" && mob == ""
	blocks, keep := iconBlocks, mob
	if !random {
		if block == "" {
			block = s.IconBlock(name) // "" for another picture, so any will do
		}
		if keep == "" {
			keep = s.IconMob(name)
		}
		if block != "" {
			blocks = []string{block}
		}
	}
	z, err := zip.OpenReader(jar)
	if err != nil {
		return "", err
	}
	defer z.Close()
	old, _ := os.ReadFile(s.iconFile(name))
	for _, i := range rand.Perm(len(blocks)) {
		f, err := z.Open("assets/minecraft/textures/block/" + blocks[i] + ".png")
		if err != nil {
			continue
		}
		texture, err := png.Decode(f)
		f.Close()
		if err != nil {
			continue
		}
		icon, err := enlarge(texture)
		if err != nil {
			continue
		}
		face := addFace(icon, z, keep)
		if keep != "" && face != keep {
			return "", ErrNoTextures // another game file may have it
		}
		data, err := encode(icon)
		if err != nil {
			return "", err
		}
		if data = mark(data, blocks[i], face); random && bytes.Equal(data, old) {
			continue
		}
		if err := s.writeIcon(name, data); err != nil {
			return "", err
		}
		made := blocks[i]
		if face != "" {
			made = face + " on " + made
		}
		return strings.ReplaceAll(made, "_", " "), nil
	}
	return "", ErrNoTextures
}

// writeIcon replaces a world's icon in one go.
func (s Store) writeIcon(name string, data []byte) error {
	tmp := s.iconFile(name) + ".part"
	if err := os.WriteFile(tmp, data, 0o644); err != nil {
		return err
	}
	defer os.Remove(tmp)
	return Rename(tmp, s.iconFile(name))
}

// enlarge scales a texture up to an icon, keeping its pixels sharp. Animated
// textures are a column of frames, of which the first is used.
func enlarge(texture image.Image) (*image.NRGBA, error) {
	b := texture.Bounds()
	size := b.Dx()
	if size <= 0 || b.Dy() < size {
		return nil, ErrNoTextures
	}
	icon := image.NewNRGBA(image.Rect(0, 0, iconSize, iconSize))
	for y := range iconSize {
		for x := range iconSize {
			c := texture.At(b.Min.X+x*size/iconSize, b.Min.Y+y*size/iconSize)
			icon.Set(x, y, color.NRGBAModel.Convert(c))
		}
	}
	return icon, nil
}

func encode(img image.Image) ([]byte, error) {
	var out bytes.Buffer
	err := png.Encode(&out, img)
	return out.Bytes(), err
}
