package supervisor

import (
	"strings"
	"testing"

	"mcspawner/internal/fetch"
	"mcspawner/internal/store"
)

func TestChangeMods(t *testing.T) {
	sv := newSupervisor(store.Store{Root: t.TempDir()}, nil)
	sv.store.CreateWorldWith(store.World{Name: "F", Version: "1.21.1", Fabric: "0.20.1"}, nil)
	sv.store.CreateWorld("V", "1.21.1")
	job := func(op, world, mod string) string {
		msg, err := sv.job(Request{Op: op, World: world, Value: mod})
		if err != nil {
			return err.Error()
		}
		return msg
	}
	list := func() (out string) {
		mods, _ := sv.store.Mods("F")
		for _, m := range mods {
			out += m.Project
			if m.Off {
				out += "(off)"
			}
			out += " "
		}
		return out
	}
	sv.store.SaveMods("F", []store.Mod{
		{Project: "mon", Title: "Mon", Needs: []string{"lib"}},
		{Project: "lib", Title: "Lib", Needs: []string{"api"}, Auto: true},
		{Project: "api", Title: "Api", Auto: true},
		{Project: "map", Title: "Map"},
	})
	if got := job("mod-off", "V", "mon"); !strings.Contains(got, "vanilla") {
		t.Error(got)
	}
	if got := job("mod-off", "F", "nope"); !strings.Contains(got, "isn't in F") {
		t.Error(got)
	}
	job("mod-off", "F", "api")
	if got := job("mod-off", "F", "mon"); got != "Turned off Mon" || list() != "mon(off) lib api(off) map " {
		t.Error(got, list())
	}
	if job("mod-on", "F", "mon"); list() != "mon lib api map " {
		t.Error("left something it needs off:", list())
	}
	if got := job("remove-mod", "F", "mon"); got != "Removed Mon" || list() != "map " {
		t.Error("kept what nothing needs any more:", got, list())
	}
	s := sv.server("F")
	s.state.Phase = Running
	if got := job("remove-mod", "F", "map"); got != "stop F before changing the mods on it" || list() != "map " {
		t.Error(got, list())
	}
	if got := job("update", "F", ""); !strings.Contains(got, "stop F") {
		t.Error(got)
	}
	s.state.Phase = Stopped
	if got := job("update", "F", ""); !strings.Contains(got, "Fabric") {
		t.Error("changed the version under its mods:", got)
	}
}

func TestModProblem(t *testing.T) {
	log := strings.Split(`[09:02:22] [main/INFO]: Loading Minecraft 1.21.1 with Fabric Loader 0.20.1
[09:02:22] [main/ERROR]: Incompatible mods found!
net.fabricmc.loader.impl.FormattedException: Some of your mods are incompatible with the game or each other!
A potential solution has been determined, this may resolve your problem:
     - Install fabric-api, version 0.116.6+1.21.1 or later.
More details:
     - Mod 'Cobblemon' (cobblemon) 1.8.3 requires version 0.116.6 or later of fabric-api, which is missing!
    at net.fabricmc.loader.impl.Thing`, "\n")
	if got := modProblem(log); got != "the mods don't work together: Mod 'Cobblemon' (cobblemon) 1.8.3 requires version 0.116.6 or later of fabric-api, which is missing" {
		t.Error(got)
	}
	if got := modProblem([]string{"java.awt.HeadlessException: null"}); !strings.Contains(got, "window") {
		t.Error(got)
	}
	if got := modProblem(log[:1]); got != "" {
		t.Error(got)
	}
}

func TestWithPack(t *testing.T) {
	ref, newer := &store.Pack{Project: "pack", Title: "Pack", Number: "1"}, &store.Pack{Project: "pack", Title: "Pack", Number: "2"}
	list := func(mods []store.Mod) (out string) {
		for _, m := range mods {
			out += m.Project
			if m.Pack != nil {
				out += m.Pack.Number
			}
			if m.Off {
				out += "(off)"
			}
			out += " "
		}
		return out
	}
	have := []store.Mod{{Project: "way", Needs: []string{"balm"}}, {Project: "balm", Needs: []string{"api"}, Auto: true}, {Project: "api", Auto: true}}
	one := withPack(have, &fetch.Pack{Ref: *ref, Mods: []store.Mod{{Project: "mon", Pack: ref}, {Project: "map", Pack: ref}, {Project: "api", Pack: ref}, {Project: "gone", Pack: ref}}})
	if list(one) != "way balm api1 mon1 map1 gone1 " || list(have) != "way balm api " {
		t.Fatal(list(one), list(have))
	}
	one[4].Off = true
	two := withPack(one, &fetch.Pack{Ref: *newer, Mods: []store.Mod{{Project: "mon", Pack: newer}, {Project: "map", Pack: newer}, {Project: "new", Pack: newer}}})
	// api is no longer in the modpack, but balm still needs it.
	if list(two) != "way balm api mon2 map2(off) new2 " {
		t.Fatal(list(two))
	}

	// Mods that were there by themselves, or that another modpack has, outlive this one.
	mine := []store.Mod{{Project: "mon", Off: true}, {Project: "map"}}
	other := &store.Pack{Project: "other", Number: "9"}
	both := withPack(mine, &fetch.Pack{Ref: *other, Mods: []store.Mod{{Project: "map", Pack: other}, {Project: "x", Pack: other}}})
	both = withPack(both, &fetch.Pack{Ref: *ref, Mods: []store.Mod{{Project: "mon", Pack: ref}, {Project: "map", Pack: ref}, {Project: "x", Pack: ref}}})
	if list(both) != "mon1 map1 x1 " { // and mon was turned on, as the others may need it
		t.Error(list(both))
	}
	both = withPack(both, &fetch.Pack{Ref: *newer, Mods: []store.Mod{{Project: "map", Pack: newer}, {Project: "x", Pack: newer}}})
	if list(both) != "mon map2 x2 " || len(store.PacksIn(both)) != 2 {
		t.Error(list(both))
	}
	if both = dropUnneeded(freePack(both, "pack")); list(both) != "mon map9 x9 " {
		t.Error(list(both))
	}
	if both = dropUnneeded(freePack(both, "other")); list(both) != "mon map " {
		t.Error(list(both))
	}

	sv := newSupervisor(store.Store{Root: t.TempDir()}, nil)
	sv.store.CreateWorldWith(store.World{Name: "F", Version: "1.21.1", Fabric: "0.20.1"}, nil)
	sv.store.SaveMods("F", one)
	msg, err := sv.job(Request{Op: "remove-mod", World: "F", Value: "pack"})
	mods, _ := sv.store.Mods("F")
	if err != nil || msg != "Removed Pack" || list(mods) != "way balm api " {
		t.Error(msg, err, list(mods))
	}
}
