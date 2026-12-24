//go:build darwin || linux

package store

import (
	"io"
	"os"
	"path/filepath"
	"runtime"

	"golang.org/x/sys/unix"
)

func home() string {
	dir, _ := os.UserHomeDir()
	return dir
}

func defaultRoot() string { return filepath.Join(home(), "MinecraftServer") }

func minecraftDir() string {
	if runtime.GOOS == "darwin" {
		return filepath.Join(home(), "Library", "Application Support", "minecraft")
	}
	return filepath.Join(home(), ".minecraft")
}

// lockFile takes a shared lock, which needs no write access to the original.
// Minecraft's own lock is exclusive, so each still keeps the other out.
func lockFile(f *os.File) error {
	return unix.FcntlFlock(f.Fd(), unix.F_SETLK, &unix.Flock_t{Type: unix.F_RDLCK, Whence: io.SeekStart})
}
