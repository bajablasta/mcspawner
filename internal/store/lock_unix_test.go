//go:build darwin || linux

package store

import (
	"io"
	"os"

	"golang.org/x/sys/unix"
)

func lockLikeMinecraft(f *os.File) error {
	return unix.FcntlFlock(f.Fd(), unix.F_SETLK, &unix.Flock_t{Type: unix.F_WRLCK, Whence: io.SeekStart})
}
