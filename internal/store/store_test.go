package store

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestValidName(t *testing.T) {
	for _, n := range []string{"Shaolin", "New World", "a", "x_1-2"} {
		if err := ValidName(n); err != nil {
			t.Errorf("%q rejected: %v", n, err)
		}
	}
	for _, n := range []string{"", " a", "a ", "..", `a\b`, "a/b", "CON", "com1", "a.", strings.Repeat("a", 33)} {
		if ValidName(n) == nil {
			t.Errorf("%q accepted", n)
		}
	}
}

func TestCreateAndPrepare(t *testing.T) {
	s := Store{Root: t.TempDir()}
	if err := s.CreateWorld("Test", "26.4.1"); err != nil {
		t.Fatal(err)
	}
	if s.CreateWorld("Test", "26.4.1") == nil {
		t.Fatal("duplicate world accepted")
	}
	if got := s.Property("Test", "white-list", ""); got != "true" {
		t.Fatalf("white-list = %q", got)
	}
	if s.Prepare("Test", Config{}) == nil {
		t.Fatal("prepared without the EULA")
	}
	wl := filepath.Join(s.WorldDir("Test"), "whitelist.json")
	c := Config{EULAAccepted: true, Owner: Player{UUID: "u", Name: "me"}}
	os.WriteFile(wl, []byte("[]"), 0o644)
	if err := s.Prepare("Test", c); err != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(wl); !strings.Contains(string(b), `"me"`) {
		t.Fatalf("owner missing: %s", b)
	}
	os.WriteFile(wl, []byte(`[{"name":"friend"}]`), 0o644)
	s.Prepare("Test", c)
	if b, _ := os.ReadFile(wl); !strings.Contains(string(b), "friend") {
		t.Fatal("existing whitelist overwritten")
	}
}
