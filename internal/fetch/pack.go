package fetch

import (
	"archive/zip"
	"bytes"
	"context"
	"crypto/sha512"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"strings"

	"mcspawner/internal/store"
)

// Pack is a modpack that has been downloaded and unpacked.
type Pack struct {
	Ref          store.Pack
	Game, Loader string      // the Minecraft and Fabric versions it's made for
	Mods         []store.Mod // the ones a server needs
	Players      int         // how many were left out because only players need them
	Files        string      // folder with its other files
	dir          string
	left         []packMod // the ones left out that may still turn out to be needed
}

// Close removes what was unpacked.
func (p *Pack) Close() { os.RemoveAll(p.dir) }

// packHosts are where a modpack's files may come from, by Modrinth's rules.
var packHosts = []string{"cdn.modrinth.com", "github.com", "raw.githubusercontent.com", "gitlab.com"}

const (
	maxPackIndex = 32 << 20
	maxPackFiles = 4 << 30 // unpacked
)

type packIndex struct {
	Files []packFile
	Needs map[string]string `json:"dependencies"`
}

type packFile struct {
	Path      string
	Hashes    struct{ SHA512 string }
	Env       struct{ Client, Server string }
	Downloads []string
	FileSize  int64
}

// packMod is a mod in a modpack, before it's decided whether a server needs it.
type packMod struct {
	mod     store.Mod
	info    ModInfo
	refused bool   // the modpack itself says it isn't for servers
	file    string // where it was unpacked, if it came inside the modpack
}

// A dash would be mixed up with the one in a world's version, see store.World.
var loaderRe = regexp.MustCompile(`^[0-9A-Za-z][0-9A-Za-z.+]*$`)

// PackPlan is a modpack that could be added, and its other versions.
type PackPlan struct {
	Info     ModInfo
	Version  ModVersion
	Versions []ModVersion
}

// PlanPack looks up a version of a modpack, as OpenPack does, without
// downloading it.
func PlanPack(ctx context.Context, project, version, game string) (p PackPlan, err error) {
	if p.Info, err = modInfo(ctx, project); err != nil {
		return p, err
	}
	if p.Versions, err = ModVersions(ctx, p.Info.ID, game); err != nil {
		return p, err
	}
	var ok bool
	p.Version, ok = newest(p.Versions)
	if version != "" {
		i := slices.IndexFunc(p.Versions, func(v ModVersion) bool { return v.ID == version || v.Number == version })
		if ok = i >= 0; ok {
			p.Version = p.Versions[i]
		}
	}
	if !ok {
		what := "version"
		if version != "" {
			what += " " + version
		}
		if game != "" {
			game = " on Minecraft " + game
		}
		return p, fmt.Errorf("%s has no %s for Fabric%s", p.Info.Title, what, game)
	}
	if len(p.Version.Files) == 0 || !strings.HasSuffix(strings.ToLower(p.Version.file().Filename), ".mrpack") {
		return p, fmt.Errorf("%s isn't a modpack", p.Info.Title)
	}
	return p, nil
}

// NewerPack finds the newest release of a modpack for a Minecraft version, if
// it came out after the given version.
func NewerPack(ctx context.Context, project, version, game string) (v ModVersion, found bool, err error) {
	list, err := ModVersions(ctx, project, game)
	if err != nil {
		return v, false, err
	}
	have := slices.IndexFunc(list, func(v ModVersion) bool { return v.ID == version })
	at := slices.IndexFunc(list, func(v ModVersion) bool { return v.Type == "release" })
	if at < 0 || have < 0 || at >= have {
		return v, false, nil
	}
	return list[at], true, nil
}

