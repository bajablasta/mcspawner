package fetch

import (
	"context"
	"crypto/sha512"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"slices"
	"strings"
	"time"
	"unicode"

	"mcspawner/internal/store"
)

var modrinth = "https://api.modrinth.com/v2" // changed by tests

// Whether a mod is any use on one side: the server's or the player's.
const (
	Required    = "required"
	Optional    = "optional"
	Unsupported = "unsupported"
)

// ModInfo describes a mod on Modrinth. Client and Server are one of the above,
// or "unknown" if its author hasn't said.
type ModInfo struct {
	ID, Title, About, Author string
	Downloads                int
	Client, Server           string
}

// Found is one page of search results. Nothing that matches is left out
// without a reason, since a missing mod would look like a broken search.
type Found struct {
	Mods    []ModInfo // can be added
	Players []ModInfo // only do something in a player's own game
	Others  []OtherMod
	Total   int // of Mods and Players, on every page
	Next    int // where the next page starts, or 0
	Packs   int // how many modpacks match too, on the first page of a search for mods
}

// OtherMod matches the search but not the world.
type OtherMod struct {
	ModInfo
	Why string
}

const modPage = 50

type hit struct {
	ProjectID   string `json:"project_id"`
	Title       string
	Description string
	Author      string
	Downloads   int
	ClientSide  string `json:"client_side"`
	ServerSide  string `json:"server_side"`
	Categories  []string
	Versions    []string
}

func (h hit) info() ModInfo {
	return ModInfo{h.ProjectID, plainText(h.Title), plainText(h.Description), plainText(h.Author), h.Downloads, h.ClientSide, h.ServerSide}
}

// plainText keeps what other people wrote from controlling the terminal.
func plainText(s string) string {
	s = strings.Map(func(r rune) rune {
		if unicode.IsControl(r) || unicode.Is(unicode.Cf, r) {
			return ' '
		}
		return r
	}, s)
	return strings.Join(strings.Fields(s), " ")
}

func searchModrinth(ctx context.Context, query string, facets [][]string, limit, offset int) (hits []hit, total int, err error) {
	f, _ := json.Marshal(facets)
	q := url.Values{"query": {query}, "facets": {string(f)}, "limit": {fmt.Sprint(limit)}, "offset": {fmt.Sprint(offset)}}
	if query == "" {
		q.Set("index", "downloads")
	}
	var r struct {
		Hits  []hit
		Total int `json:"total_hits"`
	}
	err = getJSON(ctx, modrinth+"/search?"+q.Encode(), &r)
	return r.Hits, r.Total, err
}

// SearchMods finds Fabric mods for a Minecraft version. An empty query lists
// the most popular.
func SearchMods(ctx context.Context, query, game string, offset int) (Found, error) {
	packs := make(chan int, 1)
	go func() {
		n := 0
		if offset == 0 { // without them, the search still works
			_, n, _ = searchModrinth(ctx, query, fits("modpack", game), 1, 0)
		}
		packs <- n
	}()
	f, err := search(ctx, "mod", query, game, offset)
	f.Packs = <-packs
	return f, err
}

// SearchPacks finds Fabric modpacks, for any Minecraft version if game is empty.
func SearchPacks(ctx context.Context, query, game string, offset int) (Found, error) {
	return search(ctx, "modpack", query, game, offset)
}

func fits(kind, game string) [][]string {
	f := [][]string{{"project_type:" + kind}, {"categories:fabric"}}
	if game != "" {
		f = append(f, []string{"versions:" + game})
	}
	return f
}

func search(ctx context.Context, kind, query, game string, offset int) (Found, error) {
	var f Found
	type reply struct {
		hits []hit
		err  error
	}
	// The best matches of any kind, to explain why one isn't in the list.
	any := make(chan reply, 1)
	if query != "" && offset == 0 {
		go func() {
			hits, _, err := searchModrinth(ctx, query, [][]string{{"project_type:" + kind}}, 10, 0)
			any <- reply{hits, err}
		}()
	} else {
		any <- reply{}
	}
	hits, total, err := searchModrinth(ctx, query, fits(kind, game), modPage, offset)
	if err != nil {
		return f, err
	}
	f.Total = total
	if next := offset + len(hits); len(hits) > 0 && next < total {
		f.Next = next
	}
	for _, h := range hits {
		if h.ServerSide == Unsupported {
			f.Players = append(f.Players, h.info())
		} else {
			f.Mods = append(f.Mods, h.info())
		}
	}
	best := <-any
	if best.err != nil {
		return f, best.err
	}
	for _, h := range best.hits {
		why := ""
		switch {
		case !slices.Contains(h.Categories, "fabric"):
			why = "not made for Fabric"
		case game != "" && !slices.Contains(h.Versions, game):
			why = "not made for " + game
		default:
			continue // it's in the list, or further down
		}
		f.Others = append(f.Others, OtherMod{h.info(), why})
	}
	return f, nil
}

