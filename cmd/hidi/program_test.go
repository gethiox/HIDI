package main

import (
	"context"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/gethiox/HIDI/internal/backend"
)

// asProgram has the test binary be hidi, for the tests of the whole
// program: how it starts, answers and stops, in a process of its own.
const asProgram = "HIDI_TEST_AS_PROGRAM"

func TestMain(m *testing.M) {
	if os.Args[0] == backend.GuardName || os.Getenv(asProgram) != "" {
		main()
		return
	}
	os.Exit(m.Run())
}

// program is a hidi that runs.
type program struct {
	t      *testing.T
	cmd    *exec.Cmd
	socket string
	exited chan error

	mu  sync.Mutex
	log strings.Builder
}

func (p *program) Write(b []byte) (int, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.log.Write(b)
}

func (p *program) output() string {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.log.String()
}

func hidi(ctx context.Context, args ...string) *exec.Cmd {
	cmd := exec.CommandContext(ctx, os.Args[0], args...)
	cmd.Env = append(os.Environ(), asProgram+"=1")
	return cmd
}

// startProgram starts hidi without a window, and waits until it runs.
func startProgram(t *testing.T) *program {
	t.Helper()
	if _, err := os.Stat("/dev/input"); err != nil && runtime.GOOS != "windows" {
		t.Skip("no input devices on this machine:", err)
	}
	p := &program{t: t, socket: filepath.Join(t.TempDir(), "s"), exited: make(chan error, 1)}
	p.cmd = hidi(context.Background(), "run", "-v", "--no-color", "--no-pony", "--config", "", "--socket", p.socket)
	p.cmd.Stdout, p.cmd.Stderr = p, p
	p.cmd.WaitDelay = time.Second
	ownGroup(p.cmd)
	if err := p.cmd.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		p.cmd.Process.Kill()
		if t.Failed() {
			t.Logf("the log of hidi:\n%s", p.output())
		}
	})
	go func() { p.exited <- p.cmd.Wait() }()
	for deadline := time.Now().Add(20 * time.Second); !strings.Contains(p.output(), "HIDI started"); time.Sleep(20 * time.Millisecond) {
		if len(p.exited) > 0 || time.Now().After(deadline) {
			t.Fatal("hidi did not start")
		}
	}
	return p
}

// ask runs another hidi that talks to the one that runs.
func (p *program) ask(command string) (string, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	out, err := hidi(ctx, command, "--socket", p.socket).CombinedOutput()
	return string(out), err
}

// stopsCleanly waits for the end that asking for it brought about.
func (p *program) stopsCleanly() {
	p.t.Helper()
	select {
	case err := <-p.exited:
		if err != nil || !strings.Contains(p.output(), "HIDI stopped") {
			p.t.Errorf("hidi did not stop cleanly: %v", err)
		}
	case <-time.After(15 * time.Second):
		p.dump() // says in the log what every goroutine waits for
		time.Sleep(time.Second)
		p.t.Fatal("hidi did not stop")
	}
}

// The program stops as it is asked to, in every way the system has.
func TestProgramStops(t *testing.T) {
	for name, stop := range waysToStop {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			p := startProgram(t)
			stop(t, p)
			p.stopsCleanly()
		})
	}
}

// Another hidi reads the state of the one that runs and changes it, and
// does not start a second one.
func TestProgramAnswers(t *testing.T) {
	t.Parallel()
	p := startProgram(t)
	for _, step := range []struct{ command, want string }{
		{"on", " is on"}, {"status", " is on"}, {"off", " is off"}, {"toggle", " is on"}, {"run", "already running"},
	} {
		if out, err := p.ask(step.command); (err != nil) != (step.command == "run") || !strings.Contains(out, step.want) {
			t.Errorf("hidi %s: %v, want %q:\n%s", step.command, err, step.want, out)
		}
	}
}

// Programs that ask for something and leave without waiting for the answer,
// as a window that is closed may, do no harm.
func TestProgramOutlivesClients(t *testing.T) {
	t.Parallel()
	p := startProgram(t)
	for range 100 {
		conn, err := net.Dial("unix", p.socket)
		if err != nil {
			t.Fatal(err)
		}
		conn.Write([]byte(`{"op":"watch","logs":100}` + "\n"))
		conn.Close()
	}
	time.Sleep(200 * time.Millisecond)
	if out, err := p.ask("status"); err != nil || strings.Contains(p.output(), "HIDI stopped") {
		t.Errorf("hidi status: %v\n%s", err, out)
	}
}