// OpenPack downloads a version of a modpack, or the newest release if version
// is empty. If game isn't empty, it has to be for that Minecraft version. The
// mods themselves are left to Fetch.
func OpenPack(ctx context.Context, s store.Store, project, version, game string, report Progress) (_ *Pack, err error) {
	plan, err := PlanPack(ctx, project, version, game)
	if err != nil {
		return nil, err
	}
	info, v := plan.Info, plan.Version
	f := v.file()
	p := &Pack{Ref: store.Pack{Project: info.ID, Title: info.Title, Version: v.ID, Number: plainText(v.Number)}}
	if p.dir, err = s.PackDir(); err != nil {
		return nil, err
	}
	defer func() {
		if err != nil {
			p.Close()
		}
	}()
	archive := filepath.Join(p.dir, "pack.zip")
	if err := download(ctx, f.URL, archive, sha512.New(), f.Hashes.SHA512, "Downloading "+info.Title, report); err != nil {
		return nil, err
	}
	report("Unpacking " + info.Title)
	index, jars, err := p.unpack(archive)
	if err != nil {
		return nil, err
	}
	p.Game, p.Loader = index.Needs["minecraft"], index.Needs["fabric-loader"]
	if !loaderRe.MatchString(p.Loader) || p.Game == "" {
		return nil, fmt.Errorf("%s %s isn't made for Fabric", info.Title, p.Ref.Number)
	}
	if game != "" && p.Game != game {
		return nil, fmt.Errorf("%s %s is for Minecraft %s, not %s", info.Title, p.Ref.Number, p.Game, game)
	}
	mods, err := p.sort(ctx, index, jars, report)
	if err != nil {
		return nil, err
	}
	return p, p.choose(s, mods)
}

func (v ModVersion) file() modFile {
	return v.Files[max(0, slices.IndexFunc(v.Files, func(f modFile) bool { return f.Primary }))]
}

// unpack puts a modpack's own files in p.Files and any mods in it elsewhere.
func (p *Pack) unpack(archive string) (index packIndex, jars map[string]string, err error) {
	p.Files = filepath.Join(p.dir, "files")
	if err := os.Mkdir(p.Files, 0o755); err != nil {
		return index, nil, err
	}
	r, err := zip.OpenReader(archive)
	if err != nil {
		return index, nil, fmt.Errorf("%s couldn't be opened: %w", p.Ref.Title, err)
	}
	defer r.Close()
	at := slices.IndexFunc(r.File, func(f *zip.File) bool { return f.Name == "modrinth.index.json" })
	if at < 0 || r.File[at].UncompressedSize64 > maxPackIndex {
		return index, nil, fmt.Errorf("%s isn't a modpack this can read", p.Ref.Title)
	}
	in, err := r.File[at].Open()
	if err != nil {
		return index, nil, err
	}
	err = json.NewDecoder(io.LimitReader(in, maxPackIndex)).Decode(&index)
	in.Close()
	if err != nil {
		return index, nil, fmt.Errorf("%s has a damaged list of mods: %w", p.Ref.Title, err)
	}
	jars = map[string]string{}
	left := int64(maxPackFiles)
	for _, from := range []string{"overrides/", "server-overrides/"} { // the server's own win
		for _, f := range r.File {
			name, ok := strings.CutPrefix(f.Name, from)
			if !ok || !f.Mode().IsRegular() {
				continue
			}
			dest := ""
			if jar, ok := modJar(name); ok {
				dest = filepath.Join(p.dir, fmt.Sprintf("mod-%d.jar", len(jars)))
				if old := jars[jar]; old != "" {
					dest = old
				}
				jars[jar] = dest
			} else if rel, ok := store.PackPath(name); ok {
				dest = filepath.Join(p.Files, rel)
			} else {
				continue
			}
			n, err := unpackTo(f, dest, left)
			if err != nil {
				return index, nil, err
			}
			left -= n
		}
	}
	return index, jars, nil
}

func unpackTo(f *zip.File, dest string, most int64) (int64, error) {
	if err := os.MkdirAll(filepath.Dir(dest), 0o755); err != nil {
		return 0, err
	}
	in, err := f.Open()
	if err != nil {
		return 0, err
	}
	defer in.Close()
	out, err := os.Create(dest)
	if err != nil {
		return 0, err
	}
	n, err := io.Copy(out, io.LimitReader(in, most+1))
	if err == nil && n > most {
		err = errors.New("the modpack is too big")
	}
	return n, errors.Join(err, out.Close())
}

// modJar gives the file name of a mod directly in the mods folder.
func modJar(name string) (string, bool) {
	dir, file := path.Split(name)
	return file, dir == "mods/" && strings.HasSuffix(strings.ToLower(file), ".jar")
}

