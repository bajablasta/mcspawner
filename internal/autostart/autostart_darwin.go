// Package autostart has the system run "resume" when somebody signs in.
package autostart

import (
	"encoding/xml"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"mcspawner/internal/store"
)

func plistPath(root string) (string, error) {
	home, err := os.UserHomeDir()
	return filepath.Join(home, "Library", "LaunchAgents", store.Store{Root: root}.EntryName()+".plist"), err
}

func escape(s string) string {
	var b strings.Builder
	xml.EscapeText(&b, []byte(s))
	return b.String()
}

// Enable returns a note about when it will happen.
func Enable(root string) (string, error) {
	exe, err := os.Executable()
	if err != nil {
		return "", err
	}
	path, err := plistPath(root)
	if err != nil {
		return "", err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return "", err
	}
	// AbandonProcessGroup lets the servers carry on once "resume" has finished.
	text := fmt.Sprintf(`<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0">
<dict>
	<key>Label</key><string>%s</string>
	<key>ProgramArguments</key>
	<array>
		<string>%s</string>
		<string>resume</string>
		<string>%s</string>
	</array>
	<key>RunAtLoad</key><true/>
	<key>AbandonProcessGroup</key><true/>
</dict>
</plist>
`, store.Store{Root: root}.EntryName(), escape(exe), escape(root))
	if err := os.WriteFile(path, []byte(text), 0o644); err != nil {
		return "", err
	}
	return "This happens once you sign in to your Mac.", nil
}

func Disable(root string) error {
	path, err := plistPath(root)
	if err != nil {
		return err
	}
	if err := os.Remove(path); err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	return nil
}
