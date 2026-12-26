package store

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// A backup that something else has open is no reason to call off a restore.
func TestPruneFailureIsNoError(t *testing.T) {
	s := Store{Root: t.TempDir()}
	s.CreateWorld("W", "1.21")
	f := filepath.Join(s.WorldDir("W"), "world", "data")
	write(t, f, "one")
	b, err := s.Backup("W", Manual, quiet, nil)
	if err != nil {
		t.Fatal(err)
	}
	for i := range KeepBackups + 2 { // folders with something in them can't be removed
		stuck := fmt.Sprintf("2020-01-%02d_00-00-00_manual.zip", i+1)
		write(t, filepath.Join(s.BackupDir("W"), stuck, "x"), "x")
	}
	write(t, f, "two")
	if err := s.Restore("W", b.File, quiet); err != nil {
		t.Fatal(err)
	}
	if read(t, f) != "one" {
		t.Fatal("not restored")
	}
	if err := s.Delete("W", quiet); err != nil {
		t.Fatal(err)
	}
}

func TestRestoredBackupIsKept(t *testing.T) {
	s := Store{Root: t.TempDir()}
	s.CreateWorld("W", "1.21")
	b, err := s.Backup("W", Manual, quiet, nil)
	if err != nil {
		t.Fatal(err)
	}
	for i := range KeepBackups {
		write(t, filepath.Join(s.BackupDir("W"), fmt.Sprintf("2099-01-%02d_00-00-00_manual.zip", i+1)), "x")
	}
	if err := s.Restore("W", b.File, quiet); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(s.BackupDir("W"), b.File)); err != nil {
		t.Fatal(err)
	}
}

// Going back an hour gives a later backup an earlier name.
func TestBackupsAcrossClockChange(t *testing.T) {
	s := Store{Root: t.TempDir()}
	first := time.Date(2026, 11, 1, 1, 50, 0, 0, time.Local)
	for name, made := range map[string]time.Time{"2026-11-01_01-50-00_manual.zip": first, "2026-11-01_01-10-00_manual.zip": first.Add(20 * time.Minute),
		"2026-10-01_00-00-00_manual.zip": first.AddDate(0, 6, 0)} { // copied much later
		p := filepath.Join(s.BackupDir("W"), name)
		write(t, p, "x")
		os.Chtimes(p, made, made)
	}
	list, _ := s.Backups("W")
	if len(list) != 3 || !strings.Contains(list[0].File, "01-10-00") || !strings.Contains(list[2].File, "2026-10") || list[2].Time.Month() != 10 {
		t.Fatalf("%+v", list)
	}
}

func TestBackupTimeIsWhenItBegan(t *testing.T) {
	s := Store{Root: t.TempDir()}
	s.CreateWorld("W", "1.21")
	b, err := s.Backup("W", Manual, quiet, nil)
	list, _ := s.Backups("W")
	if err != nil || len(list) != 1 || !list[0].Time.Equal(b.Time) {
		t.Fatal(b, list, err)
	}
}

func TestDamagedWorldCanBeRestored(t *testing.T) {
	for what, damage := range map[string]func(path string) error{
		"half":    func(p string) error { return os.WriteFile(p, []byte(`{"name`), 0o644) },
		"missing": os.Remove,
	} {
		s := Store{Root: t.TempDir()}
		s.CreateWorld("W", "1.21")
		s.CreateWorld("X", "1.21")
		b, err := s.Backup("X", Manual, quiet, nil)
		if err != nil {
			t.Fatal(err)
		}
		damage(filepath.Join(s.WorldDir("X"), worldInfo))
		if list, _ := s.Worlds(); len(list) != 2 || !list[1].Damaged || list[0].Damaged {
			t.Fatalf("%s: %+v", what, list)
		}
		if _, err := s.World("X"); err == nil || !strings.Contains(err.Error(), "damaged") {
			t.Fatal(what, err)
		}
		if s.CreateWorld("Y", "1.21"); s.Port("Y") != 25567 {
			t.Errorf("%s: gave its port away", what)
		}
		if err := s.Restore("X", b.File, quiet); err != nil {
			t.Fatal(what, err)
		}
		if w, err := s.Find("x"); err != nil || w.Damaged || w.Version != "1.21" {
			t.Fatalf("%s: %+v %v", what, w, err)
		}
	}
	s := Store{Root: t.TempDir()}
	write(t, filepath.Join(s.WorldsDir(), "Notes", "a.txt"), "x")
	if list, _ := s.Worlds(); len(list) != 0 {
		t.Error("took any folder for a world")
	}
}