// sort looks up every mod in a modpack, and downloads its other files.
func (p *Pack) sort(ctx context.Context, index packIndex, jars map[string]string, report Progress) ([]packMod, error) {
	var mods []packMod
	for _, f := range index.Files {
		refused := f.Env.Server == Unsupported
		jar, isMod := modJar(f.Path)
		rel, isFile := store.PackPath(f.Path)
		if !isMod && (refused || !isFile) {
			continue
		}
		// What comes inside the modpack replaces what it downloads.
		if _, inside := jars[jar]; isMod && inside {
			continue
		}
		if _, err := os.Stat(filepath.Join(p.Files, rel)); !isMod && err == nil {
			continue
		}
		from := ""
		for _, d := range f.Downloads {
			if u, err := url.Parse(d); err == nil && u.Scheme == "https" && slices.Contains(packHosts, u.Host) {
				from = d
				break
			}
		}
		if from == "" {
			return nil, fmt.Errorf("%s wants to download %s from somewhere modpacks aren't allowed to", p.Ref.Title, plainText(path.Base(f.Path)))
		}
		sum := strings.ToLower(f.Hashes.SHA512)
		if isMod {
			mods = append(mods, packMod{mod: store.Mod{File: jar, URL: from, SHA512: sum, Size: f.FileSize}, refused: refused})
			continue
		}
		if err := download(ctx, from, filepath.Join(p.Files, rel), sha512.New(), sum, "Downloading "+plainText(path.Base(f.Path)), report); err != nil {
			return nil, err
		}
	}
	for jar, file := range jars {
		sum, size, err := hashFile(file)
		if err != nil {
			return nil, err
		}
		mods = append(mods, packMod{mod: store.Mod{File: jar, SHA512: sum, Size: size}, file: file})
	}
	if len(mods) == 0 {
		return nil, fmt.Errorf("%s has no mods in it", p.Ref.Title)
	}
	report("Looking up the mods in " + p.Ref.Title)
	return mods, identify(ctx, mods)
}

func hashFile(file string) (string, int64, error) {
	f, err := os.Open(file)
	if err != nil {
		return "", 0, err
	}
	defer f.Close()
	h := sha512.New()
	n, err := io.Copy(h, f)
	return hex.EncodeToString(h.Sum(nil)), n, err
}

// identify finds out which mods these files are. Ones that Modrinth doesn't
// have go by their file name.
func identify(ctx context.Context, mods []packMod) error {
	var sums []string
	for _, m := range mods {
		sums = append(sums, m.mod.SHA512)
	}
	found := map[string]ModVersion{}
	if err := postJSON(ctx, modrinth+"/version_files", map[string]any{"hashes": sums, "algorithm": "sha512"}, &found); err != nil {
		return err
	}
	var ids []string
	for _, v := range found {
		if !slices.Contains(ids, v.ProjectID) {
			ids = append(ids, v.ProjectID)
		}
	}
	slices.Sort(ids)
	infos := map[string]ModInfo{}
	for some := range slices.Chunk(ids, 100) {
		b, _ := json.Marshal(some)
		var list []project
		if err := getJSON(ctx, modrinth+"/projects?"+url.Values{"ids": {string(b)}}.Encode(), &list); err != nil {
			return err
		}
		for _, p := range list {
			infos[p.ID] = p.info()
		}
	}
	seen := map[string]bool{}
	for i := range mods {
		m := &mods[i]
		file := m.mod
		v, known := found[file.SHA512]
		if known = known && !seen[v.ProjectID] && infos[v.ProjectID].ID != ""; known {
			m.info = infos[v.ProjectID]
			for _, f := range v.Files { // one that came inside the modpack can be downloaded too
				if file.URL == "" && strings.EqualFold(f.Hashes.SHA512, file.SHA512) {
					file.URL = f.URL
				}
			}
			m.mod = v.mod(m.info)
			m.mod.File, m.mod.URL, m.mod.SHA512, m.mod.Size = file.File, file.URL, file.SHA512, file.Size
		} else {
			m.mod.Title = plainText(file.File[:len(file.File)-len(".jar")])
			m.mod.Project = "file-" + file.SHA512[:min(20, len(file.SHA512))]
		}
		if err := m.mod.Check(); err != nil {
			return err
		}
		seen[m.mod.Project] = true
	}
	return nil
}