// ModVersion is one published version of a mod.
type ModVersion struct {
	ID           string
	ProjectID    string    `json:"project_id"`
	Number       string    `json:"version_number"`
	Type         string    `json:"version_type"` // release, beta or alpha
	Published    time.Time `json:"date_published"`
	Loaders      []string
	GameVersions []string `json:"game_versions"`
	Dependencies []struct {
		VersionID string `json:"version_id"`
		ProjectID string `json:"project_id"`
		FileName  string `json:"file_name"`
		Type      string `json:"dependency_type"`
	}
	Files []modFile
}

type modFile struct {
	Hashes        struct{ SHA512 string }
	URL, Filename string
	Primary       bool
	Size          int64
}

func (v ModVersion) fits(game string) bool {
	return slices.Contains(v.Loaders, "fabric") && slices.Contains(v.GameVersions, game)
}

// ModVersions lists the Fabric versions of a mod or modpack, newest first. If
// game is empty, they can be for any Minecraft version.
func ModVersions(ctx context.Context, project, game string) ([]ModVersion, error) {
	q := url.Values{"loaders": {`["fabric"]`}}
	if game != "" {
		q.Set("game_versions", `["`+game+`"]`)
	}
	var list []ModVersion
	if err := getJSON(ctx, modrinth+"/project/"+url.PathEscape(project)+"/version?"+q.Encode(), &list); err != nil {
		return nil, err
	}
	slices.SortStableFunc(list, func(a, b ModVersion) int { return b.Published.Compare(a.Published) })
	return list, nil
}

// newest prefers a full release over betas.
func newest(list []ModVersion) (ModVersion, bool) {
	for _, v := range list {
		if v.Type == "release" {
			return v, true
		}
	}
	if len(list) == 0 {
		return ModVersion{}, false
	}
	return list[0], true
}

type project struct {
	ID, Title, Description string
	Downloads              int
	ClientSide             string `json:"client_side"`
	ServerSide             string `json:"server_side"`
}

func (p project) info() ModInfo {
	return ModInfo{ID: p.ID, Title: plainText(p.Title), About: plainText(p.Description), Downloads: p.Downloads, Client: p.ClientSide, Server: p.ServerSide}
}

func modInfo(ctx context.Context, id string) (ModInfo, error) {
	var p project
	err := getJSON(ctx, modrinth+"/project/"+url.PathEscape(id), &p)
	if errors.Is(err, errNotFound) {
		return ModInfo{}, fmt.Errorf("no mod called %q on Modrinth", id)
	}
	return p.info(), err
}

// Plan is what adding a mod comes down to.
type Plan struct {
	Info     ModInfo
	Mod      store.Mod
	Extra    []store.Mod // what else has to be added or turned back on
	Missing  []string    // needed too, but not something Modrinth has
	Versions []ModVersion
}

