package tui

import (
	"fmt"
	"html"
	"image"
	"image/color"
	"image/draw"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"

	"mcspawner/internal/fetch"
	"mcspawner/internal/store"
	sup "mcspawner/internal/supervisor"
)

// TestScreenshots redraws the pictures in the docs from the real screens,
// using made-up worlds. It only runs when asked:
//
//	MCSPAWNER_SCREENSHOTS=1 go test ./internal/tui -run TestScreenshots
func TestScreenshots(t *testing.T) {
	if os.Getenv("MCSPAWNER_SCREENSHOTS") == "" {
		t.Skip("set MCSPAWNER_SCREENSHOTS=1 to redraw the docs' pictures")
	}
	now := time.Now()
	day := func(back, hour, minute int) time.Time {
		return time.Date(now.Year(), now.Month(), now.Day()-back, hour, minute, 0, 0, time.Local)
	}
	mock := func() *model {
		m := phone(t)
		alex, steve := store.Player{UUID: "1", Name: "Alex"}, store.Player{UUID: "2", Name: "Steve"}
		m.cfg.Owner = alex
		m.away = away{ip: "100.64.123.123", name: "my-pc.tail1234.ts.net"}
		m.worlds = []store.World{
			{Name: "Cozy Valley", Version: "26.4.1", LastPlayed: now},
			{Name: "Skyblock", Version: "26.4.1", LastPlayed: day(1, 21, 14)},
			{Name: "Hardcore Run", Version: "26.3", LastPlayed: day(6, 18, 40)},
			{Name: "Old Survival", Version: "1.21.4", LastPlayed: day(19, 15, 5)},
		}
		for _, w := range m.worlds {
			if err := m.store.CreateWorld(w.Name, w.Version); err != nil {
				t.Fatal(err)
			}
			m.store.Allow(w.Name, alex, steve)
		}
		st := m.states["shaolin"]
		st.World, st.Players = "Cozy Valley", []string{"Alex", "Steve"}
		m.states = map[string]sup.State{"cozy valley": st, "skyblock": {Phase: sup.Running, World: "Skyblock", Version: "26.4.1", Port: 25566, Players: []string{"Sam"}}}
		m.Update(tea.WindowSizeMsg{Width: 62, Height: 18})
		return m
	}

	// The selected world's icon is the logo's egg, which is our own drawing.
	home := mock()
	for _, w := range home.worlds {
		if err := home.store.SetEggIcon(w.Name); err != nil {
			t.Fatal(err)
		}
	}
	home.art = map[string][]string{"Cozy Valley": drawArt(logo(t))}
	home.Update(tea.WindowSizeMsg{Width: 62, Height: 28})

	console := mock()
	console.Update(tea.WindowSizeMsg{Width: 62, Height: 16})
	console.event(sup.Event{World: "Cozy Valley", Reset: true, Log: []string{
		"[19:02:11] [Server thread/INFO]: Alex joined the game",
		"[19:02:48] [Server thread/INFO]: Steve joined the game",
		"[19:03:05] [Server thread/INFO]: <Steve> where are you?",
		"[19:03:12] [Server thread/INFO]: <Alex> by the river",
		"> time set day",
		"[19:03:40] [Server thread/INFO]: Set the time to 1000",
	}})
	console.homeKey("c")

	settings := mock()
	if err := settings.store.SetEggIcon("Cozy Valley"); err != nil {
		t.Fatal(err)
	}
	settings.Update(tea.WindowSizeMsg{Width: 62, Height: 24})
	settings.homeKey("e")

	pack := store.Pack{Project: "5FFgwNNP", Title: "Cobblemon Official Modpack [Fabric]", Version: "YQpPe5Iu", Number: "1.8.4"}
	modded := func(height int) *model {
		m := mock()
		m.away = away{ip: "100.64.123.123", name: "my-pc.tail1234.ts.net"}
		w := store.World{Name: "Monster Island", Version: "1.21.1", Fabric: "0.20.1"}
		if err := m.store.CreateWorldWith(w, map[string]string{"server-port": "25569"}); err != nil {
			t.Fatal(err)
		}
		m.store.SaveMods(w.Name, []store.Mod{
			{Project: "LOpKHB2A", Title: "Waystones", Number: "21.1.48", Version: "uapItfsF", Client: fetch.Required},
			{Project: "mon", Title: "Cobblemon", Number: "1.8.4", Pack: &pack, Client: fetch.Required},
			{Project: "emi", Title: "EMI", Number: "1.1.22", Pack: &pack, Client: fetch.Optional},
			{Project: "lithium", Title: "Lithium", Number: "0.15.1", Pack: &pack, Client: fetch.Optional},
			{Project: "xaero", Title: "Xaero's Minimap", Number: "off", Off: true, Pack: &pack, Client: fetch.Optional},
		})
		m.loadWorlds(w.Name)
		m.Update(tea.WindowSizeMsg{Width: 62, Height: height})
		return m
	}

	modpacks := modded(26)
	modpacks.search = modSearch{query: "cobblemon", packs: true, found: fetch.Found{Mods: []fetch.ModInfo{
		{Title: pack.Title, Author: "Cobblemon", About: "The official modpack of the Cobblemon mod, for Fabric!", Downloads: 11e6, Server: fetch.Required},
		{Title: "COBBLEVERSE", Downloads: 4e6, Server: fetch.Required},
		{Title: "Slimes Adventure", Downloads: 120e3, Server: fetch.Required},
	}, Others: []fetch.OtherMod{{ModInfo: fetch.ModInfo{Title: "Cobblemon Official Modpack [NeoForge]", Downloads: 2e6}, Why: "not made for Fabric"}}}}
	modpacks.foundMods()

	mods := modded(32)
	mods.modRow = 3 // the modpack
	mods.mods("Monster Island")

	invite := modded(36)
	invite.store.Allow("Monster Island", invite.cfg.Owner, store.Player{UUID: "2", Name: "Steve"})
	invite.invited("Monster Island")

	keep := modded(24)
	keep.packing.request.World = "Monster Island"
	keep.settingsClash([]string{"config/cobblemon/main.json", "config/waystones-common.toml"})

	for name, m := range map[string]*model{"home": home, "console": console, "settings": settings,
		"modpacks": modpacks, "mods": mods, "invite": invite, "keep-settings": keep} {
		out := filepath.Join("..", "..", "docs", "images", name+".svg")
		if err := os.MkdirAll(filepath.Dir(out), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(out, []byte(svg(m.View().Content, 62)), 0o644); err != nil {
			t.Fatal(err)
		}
	}
}

// logo reads the logo's pixels back out of its picture.
func logo(t *testing.T) image.Image {
	data, err := os.ReadFile(filepath.Join("..", "..", "docs", "images", "logo.svg"))
	if err != nil {
		t.Fatal(err)
	}
	img := image.NewNRGBA(image.Rect(0, 0, 16, 16))
	paint := func(r image.Rectangle, hex string) {
		n, err := strconv.ParseUint(hex, 16, 32)
		if err != nil {
			t.Fatal(err)
		}
		draw.Draw(img, r, image.NewUniform(color.NRGBA{uint8(n >> 16), uint8(n >> 8), uint8(n), 255}), image.Point{}, draw.Src)
	}
	back := regexp.MustCompile(`rx="2" fill="#([0-9a-f]{6})"`).FindSubmatch(data)
	paint(img.Bounds(), string(back[1]))
	for _, m := range regexp.MustCompile(`<rect x="(\d+)" y="(\d+)" width="1" height="1" fill="#([0-9a-f]{6})"`).FindAllSubmatch(data, -1) {
		x, _ := strconv.Atoi(string(m[1]))
		y, _ := strconv.Atoi(string(m[2]))
		paint(image.Rect(x, y, x+1, y+1), string(m[3]))
	}
	return img
}

var sgr = regexp.MustCompile("\x1b\\[([0-9;]*)m")

// svg draws styled terminal text in a window. Every run of text is pinned to
// its column, so it lines up whichever font the reader has.
func svg(screen string, columns int) string {
	const cw, lh, pad, bar = 8.4, 20.0, 14.0, 34.0
	lines := strings.Split(strings.TrimRight(screen, "\n "), "\n")
	w, h := float64(columns)*cw+2*pad, float64(len(lines))*lh+bar+2*pad
	var b strings.Builder
	fmt.Fprintf(&b, `<svg xmlns="http://www.w3.org/2000/svg" width="%.0f" height="%.0f" viewBox="0 0 %.0f %.0f" font-family="ui-monospace, SFMono-Regular, Menlo, Consolas, 'DejaVu Sans Mono', monospace" font-size="14">`+"\n", w, h, w, h)
	fmt.Fprintf(&b, `<rect x=".5" y=".5" width="%.0f" height="%.0f" rx="10" fill="#0d1117" stroke="#30363d"/>`+"\n", w-1, h-1)
	for i, c := range []string{"#ff5f57", "#febc2e", "#28c840"} {
		fmt.Fprintf(&b, `<circle cx="%d" cy="18" r="6" fill="%s"/>`+"\n", 20+i*20, c)
	}
	colors := map[string]string{"31": "#ff7b72", "32": "#56d364", "33": "#e3b341", "36": "#56d4dd"}
	for row, line := range lines {
		col, y := 0, bar+pad+float64(row)*lh+14
		fill, back, isBold, isDim := "#e6edf3", "", false, false
		// pixels draws half blocks as rectangles, which leave no gaps.
		pixels := func(x int, text string) {
			top := bar + pad + float64(row)*lh
			for i, r := range []rune(text) {
				at := top
				if r == '▄' {
					at += lh / 2
				}
				fmt.Fprintf(&b, `<rect x="%.1f" y="%.0f" width="%.1f" height="%.0f" fill="%s" shape-rendering="crispEdges"/>`+"\n", pad+float64(x+i)*cw, at, cw, lh/2, fill)
				if r == '▀' && back != "" {
					fmt.Fprintf(&b, `<rect x="%.1f" y="%.0f" width="%.1f" height="%.0f" fill="%s" shape-rendering="crispEdges"/>`+"\n", pad+float64(x+i)*cw, top+lh/2, cw, lh/2, back)
				}
			}
		}
		draw := func(text string) {
			full := ansi.StringWidth(text)
			body := strings.TrimLeft(text, " ")
			x := col + full - ansi.StringWidth(body)
			body = strings.TrimRight(body, " ")
			col += full
			if body == "" {
				return
			}
			if strings.Trim(body, "▀▄") == "" {
				pixels(x, body)
				return
			}
			f := fill
			if isDim {
				f = "#8b949e"
			}
			weight := ""
			if isBold {
				weight = ` font-weight="bold"`
			}
			fmt.Fprintf(&b, `<text x="%.1f" y="%.0f" fill="%s"%s textLength="%.1f" lengthAdjust="spacingAndGlyphs" xml:space="preserve">%s</text>`+"\n",
				pad+float64(x)*cw, y, f, weight, float64(ansi.StringWidth(body))*cw, html.EscapeString(body))
		}
		at := 0
		for _, m := range sgr.FindAllStringSubmatchIndex(line, -1) {
			draw(ansi.Strip(line[at:m[0]]))
			at = m[1]
			codes := strings.Split(line[m[2]:m[3]], ";")
			for i := 0; i < len(codes); i++ {
				switch code := codes[i]; {
				case code == "" || code == "0":
					fill, back, isBold, isDim = "#e6edf3", "", false, false
				case code == "1":
					isBold = true
				case code == "2":
					isDim = true
				case (code == "38" || code == "48") && i+4 < len(codes):
					var rgb [3]int
					for j := range rgb {
						rgb[j], _ = strconv.Atoi(codes[i+2+j])
					}
					hex := fmt.Sprintf("#%02x%02x%02x", rgb[0], rgb[1], rgb[2])
					if code == "38" {
						fill = hex
					} else {
						back = hex
					}
					i += 4
				case colors[code] != "":
					fill = colors[code]
				}
			}
		}
		draw(ansi.Strip(line[at:]))
	}
	b.WriteString("</svg>\n")
	return b.String()
}
