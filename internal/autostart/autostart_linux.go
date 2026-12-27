// Package autostart has the system run "resume" when somebody signs in.
package autostart

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"

	"mcspawner/internal/store"
)

func unitName(root string) string { return store.Store{Root: root}.EntryName() + ".service" }

func unitPath(root string) (string, error) {
	dir, err := os.UserConfigDir()
	return filepath.Join(dir, "systemd", "user", unitName(root)), err
}

func systemctl(args ...string) error {
	out, err := exec.Command("systemctl", append([]string{"--user"}, args...)...).CombinedOutput()
	if err != nil {
		return fmt.Errorf("systemctl %s failed: %w %s", args[0], err, strings.TrimSpace(string(out)))
	}
	return nil
}

// quote keeps systemd from splitting a path or reading anything into it.
func quote(s string) string {
	return `"` + strings.NewReplacer(`\`, `\\`, `"`, `\"`, "%", "%%", "$", "$$").Replace(s) + `"`
}

// Enable returns a note about when it will happen.
func Enable(root string) (string, error) {
	exe, err := os.Executable()
	if err != nil {
		return "", err
	}
	path, err := unitPath(root)
	if err != nil {
		return "", err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return "", err
	}
	// RemainAfterExit keeps the servers in the unit, so that systemd asks them
	// to save and stop when the computer shuts down.
	text := fmt.Sprintf(`[Unit]
Description=Start Minecraft worlds again

[Service]
Type=oneshot
RemainAfterExit=yes
ExecStart=%s resume %s

[Install]
WantedBy=default.target
`, quote(exe), quote(root))
	if err := os.WriteFile(path, []byte(text), 0o644); err != nil {
		return "", err
	}
	if err := systemctl("daemon-reload"); err != nil {
		return "", err
	}
	if err := systemctl("enable", unitName(root)); err != nil {
		return "", err
	}
	return "This happens once you sign in. To have it happen as soon as the computer starts, run: loginctl enable-linger", nil
}

func Disable(root string) error {
	path, err := unitPath(root)
	if err != nil {
		return err
	}
	if _, err := os.Stat(path); errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err := systemctl("disable", unitName(root)); err != nil {
		return err
	}
	return os.Remove(path)
}
