package store

import (
	"archive/zip"
	"bytes"
	"errors"
	"fmt"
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

// IconBlocks lists the blocks that a world's icon can be.
func IconBlocks() []string { return slices.Clone(iconBlocks) }

// SetBlockIcon gives a world the texture of a random block from a game file as
// its icon, and returns which block. With a block it uses that one, and without,
// it picks a different one from before.
func (s Store) SetBlockIcon(name, jar, block string) (string, error) {
	blocks := iconBlocks
	if block != "" {
		if !slices.Contains(iconBlocks, block) {
			return "", fmt.Errorf("there's no block called %q to use as an icon", block)
		}
		blocks = []string{block}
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
		if err != nil || block == "" && bytes.Equal(icon, old) {
			continue
		}
		tmp := s.iconFile(name) + ".part"
		if err := os.WriteFile(tmp, icon, 0o644); err != nil {
			return "", err
		}
		defer os.Remove(tmp)
		if err := Rename(tmp, s.iconFile(name)); err != nil {
			return "", err
		}
		return strings.ReplaceAll(blocks[i], "_", " "), nil
	}
	return "", ErrNoTextures
}

// enlarge scales a texture up to an icon, keeping its pixels sharp. Animated
// textures are a column of frames, of which the first is used.
func enlarge(texture image.Image) ([]byte, error) {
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
	var out bytes.Buffer
	err := png.Encode(&out, icon)
	return out.Bytes(), err
}