// choose keeps the mods that a server needs. Authors often forget to mark the
// ones that are only for players, so Modrinth's word counts as well, unless
// another mod can't do without it.
func (p *Pack) choose(s store.Store, mods []packMod) error {
	keep := map[string]bool{}
	for _, m := range mods {
		if !m.refused && m.info.Server != Unsupported {
			keep[m.mod.Project] = true
		}
	}
	for changed := true; changed; {
		changed = false
		for _, m := range mods {
			if !keep[m.mod.Project] {
				continue
			}
			for _, o := range mods {
				if !o.refused && !keep[o.mod.Project] && slices.Contains(m.mod.Needs, o.mod.Project) {
					keep[o.mod.Project], changed = true, true
				}
			}
		}
	}
	for _, m := range mods {
		if !keep[m.mod.Project] {
			p.Players++
			p.left = append(p.left, m)
			continue
		}
		if m.file != "" {
			if err := s.KeepMod(m.mod, m.file); err != nil {
				return err
			}
		}
		m.mod.Pack = &p.Ref
		p.Mods = append(p.Mods, m.mod)
	}
	p.tidy()
	if len(p.Mods) == 0 {
		return fmt.Errorf("%s only has mods for players' own games, so there's nothing to add to a server", p.Ref.Title)
	}
	return nil
}

func (p *Pack) tidy() {
	slices.SortFunc(p.Mods, func(a, b store.Mod) int { return strings.Compare(strings.ToLower(a.Title), strings.ToLower(b.Title)) })
}

// Fetch downloads the modpack's mods. Some modpacks say that only players need
// a mod when others can't start without it, or the other way round, so what
// the mods themselves say decides.
func (p *Pack) Fetch(ctx context.Context, s store.Store, report Progress) error {
	if err := EnsureMods(ctx, s, p.Mods, report); err != nil {
		return err
	}
	var kept, left []checkedMod
	for _, m := range p.Mods {
		kept = append(kept, checkedMod{packMod{mod: m, file: s.ModFile(m)}, readMod(s.ModFile(m))})
	}
	for _, id := range missing(kept) {
		if len(p.left) == 0 || len(left) > 0 {
			break
		}
		report("Looking for " + plainText(id))
		for i, m := range p.left {
			if m.file == "" {
				m.file = filepath.Join(p.dir, fmt.Sprintf("left-%d.jar", i))
				if download(ctx, m.mod.URL, m.file, sha512.New(), m.mod.SHA512, "Checking "+m.mod.Title, report) != nil {
					continue // if it was needed after all, Fabric will say so
				}
			}
			left = append(left, checkedMod{m, readMod(m.file)})
		}
	}
	total := len(p.Mods) + p.Players
	kept = settle(kept, left)
	p.Mods = nil
	for _, m := range kept {
		if err := s.KeepMod(m.mod, m.file); err != nil {
			return err
		}
		m.mod.Pack = &p.Ref
		p.Mods = append(p.Mods, m.mod)
	}
	p.Players = total - len(p.Mods)
	p.tidy()
	return nil
}

type checkedMod struct {
	packMod
	modDetails
}

// missing lists what these mods need that none of them has.
func missing(mods []checkedMod) (ids []string) {
	here := map[string]bool{}
	for _, m := range mods {
		for _, id := range m.ids {
			here[id] = here[id] || !m.players
		}
	}
	for _, m := range mods {
		for _, id := range m.needs {
			if !m.players && !here[id] && !slices.Contains(ids, id) {
				ids = append(ids, id)
			}
		}
	}
	return ids
}

// settle moves mods between the two lists until the kept ones have what they
// need. Mods that need one that only loads in a player's game are no use to a
// server either. Whatever nothing has is left for Fabric to explain.
func settle(kept, left []checkedMod) []checkedMod {
	forPlayers := map[string]bool{}
	for _, m := range slices.Concat(kept, left) {
		for _, id := range m.ids {
			forPlayers[id] = forPlayers[id] || m.players
		}
	}
	kept = slices.DeleteFunc(kept, func(m checkedMod) bool { return m.players })
	left = slices.DeleteFunc(left, func(m checkedMod) bool { return m.players })
	for {
		ids := missing(kept)
		n := 0
		left = slices.DeleteFunc(left, func(m checkedMod) bool {
			if !slices.ContainsFunc(m.ids, func(id string) bool { return slices.Contains(ids, id) }) {
				return false
			}
			kept = append(kept, m)
			n++
			return true
		})
		if n > 0 {
			continue
		}
		kept = slices.DeleteFunc(kept, func(m checkedMod) bool {
			if !slices.ContainsFunc(m.needs, func(id string) bool { return forPlayers[id] && slices.Contains(ids, id) }) {
				return false
			}
			for _, id := range m.ids {
				forPlayers[id] = true
			}
			n++
			return true
		})
		if n == 0 {
			return kept
		}
	}
}

