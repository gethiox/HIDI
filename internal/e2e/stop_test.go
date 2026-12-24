//go:build linux

package e2e

import (
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/gethiox/HIDI/internal/input/evdev/uinput"
	"github.com/gethiox/HIDI/internal/output/alsaseq"
)

// running is a HIDI that runs, with a keyboard and something that listens
// to it.
type running struct {
	t        *testing.T
	binary   string
	kbd      *uinput.Device
	cmd      *exec.Cmd
	socket   string
	port     string
	log      *syncBuffer
	exited   chan struct{} // closed when HIDI has ended
	err      error         // of its end
	received chan string
}

// binaryOf returns the program to test, and skips the test without one.
func binaryOf(t *testing.T) string {
	t.Helper()
	binary := os.Getenv("HIDI_E2E_BINARY")
	if binary == "" {
		t.Skip("HIDI_E2E_BINARY is not set")
	}
	return binary
}

func newKeyboard(t *testing.T, name string, product uint16) *uinput.Device {
	t.Helper()
	keys := make([]uint16, 120)
	for i := range keys {
		keys[i] = uint16(i) + 1
	}
	kbd, err := uinput.Create(uinput.Spec{
		Name: name, Phys: "hidi-" + strings.ReplaceAll(name, " ", "-") + "/input0",
		Vendor: 0x1234, Product: product, Version: 1, Keys: keys,
	})
	if err != nil {
		t.Fatalf("creating the keyboard: %v", err)
	}
	t.Cleanup(func() { kbd.Close() })
	return kbd
}

// start runs HIDI, turned on, and listens to its keyboard. prepare may
// change the command before it starts.
func start(t *testing.T, name string, prepare func(*exec.Cmd)) *running {
	t.Helper()
	r := &running{t: t, binary: binaryOf(t), port: "HIDI " + name, log: &syncBuffer{}, exited: make(chan struct{}), received: make(chan string, 4096)}
	r.kbd = newKeyboard(t, name, 0x0e2f)
	r.socket = filepath.Join(t.TempDir(), "control.sock")
	r.cmd = exec.Command(r.binary, "run", "-v", "--on", "--no-color", "--config", "", "--socket", r.socket)
	r.cmd.Stdout, r.cmd.Stderr = r.log, r.log
	r.cmd.WaitDelay = time.Second
	if prepare != nil {
		prepare(r.cmd)
	}
	if err := r.cmd.Start(); err != nil {
		t.Fatal(err)
	}
	go func() {
		r.err = r.cmd.Wait()
		close(r.exited)
	}()
	t.Cleanup(func() {
		r.cmd.Process.Kill()
		<-r.exited
		if t.Failed() {
			t.Logf("the log of hidi run:\n%s", r.log.String())
		}
	})
	var source string
	eventually(t, "the MIDI device "+r.port, func() (found bool) {
		source, found = findSource(t, r.port)
		return found
	})
	in, err := alsaseq.OpenInput("HIDI e2e " + name)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { in.Close() })
	if _, err := in.Connect(source); err != nil {
		t.Fatal(err)
	}
	go func() {
		for {
			msgs, err := in.Read(nil)
			if err != nil {
				return
			}
			for _, m := range msgs {
				r.received <- m.String()
			}
		}
	}()
	// The keyboard plays once it is held.
	eventually(t, "HIDI to play", func() bool {
		r.key(keyZ, true)
		r.key(keyZ, false)
		select {
		case <-r.received:
			return true
		case <-time.After(50 * time.Millisecond):
			return false
		}
	})
	r.drain()
	return r
}

func (r *running) key(code uint16, down bool) {
	r.t.Helper()
	if err := r.kbd.Key(code, down); err != nil {
		r.t.Fatal(err)
	}
}

// drain throws away what arrives until nothing does for a moment.
func (r *running) drain() {
	for {
		select {
		case <-r.received:
		case <-time.After(150 * time.Millisecond):
			return
		}
	}
}

// expect waits for messages, in any order, with others in between.
func (r *running) expect(want ...string) {
	r.t.Helper()
	want = slices.Clone(want) // DeleteFunc clears what it was given
	deadline := time.After(5 * time.Second)
	for len(want) > 0 {
		select {
		case m := <-r.received:
			want = slices.DeleteFunc(want, func(w string) bool { return w == m })
		case <-deadline:
			r.t.Fatalf("not received: %q", want)
		}
	}
}

