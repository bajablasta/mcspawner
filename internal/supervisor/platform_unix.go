//go:build darwin || linux

package supervisor

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"golang.org/x/sys/unix"

	"mcspawner/internal/store"
)

// socketPath is short because macOS limits these paths to about 100 bytes, and
// sits in a folder only this account can open. Like the Windows pipe's name, it
// doesn't depend on what the app is called.
func socketPath(s store.Store) (string, error) {
	cache, err := os.UserCacheDir()
	if err != nil {
		return "", err
	}
	dir := filepath.Join(cache, "minecraft-supervisor")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return "", err
	}
	if err := os.Chmod(dir, 0o700); err != nil {
		return "", err
	}
	sum := sha256.Sum256([]byte(s.Root))
	return filepath.Join(dir, hex.EncodeToString(sum[:6])), nil
}

func dial(s store.Store) (net.Conn, error) {
	path, err := socketPath(s)
	if err != nil {
		return nil, err
	}
	return net.DialTimeout("unix", path+".sock", 500*time.Millisecond)
}

type lockedListener struct {
	net.Listener
	lock *os.File
}

func (l lockedListener) Close() error { return errors.Join(l.Listener.Close(), l.lock.Close()) }

// listen holds a lock for as long as it serves. The system releases it if the
// supervisor dies, so a leftover socket is safe to replace.
func listen(s store.Store) (net.Listener, error) {
	path, err := socketPath(s)
	if err != nil {
		return nil, err
	}
	lock, err := os.OpenFile(path+".lock", os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return nil, err
	}
	if err := unix.Flock(int(lock.Fd()), unix.LOCK_EX|unix.LOCK_NB); err != nil {
		lock.Close()
		if errors.Is(err, unix.EWOULDBLOCK) {
			return nil, errAlreadyServing
		}
		return nil, err
	}
	os.Remove(path + ".sock")
	l, err := net.Listen("unix", path+".sock")
	if err != nil {
		lock.Close()
		return nil, err
	}
	return lockedListener{l, lock}, nil
}

// startDetached launches this program in its own session, so that closing the
// terminal doesn't end it.
func startDetached(args ...string) error {
	exe, err := os.Executable()
	if err != nil {
		return err
	}
	cmd := exec.Command(exe, args...)
	cmd.Dir, _ = os.UserHomeDir() // don't pin whichever folder the terminal was in
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	if err := cmd.Start(); err != nil {
		return err
	}
	go cmd.Wait() // tidy up if it ends while we're still open
	return nil
}

// portUser names the program that listens on a port, or returns "".
func portUser(port string) string {
	out, _ := exec.Command("lsof", "-nP", "-iTCP:"+port, "-sTCP:LISTEN", "-Fc").Output()
	for line := range strings.Lines(string(out)) {
		if name, ok := strings.CutPrefix(strings.TrimSpace(line), "c"); ok {
			return name
		}
	}
	return ""
}

func serverAttr() *syscall.SysProcAttr { return &syscall.SysProcAttr{Setpgid: true} }

func allowInterrupts() {}

// Interrupt asks a server to save and exit.
func Interrupt(pid int) error { return unix.Kill(pid, unix.SIGTERM) }

func (p *process) interrupt() error {
	if !p.alive() {
		return errors.New("the server isn't running")
	}
	return Interrupt(p.pid)
}

// process is a server, whether or not this supervisor started it. The start
// time tells it apart from a later process that reuses the number.
type process struct {
	pid     int
	created int64
}

func openProcess(pid int) (*process, error) {
	created, err := startTime(pid)
	if err != nil {
		return nil, err
	}
	return &process{pid: pid, created: created}, nil
}

func (p *process) alive() bool {
	created, err := startTime(p.pid)
	return err == nil && created == p.created
}

func (p *process) wait() {
	for p.alive() {
		time.Sleep(300 * time.Millisecond)
	}
}

func (p *process) kill() error {
	if !p.alive() {
		return errors.New("the server isn't running")
	}
	return unix.Kill(p.pid, unix.SIGKILL)
}

func (p *process) close() {}
