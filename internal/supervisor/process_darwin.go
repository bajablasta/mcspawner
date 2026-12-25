package supervisor

import (
	"errors"
	"os/exec"
	"strconv"
	"strings"

	"golang.org/x/sys/unix"
)

const zombie = 5 // SZOMB in sys/proc.h

// startTime is in microseconds. Finished processes that haven't been collected
// yet count as gone.
func startTime(pid int) (int64, error) {
	k, err := unix.SysctlKinfoProc("kern.proc.pid", pid)
	if err != nil {
		return 0, err
	}
	if int(k.Proc.P_pid) != pid || k.Proc.P_stat == zombie {
		return 0, errors.New("process has ended")
	}
	return k.Proc.P_starttime.Sec*1_000_000 + int64(k.Proc.P_starttime.Usec), nil
}

// TotalMemory is how much this computer has, or 0 if that can't be told.
func TotalMemory() uint64 {
	n, _ := unix.SysctlUint64("hw.memsize")
	return n
}

func (p *process) memory() uint64 {
	out, err := exec.Command("/bin/ps", "-o", "rss=", "-p", strconv.Itoa(p.pid)).Output()
	if err != nil {
		return 0
	}
	kb, _ := strconv.ParseUint(strings.TrimSpace(string(out)), 10, 64)
	return kb << 10
}