func (r *running) awaitExit() {
	r.t.Helper()
	select {
	case <-r.exited:
	case <-time.After(10 * time.Second):
		r.t.Fatal("HIDI did not end")
	}
}

const (
	keyX   = 45
	noteOn = "NoteOn ch=1 note="
)

// hold presses the keys of C0 and D0 and waits for both notes.
func (r *running) hold() {
	r.t.Helper()
	r.key(keyZ, true)
	r.key(keyX, true)
	r.expect(noteOn+"C0 velocity=64", noteOn+"D0 velocity=64")
}

var offs = []string{"NoteOff ch=1 note=C0 velocity=0", "NoteOff ch=1 note=D0 velocity=0"}

// A HIDI that is killed cannot end its notes; its guard does, on the same
// MIDI device, which then goes away.
func TestKilledHIDIEndsNotes(t *testing.T) {
	r := start(t, "E2E Killed", nil)
	r.hold()
	r.key(keyX, false)
	r.expect(offs[1])
	r.cmd.Process.Kill()
	r.expect(offs[0])
	r.awaitExit()
	eventually(t, "the MIDI device to go away", func() bool { _, found := findSource(t, r.port); return !found })
	r.drain()
	eventually(t, "the guard to end", func() bool { return len(guards(t)) == 0 })
}

// guards lists the processes of the guard.
func guards(t *testing.T) (found []string) {
	t.Helper()
	names, err := filepath.Glob("/proc/[0-9]*/comm")
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range names {
		if comm, _ := os.ReadFile(name); strings.TrimSpace(string(comm)) == alsaseq.GuardName {
			found = append(found, name)
		}
	}
	return found
}

// A device that is unplugged takes its MIDI device with it, guard or not.
func TestGuardLetsGoOfUnpluggedDevice(t *testing.T) {
	r := start(t, "E2E Unplugged", nil)
	r.hold()
	r.kbd.Close()
	r.expect(offs...)
	eventually(t, "the MIDI device to go away", func() bool { _, found := findSource(t, r.port); return !found })
	if n := len(guards(t)); n != 1 {
		t.Errorf("%d guards, want the one of the HIDI that runs", n)
	}
}

// Closing the terminal stops HIDI as an interrupt does. The signal comes
// twice, from the shell and from the terminal.
func TestTerminalClosedEndsNotes(t *testing.T) {
	if signal.Ignored(syscall.SIGHUP) {
		t.Skip("the tests run under nohup, and HIDI with them")
	}
	r := start(t, "E2E Hangup", nil)
	r.hold()
	for range 2 {
		if err := r.cmd.Process.Signal(syscall.SIGHUP); err != nil {
			t.Fatal(err)
		}
	}
	r.expect(offs...)
	r.awaitExit()
	if r.err != nil || !strings.Contains(r.log.String(), "HIDI stopped") {
		t.Errorf("HIDI did not stop cleanly: %v", r.err)
	}
}

// Under nohup HIDI goes on when the terminal is closed.
func TestNohup(t *testing.T) {
	r := start(t, "E2E Nohup", func(*exec.Cmd) { signal.Ignore(syscall.SIGHUP) })
	signal.Reset(syscall.SIGHUP)
	r.cmd.Process.Signal(syscall.SIGHUP)
	time.Sleep(300 * time.Millisecond)
	r.hold()
	r.cmd.Process.Signal(syscall.SIGTERM)
	r.expect(offs...)
	r.awaitExit()
	if r.err != nil {
		t.Errorf("HIDI ended with %v", r.err)
	}
}

// HIDI's output went to a program that has ended, as in "hidi | head". The
// next line of the log stops HIDI cleanly.
func TestClosedOutputEndsNotes(t *testing.T) {
	read, write, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	r := start(t, "E2E Pipe", func(cmd *exec.Cmd) { cmd.Stdout, cmd.Stderr = write, write })
	write.Close()
	r.hold()
	read.Close()
	exec.Command(r.binary, "off", "--socket", r.socket).Run() // is logged
	r.expect(offs...)
	r.awaitExit()
	if code := r.cmd.ProcessState.ExitCode(); code != 0 {
		t.Errorf("HIDI ended with %v", r.err)
	}
}
