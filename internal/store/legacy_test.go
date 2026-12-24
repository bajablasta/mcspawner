package store

import (
	"os"
	"strings"
	"testing"
)

func TestBefore(t *testing.T) {
	for v, want := range map[string]bool{
		"1.2.5": true, "1.13.2": true, "1.13": true, "18w47b": true, "1.13-pre1": true,
		"1.14": false, "1.14-pre1": false, "18w48a": false, "1.21.4": false, "26.3": false, "26.4-snapshot-6": false, "": false,
	} {
		if before(v, 14, "18w48") != want {
			t.Errorf("before(%q) = %v", v, !want)
		}
	}
}

func TestPrepareSpellsForVersion(t *testing.T) {
	for version, want := range map[string][]string{
		"1.12.2": {"gamemode=1", "difficulty=3", "level-type=flat"},
		"1.18.2": {"gamemode=creative", "difficulty=hard", "level-type=flat"},
		"26.4.1": {"gamemode=creative", "difficulty=hard", `level-type=minecraft:flat`},
	} {
		s := Store{Root: t.TempDir()}
		s.CreateWorldWith(World{Name: "W", Version: version}, map[string]string{"gamemode": "creative", "difficulty": "hard", "level-type": "minecraft:flat"})
		read := func() string { b, _ := os.ReadFile(s.propsFile("W")); return string(b) }
		if err := s.Prepare("W", Config{EULAAccepted: true}); err != nil {
			t.Fatal(err)
		}
		for _, line := range want {
			if !strings.Contains(read(), line+"\n") {
				t.Errorf("%s: no %s in\n%s", version, line, read())
			}
		}
		// Whatever the file says, the app shows and accepts today's names.
		if got := s.Property("W", "gamemode", "") + s.Property("W", "difficulty", "") + s.Property("W", "level-type", ""); got != "creativehardminecraft:flat" {
			t.Errorf("%s: shows %s", version, got)
		}
		if err := s.Set("W", "gamemode", "adventure"); err != nil {
			t.Errorf("%s: %v", version, err)
		}
		// After an update, the new version gets its own spelling.
		s.SetVersion("W", "26.4.1")
		s.Prepare("W", Config{EULAAccepted: true})
		if !strings.Contains(read(), "gamemode=adventure\n") || !strings.Contains(read(), "difficulty=hard\n") || !strings.Contains(read(), "level-type=minecraft:flat\n") {
			t.Errorf("%s updated:\n%s", version, read())
		}
	}
}

func TestChoices(t *testing.T) {
	for key, want := range map[string]int{
		"gamemode": 4, "difficulty": 4, "level-type": 5, "region-file-compression": 3, "op-permission-level": 5,
		"function-permission-level": 4, "text-filtering-version": 2, "motd": 0, "server-port": 0,
	} {
		if got := len(Choices(key, "1")); got != want {
			t.Errorf("%s: %d choices", key, got)
		}
	}
	if CheckSetting("region-file-compression", "zip") == nil || CheckSetting("level-type", "my_pack:islands") != nil {
		t.Error("wrong values accepted or refused")
	}
}
