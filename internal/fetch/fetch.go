// Package fetch downloads Minecraft servers from Mojang and Java from Adoptium,
// checking every file against its published checksum.
package fetch

import (
	"bytes"
	"context"
	"crypto/sha1"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"hash"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"time"

	"mcspawner/internal/store"
)

const manifestURL = "https://piston-meta.mojang.com/mc/game/version_manifest_v2.json"

// Progress receives short status lines such as "Downloading Java 25 (40%)".
type Progress func(string)

type Installed struct {
	Java string // path to the java program
	Jar  string
}

type manifest struct {
	Latest   struct{ Release, Snapshot string }
	Versions []struct {
		ID, URL     string
		Type        string
		ReleaseTime time.Time
	}
}

type versionInfo struct {
	JavaVersion struct{ MajorVersion int }
	Downloads   struct {
		Server *struct{ SHA1, URL string }
		Client *struct{ SHA1, URL string }
	}
}

func LatestRelease(ctx context.Context) (string, error) {
	var m manifest
	err := getJSON(ctx, manifestURL, &m)
	return m.Latest.Release, err
}

// CheckVersion reports whether a new world can use this version.
func CheckVersion(ctx context.Context, id string) error { return CheckUpgrade(ctx, "", id) }

// CheckUpgrade refuses to open a world in an older version than it was saved
// with, which could damage it. from may be empty when it isn't known.
func CheckUpgrade(ctx context.Context, from, to string) error {
	var m manifest
	if err := getJSON(ctx, manifestURL, &m); err != nil {
		return err
	}
	released := map[string]time.Time{}
	for _, v := range m.Versions {
		released[v.ID] = v.ReleaseTime
	}
	target, ok := released[to]
	if !ok {
		return fmt.Errorf("Minecraft version %q doesn't exist", to)
	}
	if target.Before(released[firstServer]) {
		return fmt.Errorf("Minecraft %s is too old for %s, which needs %s or newer", to, store.App, firstServer)
	}
	if from == "" || from == to {
		return nil
	}
	saved, ok := released[from]
	if !ok {
		return fmt.Errorf("this world was saved in %q, which isn't an official version", from)
	}
	if target.Before(saved) {
		return fmt.Errorf("this world was saved in %s and can't be opened in %s, which is older", from, to)
	}
	return nil
}

// Catalog is every published release and snapshot, newest first.
type Catalog []Version

type Version struct {
	ID      string
	Release bool
}

// firstServer is the oldest release this app works with. Servers before 1.7.6
// keep their player lists in other files, and before 1.7 their log differs too.
const firstServer = "1.7.10"

func LoadCatalog(ctx context.Context) (Catalog, error) {
	var m manifest
	if err := getJSON(ctx, manifestURL, &m); err != nil {
		return nil, err
	}
	var c Catalog
	for _, v := range m.Versions {
		c = append(c, Version{v.ID, v.Type == "release"})
		if v.ID == firstServer {
			break
		}
	}
	return c, nil
}

// NewerRelease returns the latest release if it came out after id, or "".
func (c Catalog) NewerRelease(id string) string {
	latest := ""
	for _, v := range c {
		if v.ID == id {
			return latest
		}
		if v.Release && latest == "" {
			latest = v.ID
		}
	}
	return "" // unknown version, or nothing loaded
}

// Versions lists releases and snapshots, newest first, down to and including
// oldest. With no oldest it lists them all.
func Versions(ctx context.Context, oldest string) (releases, snapshots []string, err error) {
	c, err := LoadCatalog(ctx)
	if err != nil {
		return nil, nil, err
	}
	for _, v := range c {
		if v.Release {
			releases = append(releases, v.ID)
		} else {
			snapshots = append(snapshots, v.ID)
		}
		if v.ID == oldest {
			return releases, snapshots, nil
		}
	}
	if oldest != "" {
		return nil, nil, fmt.Errorf("Minecraft version %q doesn't exist", oldest)
	}
	return releases, snapshots, nil
}

func versionURL(ctx context.Context, id string) (string, error) {
	var m manifest
	if err := getJSON(ctx, manifestURL, &m); err != nil {
		return "", err
	}
	for _, v := range m.Versions {
		if v.ID == id {
			return v.URL, nil
		}
	}
	return "", fmt.Errorf("Minecraft version %q doesn't exist", id)
}

// LookupPlayer turns a Minecraft username into the account's id.
func LookupPlayer(ctx context.Context, name string) (store.Player, error) {
	var r struct{ ID, Name string }
	err := getJSON(ctx, "https://api.minecraftservices.com/minecraft/profile/lookup/name/"+url.PathEscape(name), &r)
	if errors.Is(err, errNotFound) {
		return store.Player{}, fmt.Errorf("no Minecraft account called %q", name)
	}
	if err != nil {
		return store.Player{}, err
	}
	if len(r.ID) != 32 {
		return store.Player{}, errors.New("unexpected reply from the Minecraft account service")
	}
	i := r.ID
	return store.Player{Name: r.Name, UUID: i[:8] + "-" + i[8:12] + "-" + i[12:16] + "-" + i[16:20] + "-" + i[20:]}, nil
}

