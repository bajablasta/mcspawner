package supervisor

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"net"
	"os"
	"os/exec"
	"os/user"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"
	"unsafe"

	"github.com/Microsoft/go-winio"
	"golang.org/x/sys/windows"

	"mcspawner/internal/store"
)

var (
	kernel32          = windows.NewLazySystemDLL("kernel32.dll")
	procAttachConsole = kernel32.NewProc("AttachConsole")
	procFreeConsole   = kernel32.NewProc("FreeConsole")
	procSetHandler    = kernel32.NewProc("SetConsoleCtrlHandler")
	procGlobalMemory  = kernel32.NewProc("GlobalMemoryStatusEx")
	procMemoryInfo    = kernel32.NewProc("K32GetProcessMemoryInfo")
)

// pipeName differs per data folder, so a trial setup never meets the real one.
func pipeName(s store.Store) string {
	sum := sha256.Sum256([]byte(strings.ToLower(s.Root)))
	// This prefix never changes, so that two builds with different names still
	// find each other instead of both managing the same worlds.
	return `\\.\pipe\mc-server-manager-` + hex.EncodeToString(sum[:6])
}

func dial(s store.Store) (net.Conn, error) {
	timeout := 500 * time.Millisecond
	return winio.DialPipe(pipeName(s), &timeout)
}

func listen(s store.Store) (net.Listener, error) {
	u, err := user.Current()
	if err != nil {
		return nil, err
	}
	l, err := winio.ListenPipe(pipeName(s), &winio.PipeConfig{
		// Only this Windows account may connect.
		SecurityDescriptor: "D:P(A;;GA;;;" + u.Uid + ")",
	})
	if errors.Is(err, windows.ERROR_ACCESS_DENIED) {
		return nil, errAlreadyServing
	}
	return l, err
}

// TotalMemory is how much this computer has, or 0 if that can't be told.
func TotalMemory() uint64 {
	var m struct {
		length, load uint32
		total        uint64
		rest         [6]uint64
	}
	m.length = uint32(unsafe.Sizeof(m))
	if r, _, _ := procGlobalMemory.Call(uintptr(unsafe.Pointer(&m))); r == 0 {
		return 0
	}
	return m.total
}

// portUser names the program that listens on a port, or returns "".
func portUser(port string) string {
	cmd := exec.Command("netstat", "-ano", "-p", "TCP")
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true}
	out, _ := cmd.Output()
	for line := range strings.Lines(string(out)) {
		// Protocol, local address, remote address, state, process. Only a
		// listener has port 0 at the other end; the state is translated.
		f := strings.Fields(line)
		if len(f) < 5 || !strings.HasSuffix(f[1], ":"+port) || !strings.HasSuffix(f[2], ":0") {
			continue
		}
		pid, err := strconv.ParseUint(f[len(f)-1], 10, 32)
		if err != nil {
			continue
		}
		h, err := windows.OpenProcess(windows.PROCESS_QUERY_LIMITED_INFORMATION, false, uint32(pid))
		if err != nil {
			return ""
		}
		defer windows.CloseHandle(h)
		buf := make([]uint16, 1024)
		n := uint32(len(buf))
		if windows.QueryFullProcessImageName(h, 0, &buf[0], &n) != nil {
			return ""
		}
		return filepath.Base(windows.UTF16ToString(buf[:n]))
	}
	return ""
}

// serverAttr gives the server a hidden console of its own.
func serverAttr() *syscall.SysProcAttr {
	return &syscall.SysProcAttr{CreationFlags: windows.CREATE_NO_WINDOW}
}

// startDetached launches this program in the background, free of the terminal.
// Some terminals end everything they started when a tab closes, so it asks to
// leave that group and carries on without if that isn't allowed.
func startDetached(args ...string) error {
	exe, err := os.Executable()
	if err != nil {
		return err
	}
	var last error
	for _, flags := range []uint32{windows.DETACHED_PROCESS | windows.CREATE_BREAKAWAY_FROM_JOB, windows.DETACHED_PROCESS} {
		cmd := exec.Command(exe, args...)
		cmd.Dir, _ = os.UserHomeDir() // don't pin whichever folder the terminal was in
		cmd.SysProcAttr = &syscall.SysProcAttr{CreationFlags: flags, HideWindow: true}
		if last = cmd.Start(); last == nil {
			return cmd.Process.Release()
		}
	}
	return last
}

// Interrupt sends Ctrl+C to a hidden server, which makes Minecraft save and
// exit. It runs in its own short-lived process because a process can only be
// attached to one console.
func Interrupt(pid int) error {
	procFreeConsole.Call()
	if r, _, err := procAttachConsole.Call(uintptr(pid)); r == 0 {
		return err
	}
	procSetHandler.Call(0, 1) // don't interrupt ourselves
	err := windows.GenerateConsoleCtrlEvent(windows.CTRL_C_EVENT, 0)
	time.Sleep(200 * time.Millisecond)
	procFreeConsole.Call()
	return err
}

func (p *process) interrupt() error { return startDetached("interrupt", strconv.Itoa(p.pid)) }

// process is a handle to a server, whether or not this supervisor started it.
type process struct {
	h       windows.Handle
	pid     int
	created int64
}

func openProcess(pid int) (*process, error) {
	h, err := windows.OpenProcess(windows.PROCESS_QUERY_LIMITED_INFORMATION|windows.PROCESS_TERMINATE|windows.SYNCHRONIZE, false, uint32(pid))
	if err != nil {
		return nil, err
	}
	var created, exit, kernel, user windows.Filetime
	if err := windows.GetProcessTimes(h, &created, &exit, &kernel, &user); err != nil {
		windows.CloseHandle(h)
		return nil, err
	}
	return &process{h: h, pid: pid, created: created.Nanoseconds()}, nil
}

func (p *process) alive() bool {
	r, _ := windows.WaitForSingleObject(p.h, 0)
	return r == uint32(windows.WAIT_TIMEOUT)
}

func (p *process) wait()       { windows.WaitForSingleObject(p.h, windows.INFINITE) }
func (p *process) kill() error { return windows.TerminateProcess(p.h, 1) }
func (p *process) close()      { windows.CloseHandle(p.h) }

func (p *process) memory() uint64 {
	var c struct {
		cb, faults                               uint32
		peakWorkingSet, workingSet               uintptr
		peakPaged, paged, peakNonPaged, nonPaged uintptr
		pagefile, peakPagefile                   uintptr
	}
	c.cb = uint32(unsafe.Sizeof(c))
	if r, _, _ := procMemoryInfo.Call(uintptr(p.h), uintptr(unsafe.Pointer(&c)), uintptr(c.cb)); r == 0 {
		return 0
	}
	return uint64(c.workingSet)
}

// allowInterrupts undoes an inherited "ignore Ctrl+C" setting. Some shells pass
// it on, and the server would inherit it from us and ignore Interrupt.
func allowInterrupts() { procSetHandler.Call(0, 0) }
