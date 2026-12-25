//go:build linux

package e2e

import (
	"os"
	"os/exec"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/gethiox/HIDI/internal/output/alsaseq"
)

// helper runs a program of others for as long as the test takes, and shows
// what it said should the test fail. The test is skipped where the program
// is not installed.
func helper(t *testing.T, env []string, name string, args ...string) *exec.Cmd {
	t.Helper()
	path, err := exec.LookPath(name)
	if err != nil {
		t.Skipf("%s is not installed", name)
	}
	var log syncBuffer
	cmd := exec.Command(path, args...)
	cmd.Env = append(os.Environ(), env...)
	cmd.Stdout, cmd.Stderr = &log, &log
	cmd.WaitDelay = time.Second
	// It ends with the test, whatever becomes of that.
	cmd.SysProcAttr = &syscall.SysProcAttr{Pdeathsig: syscall.SIGKILL}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		cmd.Process.Kill()
		cmd.Wait()
		if t.Failed() {
			t.Logf("the log of %s:\n%s", name, log.String())
		}
	})
	return cmd
}

// sourceWith waits for the MIDI port of another program whose name has the text
// in it, and returns its ID.
func sourceWith(t *testing.T, name string) (id string) {
	t.Helper()
	eventually(t, "a MIDI port of "+name, func() bool {
		sources, _ := alsaseq.Sources()
		for _, s := range sources {
			if strings.Contains(s.Name, name) {
				id = s.ID
			}
		}
		return id != ""
	})
	return id
}

// heard is what a MIDI port sends.
type heard chan string

func hear(t *testing.T, port string) heard {
	t.Helper()
	in, err := alsaseq.OpenInput("HIDI e2e")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { in.Close() })
	if _, err := in.Connect(port); err != nil {
		t.Fatal(err)
	}
	h := make(heard, 1000)
	go func() {
		for {
			msgs, err := in.Read(nil)
			if err != nil {
				return
			}
			for _, m := range msgs {
				h <- m.String()
			}
		}
	}()
	return h
}

// next expects one message, and no other before it.
func (h heard) next(t *testing.T, want string) {
	t.Helper()
	select {
	case m := <-h:
		if m != want {
			t.Fatalf("heard %q, want %q", m, want)
		}
	case <-time.After(10 * time.Second):
		t.Fatalf("not heard: %q", want)
	}
}