// modDetails is what a mod says about itself.
type modDetails struct {
	ids     []string // its own, and those of the mods inside it
	needs   []string
	loader  string // the oldest Fabric it works with, if it says so
	players bool   // Fabric won't load it on a server
}

// NeedsLoader is the oldest Fabric that works with all of these mods, or empty
// if they don't say.
func NeedsLoader(s store.Store, mods []store.Mod) (oldest string) {
	for _, m := range mods {
		if l := readMod(s.ModFile(m)).loader; NewerLoader(l, oldest) {
			oldest = l
		}
	}
	return oldest
}

var atLeastRe = regexp.MustCompile(`^\s*(?:>=|~|\^)\s*([0-9][0-9.]*)`)

// atLeast reads the lower end of a range of versions. A list means that any one
// of them will do.
func atLeast(rule json.RawMessage) string {
	var any []string
	if json.Unmarshal(rule, &any) != nil {
		any = make([]string, 1)
		json.Unmarshal(rule, &any[0])
	}
	lowest := ""
	for i, one := range any {
		found := atLeastRe.FindStringSubmatch(one)
		if found == nil {
			return ""
		}
		if i == 0 || NewerLoader(lowest, found[1]) {
			lowest = found[1]
		}
	}
	return lowest
}

// readMod gives nothing for a file it can't read, which Fabric will then
// complain about by itself.
func readMod(file string) modDetails {
	r, err := zip.OpenReader(file)
	if err != nil {
		return modDetails{}
	}
	defer r.Close()
	return readModIn(&r.Reader, 0)
}

const maxInnerMod = 64 << 20

func readModIn(r *zip.Reader, depth int) (d modDetails) {
	read := func(name string) []byte {
		i := slices.IndexFunc(r.File, func(f *zip.File) bool { return f.Name == name })
		if i < 0 || r.File[i].UncompressedSize64 > maxInnerMod {
			return nil
		}
		f, err := r.File[i].Open()
		if err != nil {
			return nil
		}
		defer f.Close()
		b, _ := io.ReadAll(io.LimitReader(f, maxInnerMod))
		return b
	}
	var info struct {
		ID          string
		Environment string
		Provides    []string
		Depends     map[string]json.RawMessage
		Jars        []struct{ File string }
	}
	text := bytes.Map(func(r rune) rune { // some have line breaks where JSON doesn't allow them
		if r < ' ' {
			return ' '
		}
		return r
	}, read("fabric.mod.json"))
	json.Unmarshal(text, &info)
	if info.ID == "" {
		return d
	}
	d.ids = append(info.Provides, info.ID)
	d.players = info.Environment == "client"
	d.loader = atLeast(info.Depends["fabricloader"])
	for id := range info.Depends {
		switch id {
		case "minecraft", "java", "fabricloader", "mixinextras": // always there
		default:
			d.needs = append(d.needs, id)
		}
	}
	if depth < 4 {
		for _, j := range info.Jars {
			b := read(j.File)
			if inner, err := zip.NewReader(bytes.NewReader(b), int64(len(b))); err == nil {
				if in := readModIn(inner, depth+1); !in.players {
					d.ids = append(d.ids, in.ids...)
				}
			}
		}
	}
	return d
}

// NewerLoader reports whether Fabric version a is newer than b.
func NewerLoader(a, b string) bool {
	return slices.Compare(numbers(a), numbers(b)) > 0
}

func numbers(version string) (out []int) {
	version, _, _ = strings.Cut(version, "+")
	for _, part := range strings.Split(version, ".") {
		n := 0
		fmt.Sscan(part, &n)
		out = append(out, n)
	}
	return out
}