func TestVersionID(t *testing.T) {
	for title, want := range map[string]string{
		"26.4.1": "26.4.1", "26.4 Snapshot 9": "26.4-snapshot-9", "26.4 Pre-Release 2": "26.4-pre-2", "26.4.1 Release Candidate 4": "26.4.1-rc-4",
		"1.21.9 Pre-Release 1": "1.21.9-pre1", "1.18 Pre-release 8": "1.18-pre8", "1.16 Release Candidate 1": "1.16-rc1", "25w41a": "25w41a",
		"1.14 Pre-Release 1": "1.14 Pre-Release 1", "3D Shareware v1.34": "3D Shareware v1.34", "": "",
	} {
		if got := versionID(title); got != want {
			t.Errorf("%s: %q", title, got)
		}
	}
	dir := t.TempDir()
	write(t, filepath.Join(dir, "level.dat"), string(levelDat(t, "26.4 Snapshot 9")))
	if info, err := ReadLevel(dir); err != nil || info.Version != "26.4-snapshot-9" {
		t.Error(info, err)
	}
}

func TestDisallowOperator(t *testing.T) {
	s := Store{Root: t.TempDir()}
	s.CreateWorld("W", "1.21")
	me, bob := Player{"id-me", "me"}, Player{"id-bob", "bob"}
	s.Allow("W", me, bob)
	s.Prepare("W", Config{EULAAccepted: true, Owner: me})
	write(t, filepath.Join(s.WorldDir("W"), opsFile), `[{"uuid":"id-me","name":"me","level":4},{"uuid":"ID-BOB","name":"bob","level":2,"bypassesPlayerLimit":true}]`)
	if !s.IsOp("W", bob) {
		t.Fatal("not an operator")
	}
	if err := s.Disallow("W", bob); err != nil {
		t.Fatal(err)
	}
	if list, _ := s.Whitelist("W", me); s.IsOp("W", bob) || !s.IsOp("W", me) || Listed(list, bob) {
		t.Fatal("still gets in")
	}
}

func TestNewOwner(t *testing.T) {
	typo, me, bob := Player{"id-typo", "typo"}, Player{"id-me", "me"}, Player{"id-bob", "bob"}
	start := func(s Store, owner Player) {
		t.Helper()
		if err := s.Prepare("W", Config{EULAAccepted: true, Owner: owner}); err != nil {
			t.Fatal(err)
		}
	}
	check := func(s Store, who string, p Player, in, op bool) {
		t.Helper()
		if list, _ := s.Whitelist("W", Player{}); Listed(list, p) != in || s.IsOp("W", p) != op {
			t.Errorf("%s: %v, operator: %v", who, list, s.IsOp("W", p))
		}
	}
	s := Store{Root: t.TempDir()}
	s.CreateWorld("W", "1.21")
	start(s, typo)
	s.Allow("W", typo, bob)
	start(s, me)
	check(s, "old owner", typo, false, false)
	check(s, "new owner", me, true, true)
	check(s, "friend", bob, true, false)
	// Someone who was the owner once can be a friend later.
	s.Allow("W", me, typo)
	start(s, me)
	check(s, "friend now", typo, true, false)

	// What the owner changed by hand stays that way.
	s.Disallow("W", me)
	write(t, filepath.Join(s.WorldDir("W"), opsFile), `[{"uuid":"id-bob","name":"bob","level":4}]`)
	start(s, me)
	check(s, "by hand", me, false, false)

	// A world from before owners were written down.
	s = Store{Root: t.TempDir()}
	s.CreateWorld("W", "1.21")
	write(t, filepath.Join(s.WorldDir("W"), whitelistFile), `[{"uuid":"id-bob","name":"bob"}]`)
	write(t, filepath.Join(s.WorldDir("W"), opsFile), `[{"uuid":"id-bob","name":"bob","level":4}]`)
	start(s, me)
	check(s, "older world", me, true, true)
}

