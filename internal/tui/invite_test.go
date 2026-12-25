package tui

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"mcspawner/internal/fetch"
	"mcspawner/internal/store"
)

func TestInvite(t *testing.T) {
	s := store.Store{Root: t.TempDir()}
	s.CreateWorld("V", "26.4.1")
	s.CreateWorldWith(store.World{Name: "F", Version: "1.21.1", Fabric: "0.20.1"}, map[string]string{"server-port": "25567"})
	pack := &store.Pack{Project: "pk", Title: "Pack [Fabric]", Version: "pv", Number: "1.8.4"}
	s.SaveMods("F", []store.Mod{
		{Project: "mon", Title: "Mon", Pack: pack, Client: fetch.Required},
		{Project: "emi", Title: "EMI", Number: "2", Version: "e2", Pack: pack, Moved: true, Client: fetch.Required},
		{Project: "way", Title: "Waystones", Number: "21", Version: "w1", Client: fetch.Required, Needs: []string{"balm", "mon"}},
		{Project: "balm", Title: "Balm", Number: "5", Version: "b1", Client: fetch.Optional, Auto: true},
		{Project: "off", Title: "Turned off", Client: fetch.Required, Off: true},
		{Project: "srv", Title: "Only server", Client: fetch.Unsupported, Needs: []string{"srvlib"}},
		{Project: "srvlib", Title: "Server lib", Client: fetch.Required, Auto: true},
		{Project: "maybe", Title: "Optional one", Client: fetch.Optional},
	})
	got, err := invite(s, "F", away{ip: "100.64.1.2", name: "pc.example.ts.net"})
	if err != nil {
		t.Fatal(err)
	}
	t.Log(got)
	for _, w := range []string{"1. Install the modpack Pack [Fabric], version 1.8.4, for Minecraft 1.21.1", "/modpack/pk/version/pv", "2. Add these", "Waystones 21", "/mod/way/version/w1", "Balm 5", "EMI 2 (instead", "3. Connect", "pc.example.ts.net:25567", "100.64.1.2:25567"} {
		if !strings.Contains(got, w) {
			t.Errorf("missing %q", w)
		}
	}
	for _, w := range []string{"- Mon", "Turned off", "Only server", "Server lib", "Optional one", "fabricmc"} {
		if strings.Contains(got, w) {
			t.Errorf("shouldn't say %q", w)
		}
	}

	got, _ = invite(s, "V", away{})
	if !strings.Contains(got, "Minecraft 26.4.1") || !strings.Contains(got, "Ask me for the address") || strings.Contains(got, "100.") {
		t.Error(got)
	}
	s.SaveMods("F", nil)
	os.MkdirAll(filepath.Join(s.WorldDir("F"), "mods"), 0o755)
	os.WriteFile(filepath.Join(s.WorldDir("F"), "mods", "own.jar"), nil, 0o644)
	if got, _ = invite(s, "F", away{ip: "100.64.1.2"}); !strings.Contains(got, "fabricmc") || !strings.Contains(got, "own.jar") {
		t.Error(got)
	}
}
