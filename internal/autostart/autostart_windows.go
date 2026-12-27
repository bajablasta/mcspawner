// Package autostart has the system run "resume" when somebody signs in.
package autostart

import (
	"errors"
	"fmt"
	"os"
	"syscall"
	"unicode/utf16"

	"golang.org/x/sys/windows/registry"

	"mcspawner/internal/store"
)

const runKey = `Software\Microsoft\Windows\CurrentVersion\Run`

// maxCommand is the longest command that Windows documents for a Run entry.
const maxCommand = 260

// Enable returns a note about when it will happen.
func Enable(root string) (string, error) {
	exe, err := os.Executable()
	if err != nil {
		return "", err
	}
	// conhost --headless keeps a console window from flashing up.
	cmd := fmt.Sprintf("conhost.exe --headless %s resume %s", syscall.EscapeArg(exe), syscall.EscapeArg(root))
	if n := len(utf16.Encode([]rune(cmd))); n > maxCommand {
		return "", fmt.Errorf("Windows only runs startup commands up to %d characters, and this one is %d; use shorter folder paths", maxCommand, n)
	}
	k, _, err := registry.CreateKey(registry.CURRENT_USER, runKey, registry.SET_VALUE)
	if err != nil {
		return "", err
	}
	defer k.Close()
	if err := k.SetStringValue(store.Store{Root: root}.EntryName(), cmd); err != nil {
		return "", err
	}
	return "This happens once you sign in to Windows, not while it waits at the sign-in screen.", nil
}

func Disable(root string) error {
	k, err := registry.OpenKey(registry.CURRENT_USER, runKey, registry.SET_VALUE)
	if err != nil {
		return err
	}
	defer k.Close()
	if err := k.DeleteValue(store.Store{Root: root}.EntryName()); err != nil && !errors.Is(err, registry.ErrNotExist) {
		return err
	}
	return nil
}
