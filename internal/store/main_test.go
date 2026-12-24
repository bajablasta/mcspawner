package store

import (
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
)

const holdLock = "MCSPAWNER_TEST_HOLD_LOCK"

// TestMain can also play the part of Minecraft with a world open. That has to
// be another process, since macOS and Linux don't lock a program out of its
// own files.
func TestMain(m *testing.M) {
	if path := os.Getenv(holdLock); path != "" {
		f, err := os.OpenFile(path, os.O_RDWR, 0)
		if err == nil {
			err = lockLikeMinecraft(f)
		}
		fmt.Println(err)
		io.Copy(io.Discard, os.Stdin) // until the test is done
		os.Exit(0)
	}
	os.Exit(m.Run())
}

// openInMinecraft locks a world the way a running game does.
func openInMinecraft(t *testing.T, world string) (closeWorld func()) {
	t.Helper()
	cmd := exec.Command(os.Args[0])
	cmd.Env = append(os.Environ(), holdLock+"="+filepath.Join(world, "session.lock"))
	in, _ := cmd.StdinPipe()
	out, _ := cmd.StdoutPipe()
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	var result string
	fmt.Fscanln(out, &result)
	if result != "<nil>" {
		t.Fatalf("couldn't lock: %s", result)
	}
	return func() { in.Close(); cmd.Wait() }
}
