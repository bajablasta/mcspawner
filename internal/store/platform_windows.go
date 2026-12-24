package store

import (
	"os"
	"path/filepath"

	"golang.org/x/sys/windows"
)

func defaultRoot() string { return `C:\MinecraftServer` }

func minecraftDir() string { return filepath.Join(os.Getenv("APPDATA"), ".minecraft") }

func lockFile(f *os.File) error {
	const flags = windows.LOCKFILE_EXCLUSIVE_LOCK | windows.LOCKFILE_FAIL_IMMEDIATELY
	return windows.LockFileEx(windows.Handle(f.Fd()), flags, 0, ^uint32(0), ^uint32(0)>>1, &windows.Overlapped{})
}