// Ensure downloads whatever a version still needs. Once everything is on disk
// it works offline.
func Ensure(ctx context.Context, s store.Store, id string, report Progress) (Installed, error) {
	dir := s.VersionDir(id)
	infoPath := filepath.Join(dir, "version.json")
	var info versionInfo
	if store.ReadJSON(infoPath, &info) != nil {
		report("Looking up Minecraft " + id)
		u, err := versionURL(ctx, id)
		if err != nil {
			return Installed{}, err
		}
		if err := getJSON(ctx, u, &info); err != nil {
			return Installed{}, err
		}
		if err := store.WriteJSON(infoPath, info); err != nil {
			return Installed{}, err
		}
	}
	if info.Downloads.Server == nil {
		return Installed{}, fmt.Errorf("Minecraft %s has no server download", id)
	}
	major := info.JavaVersion.MajorVersion
	if major == 0 {
		major = 8 // very old versions don't say
	}

	jar := filepath.Join(dir, "server.jar")
	if !exists(jar) {
		label := "Downloading Minecraft " + id
		if err := download(ctx, info.Downloads.Server.URL, jar, sha1.New(), info.Downloads.Server.SHA1, label, report); err != nil {
			return Installed{}, err
		}
	}
	java, err := ensureJava(ctx, s, major, report)
	return Installed{Java: java, Jar: jar}, err
}

func exists(p string) bool { _, err := os.Stat(p); return err == nil }

var errNotFound = errors.New("not found")

func get(ctx context.Context, u string) (*http.Response, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
	if err != nil {
		return nil, err
	}
	return send(req)
}

func send(req *http.Request) (*http.Response, error) {
	req.Header.Set("User-Agent", store.App)
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		return nil, err
	}
	if res.StatusCode == http.StatusOK {
		return res, nil
	}
	res.Body.Close()
	if res.StatusCode == http.StatusNotFound {
		return nil, errNotFound
	}
	return nil, fmt.Errorf("%s replied %s", req.URL.Host, res.Status)
}

func getJSON(ctx context.Context, u string, v any) error {
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	res, err := get(ctx, u)
	if err != nil {
		return err
	}
	defer res.Body.Close()
	return json.NewDecoder(res.Body).Decode(v)
}

func postJSON(ctx context.Context, u string, body, v any) error {
	b, err := json.Marshal(body)
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, u, bytes.NewReader(b))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	res, err := send(req)
	if err != nil {
		return err
	}
	defer res.Body.Close()
	return json.NewDecoder(res.Body).Decode(v)
}

// stallAfter is how long a download may go without receiving anything.
var stallAfter = time.Minute

func download(ctx context.Context, u, dest string, h hash.Hash, want, label string, report Progress) error {
	report(label)
	ctx, cancel := context.WithCancelCause(ctx)
	defer cancel(nil)
	stalled := errors.New("the download stopped partway; check the internet connection and try again")
	timer := time.AfterFunc(stallAfter, func() { cancel(stalled) })
	defer timer.Stop()
	if err := os.MkdirAll(filepath.Dir(dest), 0o755); err != nil {
		return err
	}
	res, err := get(ctx, u)
	if err != nil {
		if context.Cause(ctx) == stalled {
			return stalled
		}
		return err
	}
	defer res.Body.Close()
	tmp := dest + ".part"
	f, err := os.Create(tmp)
	if err != nil {
		return err
	}
	defer os.Remove(tmp)
	p := &meter{total: res.ContentLength, label: label, report: report, moving: func() { timer.Reset(stallAfter) }}
	_, err = io.Copy(io.MultiWriter(f, h, p), res.Body)
	if err = errors.Join(err, f.Close()); err != nil {
		if context.Cause(ctx) == stalled {
			return stalled
		}
		return err
	}
	if got := hex.EncodeToString(h.Sum(nil)); !strings.EqualFold(got, want) {
		return fmt.Errorf("%s: checksum didn't match, so the file was discarded", label)
	}
	return store.Rename(tmp, dest)
}

type meter struct {
	total, done int64
	pct         int64
	label       string
	report      Progress
	moving      func()
}

func (m *meter) Write(b []byte) (int, error) {
	m.moving()
	m.done += int64(len(b))
	if m.total > 0 {
		if pct := m.done * 100 / m.total; pct >= m.pct+5 {
			m.pct = pct
			m.report(fmt.Sprintf("%s (%d%%)", m.label, pct))
		}
	}
	return len(b), nil
}