// PlanMod works out which files a mod needs, given the mods a world has. With
// no version it takes the newest release.
func PlanMod(ctx context.Context, have []store.Mod, project, version, game string) (Plan, error) {
	var p Plan
	var err error
	if p.Info, err = modInfo(ctx, project); err != nil {
		return p, err
	}
	if p.Versions, err = ModVersions(ctx, p.Info.ID, game); err != nil {
		return p, err
	}
	chosen, ok := newest(p.Versions)
	if version != "" {
		i := slices.IndexFunc(p.Versions, func(v ModVersion) bool { return v.ID == version || v.Number == version })
		if ok = i >= 0; ok {
			chosen = p.Versions[i]
		}
	}
	if !ok {
		if version != "" && len(p.Versions) > 0 {
			return p, fmt.Errorf("%s has no version %s for Fabric on Minecraft %s", p.Info.Title, version, game)
		}
		return p, fmt.Errorf("%s has no version for Fabric on Minecraft %s", p.Info.Title, game)
	}
	if p.Mod, err = asMod(p.Info, chosen); err != nil {
		return p, err
	}

	// Follow what it needs, and what those need, until there's nothing new.
	seen := map[string]bool{p.Info.ID: true}
	needs := func(parent int, project string) { // parent is a place in Extra, or -1
		m := &p.Mod
		if parent >= 0 {
			m = &p.Extra[parent]
		}
		if !slices.Contains(m.Needs, project) {
			m.Needs = append(m.Needs, project)
		}
	}
	var turnOn func(project string) // one that's here already, and what it needs
	turnOn = func(project string) {
		i := slices.IndexFunc(have, func(m store.Mod) bool { return m.Project == project })
		if i < 0 {
			return
		}
		if have[i].Off {
			on := have[i]
			on.Off = false
			p.Extra = append(p.Extra, on)
		}
		for _, id := range have[i].Needs {
			if !seen[id] && slices.ContainsFunc(have, func(m store.Mod) bool { return m.Project == id }) {
				seen[id] = true
				turnOn(id)
			}
		}
	}
	type step struct {
		ModVersion
		at int
	}
	queue := []step{{chosen, -1}}
	for len(queue) > 0 {
		v := queue[0]
		queue = queue[1:]
		for _, d := range v.Dependencies {
			if d.Type != Required {
				continue
			}
			var exact ModVersion
			if d.VersionID != "" {
				if err := getJSON(ctx, modrinth+"/version/"+url.PathEscape(d.VersionID), &exact); err != nil && !errors.Is(err, errNotFound) {
					return p, err
				}
				if d.ProjectID == "" {
					d.ProjectID = exact.ProjectID
				}
			}
			if d.ProjectID == "" {
				p.Missing = append(p.Missing, plainText(d.FileName))
				continue
			}
			needs(v.at, d.ProjectID)
			if seen[d.ProjectID] {
				continue
			}
			seen[d.ProjectID] = true
			if slices.ContainsFunc(have, func(m store.Mod) bool { return m.Project == d.ProjectID }) {
				turnOn(d.ProjectID)
				continue
			}
			info, err := modInfo(ctx, d.ProjectID)
			if err != nil {
				return p, err
			}
			if !exact.fits(game) {
				list, err := ModVersions(ctx, d.ProjectID, game)
				if err != nil {
					return p, err
				}
				if exact, ok = newest(list); !ok {
					return p, fmt.Errorf("%s needs %s, which has no version for Fabric on Minecraft %s", p.Info.Title, info.Title, game)
				}
			}
			m, err := asMod(info, exact)
			if err != nil {
				return p, err
			}
			m.Auto = true
			p.Extra = append(p.Extra, m)
			queue = append(queue, step{exact, len(p.Extra) - 1})
		}
	}
	return p, conflicts(have, append([]store.Mod{p.Mod}, p.Extra...))
}

func conflicts(have, add []store.Mod) error {
	for _, a := range add {
		for _, b := range slices.Concat(add, have) {
			if a.Project != b.Project && !b.Off && (slices.Contains(a.Breaks, b.Project) || slices.Contains(b.Breaks, a.Project)) {
				return fmt.Errorf("%s doesn't work together with %s", a.Title, b.Title)
			}
		}
	}
	return nil
}

func asMod(info ModInfo, v ModVersion) (store.Mod, error) {
	m := v.mod(info)
	if len(v.Files) == 0 {
		return m, fmt.Errorf("%s %s has no file", m.Title, m.Number)
	}
	f := v.file()
	m.File, m.URL, m.SHA512, m.Size = f.Filename, f.URL, strings.ToLower(f.Hashes.SHA512), f.Size
	return m, m.Check()
}

// mod is everything but the file.
func (v ModVersion) mod(info ModInfo) store.Mod {
	m := store.Mod{Project: info.ID, Title: info.Title, Version: v.ID, Number: plainText(v.Number), Client: info.Client}
	for _, d := range v.Dependencies {
		switch {
		case d.ProjectID == "":
		case d.Type == Required:
			m.Needs = append(m.Needs, d.ProjectID)
		case d.Type == "incompatible" && d.VersionID == "": // Fabric checks single versions itself
			m.Breaks = append(m.Breaks, d.ProjectID)
		}
	}
	return m
}

// EnsureMods downloads any of these mods that aren't here yet.
func EnsureMods(ctx context.Context, s store.Store, mods []store.Mod, report Progress) error {
	for _, m := range mods {
		if err := m.Check(); err != nil {
			return err
		}
		dest := s.ModFile(m)
		if m.URL == "" && !exists(dest) {
			from := "its modpack"
			if m.Pack != nil {
				from = m.Pack.Title
			}
			return fmt.Errorf("the file for %s is gone, and it only comes inside %s; add that again", m.Title, from)
		}
		if err := shared(ctx, dest, report, func() error {
			return download(ctx, m.URL, dest, sha512.New(), m.SHA512, "Downloading "+m.Title, report)
		}); err != nil {
			return fmt.Errorf("%s: %w", m.Title, err)
		}
	}
	return nil
}
