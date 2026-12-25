package store

import (
	"path/filepath"
	"testing"
)

func TestDeleteAndUndelete(t *testing.T) {
	s := Store{Root: t.TempDir()}
	data := func(w string) string { return filepath.Join(s.WorldDir(w), "world", "data") }
	s.CreateWorld("W", "1.21")
	write(t, data("W"), "first")
	s.Set("W", "max-players", "7")
	if len(s.DeletedWorlds()) != 0 {
		t.Fatal("a living world is listed as deleted")
	}
	if err := s.Delete("W", quiet); err != nil {
		t.Fatal(err)
	}
	if list, _ := s.Worlds(); len(list) != 0 || len(s.DeletedWorlds()) != 1 {
		t.Fatal("not deleted")
	}

	// A new world with the same name must not inherit the old one's backups.
	if err := s.CreateWorld("w", "1.21"); err != nil {
		t.Fatal(err)
	}
	write(t, data("w"), "second")
	if b, _ := s.Backups("w"); len(b) != 0 {
		t.Fatal("the new world has the old one's backups")
	}
	old := s.DeletedWorlds()
	if len(old) != 1 || old[0].Name != "W" || old[0].Dir == "W" {
		t.Fatalf("%+v", old)
	}
	if s.Undelete(old[0].Dir, "W", quiet) == nil {
		t.Fatal("replaced a living world")
	}
	if err := s.Undelete(old[0].Dir, "Old W", quiet); err != nil {
		t.Fatal(err)
	}
	if read(t, data("Old W")) != "first" || read(t, data("w")) != "second" {
		t.Fatal("worlds got mixed up")
	}
	if s.Property("Old W", "max-players", "") != "7" {
		t.Fatal("settings lost")
	}
	if b, _ := s.Backups("Old W"); len(b) != 1 || len(s.DeletedWorlds()) != 0 {
		t.Fatal("backups didn't come along")
	}

	// The simple case: delete and bring back under the same name.
	if err := s.Delete("Old W", quiet); err != nil {
		t.Fatal(err)
	}
	if err := s.Undelete("Old W", "Old W", quiet); err != nil || read(t, data("Old W")) != "first" {
		t.Fatal(err)
	}
}

func TestUndeleteBadBackup(t *testing.T) {
	s := Store{Root: t.TempDir()}
	write(t, filepath.Join(s.BackupDir("W"), "2026-01-01_00-00-00_deleted.zip"), "junk")
	if s.Undelete("W", "W", quiet) == nil || s.findWorld("W") != "" {
		t.Fatal("made a world from a broken backup")
	}
	if s.Undelete("../x", "X", quiet) == nil {
		t.Fatal("accepted a path")
	}
}

// Two requests for the same deleted world must not both get it.
func TestUndeleteTwice(t *testing.T) {
	s := Store{Root: t.TempDir()}
	s.CreateWorld("W", "1.21")
	write(t, filepath.Join(s.WorldDir("W"), "world", "data"), "x")
	if err := s.Delete("W", quiet); err != nil {
		t.Fatal(err)
	}
	other := false
	err := s.Undelete("W", "Copy", func(int) {
		if !other { // halfway through unpacking
			other = true
			if err := s.Undelete("W", "W", quiet); err != nil {
				t.Error(err)
			}
		}
	})
	if err == nil || s.findWorld("Copy") != "" {
		t.Error("restored twice")
	}
	if b, _ := s.Backups("W"); s.findWorld("W") == "" || len(b) != 1 {
		t.Error("the restored world lost its backups")
	}
}