func TestHalfMadeWorld(t *testing.T) {
	s := Store{Root: t.TempDir()}
	bad := errors.New("full")
	if err := s.CreateWorldWith(World{Name: "W", Version: "1.21"}, nil, func(dir string) error {
		write(t, filepath.Join(dir, "config", "a"), "x")
		if list, _ := s.Worlds(); len(list) != 0 {
			t.Error("shows up before it's finished")
		}
		return bad
	}); !errors.Is(err, bad) {
		t.Fatal(err)
	}
	if left, _ := os.ReadDir(s.WorldsDir()); len(left) != 0 {
		t.Fatal(left)
	}
	write(t, filepath.Join(s.staging("new", "W"), "x"), "x") // the app was killed
	if s.Recover(); s.CreateWorld("W", "1.21") != nil {
		t.Fatal("in the way")
	}
}

func TestTextSettings(t *testing.T) {
	s := Store{Root: t.TempDir()}
	s.CreateWorldWith(World{Name: "W", Version: "1.21"}, map[string]string{"motd": "2026", "level-seed": "true"})
	for _, k := range []string{"motd", "level-seed"} {
		if err := s.Set("W", k, "Hello world"); err != nil {
			t.Error(err)
		}
	}
	if Choices("motd", "true") != nil {
		t.Error("offers true or false for a text")
	}
	write(t, s.propsFile("W"), "op-level=4\nspawn-x=true\n")
	if s.Set("W", "op-level", "x") == nil || s.Set("W", "spawn-x", "x") == nil {
		t.Error("no longer checks the rest")
	}
}

// A running server deletes files while they're being copied.
func TestVanishingFiles(t *testing.T) {
	src, dst := t.TempDir(), t.TempDir()
	for _, n := range []string{"a", "b", "c"} {
		write(t, filepath.Join(src, n), n)
	}
	if err := copyTree(src, dst, func(int) { os.Remove(filepath.Join(src, "b")) }); err != nil {
		t.Fatal(err)
	}
	if read(t, filepath.Join(dst, "c")) != "c" {
		t.Fatal("stopped early")
	}
	s := Store{Root: t.TempDir()}
	s.CreateWorld("W", "1.21")
	for i := range 3 {
		write(t, filepath.Join(s.WorldDir("W"), "world", fmt.Sprint(i)), "x")
	}
	if _, err := s.Backup("W", Manual, func(int) { os.Remove(filepath.Join(s.WorldDir("W"), "world", "2")) }, nil); err != nil {
		t.Fatal(err)
	}
	if _, _, err := listFiles(filepath.Join(src, "nothing"), nil); err == nil {
		t.Error("a world that isn't there counts as empty")
	}
}

func TestOldPackFilesGo(t *testing.T) {
	s := Store{Root: t.TempDir()}
	s.CreateWorld("P", "1.21.1")
	one, two, other := t.TempDir(), t.TempDir(), t.TempDir()
	for _, f := range []string{"config/stays", "config/old/gone", "config/edited", "config/shared"} {
		write(t, filepath.Join(one, f), "1")
	}
	write(t, filepath.Join(two, "config/stays"), "2")
	write(t, filepath.Join(other, "config/shared"), "1")
	there := func() (out string) {
		files, _, _ := listFiles(filepath.Join(s.WorldDir("P"), "config"), nil)
		for _, f := range files {
			out += filepath.ToSlash(f.rel) + " "
		}
		return out
	}
	s.AddPackFiles("P", "other", other, nil)
	s.AddPackFiles("P", "pack", one, nil)
	write(t, filepath.Join(s.WorldDir("P"), "config/edited"), "mine")
	if err := s.AddPackFiles("P", "pack", two, nil); err != nil || there() != "edited shared stays " {
		t.Fatal(there(), err)
	}
	if _, err := os.Stat(filepath.Join(s.WorldDir("P"), "config/old")); err == nil {
		t.Error("left an empty folder")
	}
	if err := s.RemovePackFiles("P", "pack"); err != nil || there() != "edited shared " || s.KnowsPackFiles("P", "pack") {
		t.Fatal(there(), err)
	}
	if err := s.RemovePackFiles("P", "pack"); err != nil {
		t.Fatal(err)
	}
}

// A list that can't be read is the server's to deal with, not a reason to
// refuse to start.
func TestDamagedWhitelistStillStarts(t *testing.T) {
	s := Store{Root: t.TempDir()}
	s.CreateWorld("W", "1.21")
	write(t, filepath.Join(s.WorldDir("W"), whitelistFile), "")
	if err := s.Prepare("W", Config{EULAAccepted: true, Owner: Player{"id-me", "me"}}); err != nil {
		t.Fatal(err)
	}
}
