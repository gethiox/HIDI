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

// heard is what the MIDI port of another program sends.
type heard struct {
	in   *alsaseq.Input
	name string
	msgs chan string
}

// hear listens to the port whose name has the text in it, whenever there is one:
// a program may make it anew. It returns once there is.
func hear(t *testing.T, name string) heard {
	t.Helper()
	in, err := alsaseq.OpenInput("HIDI e2e")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { in.Close() })
	h := heard{in: in, name: name, msgs: make(chan string, 1000)}
	go func() {
		for t.Context().Err() == nil {
			h.connect()
			time.Sleep(20 * time.Millisecond)
		}
	}()
	go func() {
		for {
			msgs, err := in.Read(nil)
			if err != nil {
				return
			}
			for _, m := range msgs {
				h.msgs <- m.String()
			}
		}
	}()
	eventually(t, "a MIDI port of "+name, h.connect)
	return h
}

// connect reports whether the port is there and listened to.
func (h heard) connect() (ok bool) {
	sources, _ := alsaseq.Sources()
	for _, s := range sources {
		if strings.Contains(s.Name, h.name) {
			_, err := h.in.Connect(s.ID)
			ok = ok || err == nil
		}
	}
	return ok
}

// next expects one message, and no other before it.
func (h heard) next(t *testing.T, want string) {
	t.Helper()
	select {
	case m := <-h.msgs:
		if m != want {
			t.Fatalf("heard %q, want %q", m, want)
		}
	case <-time.After(10 * time.Second):
		t.Fatalf("not heard: %q", want)
	}
}

// comes reports whether a message is heard soon, whatever else is.
func (h heard) comes(want string) bool {
	late := time.After(4 * time.Second)
	for {
		select {
		case m := <-h.msgs:
			if m == want {
				return true
			}
		case <-late:
			return false
		}
	}
}
