//go:build linux || windows

package ipc

import (
	"bufio"
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func controlSocket(t *testing.T) string {
	t.Helper()
	dir, err := os.MkdirTemp("", "hidi") // a socket's path must be short
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(dir) })
	return filepath.Join(dir, "control.sock")
}

func claim(t *testing.T, control string) *Window {
	t.Helper()
	w, err := ClaimWindow(t.Context(), control, WindowRequest{})
	if err != nil {
		t.Fatalf("becoming the window: %v", err)
	}
	if w.Unreachable != nil {
		t.Fatalf("the window cannot be reached: %v", w.Unreachable)
	}
	t.Cleanup(w.Close)
	return w
}

func impatient(t *testing.T, d time.Duration) {
	was := windowPatience
	windowPatience = d
	t.Cleanup(func() { windowPatience = was })
}

// A window that would be the second has the first come forward, with what
// it was asked for, and is not opened.
func TestSecondWindow(t *testing.T) {
	control := controlSocket(t)
	w := claim(t, control)
	want := WindowRequest{Settings: true, Edit: "/a/b.toml"}
	got := make(chan WindowRequest, 1)
	go func() {
		call := <-w.Calls()
		got <- call.WindowRequest
		call.Done()
	}()
	if _, err := ClaimWindow(t.Context(), control, want); !errors.Is(err, ErrWindowOpen) {
		t.Errorf("a second window: %v, want %v", err, ErrWindowOpen)
	}
	if r := <-got; r != want {
		t.Errorf("the window was asked for %+v, want %+v", r, want)
	}
	// The lock of the control socket is another one.
	s, err := Listen(control)
	if err != nil {
		t.Fatalf("HIDI starting while its window is open: %v", err)
	}
	s.Close()
	w.Close()
	claim(t, control)
}

// However many are started at the same moment, one is opened.
func TestWindowsAtTheSameMoment(t *testing.T) {
	control := controlSocket(t)
	var opened, forward atomic.Int32
	var all sync.WaitGroup
	for range 20 {
		all.Go(func() {
			w, err := ClaimWindow(t.Context(), control, WindowRequest{})
			switch {
			case errors.Is(err, ErrWindowOpen):
				forward.Add(1)
			case err != nil:
				t.Error(err)
			default:
				opened.Add(1)
				for forward.Load() < 19 {
					select {
					case call := <-w.Calls():
						call.Done()
					case <-time.After(time.Millisecond):
					}
				}
				w.Close()
			}
		})
	}
	all.Wait()
	if opened.Load() != 1 || forward.Load() != 19 {
		t.Errorf("%d windows opened and %d came forward, want 1 and 19", opened.Load(), forward.Load())
	}
}

// A window that hangs is not joined by a second one.
func TestHungWindow(t *testing.T) {
	impatient(t, 300*time.Millisecond)
	control := controlSocket(t)
	claim(t, control) // and carries out nothing
	if _, err := ClaimWindow(t.Context(), control, WindowRequest{}); !errors.Is(err, errWindowStuck) {
		t.Errorf("a window beside one that hangs: %v, want %v", err, errWindowStuck)
	}
	if err := ShowWindow(t.Context(), control, WindowRequest{}); !errors.Is(err, errWindowStuck) {
		t.Errorf("showing a window that hangs: %v, want %v", err, errWindowStuck)
	}
	// Nor is one whose socket is gone.
	os.Remove(WindowSocket(control))
	if _, err := ClaimWindow(t.Context(), control, WindowRequest{}); !errors.Is(err, errWindowStuck) {
		t.Errorf("a window beside one without a socket: %v, want %v", err, errWindowStuck)
	}
}

// HIDI started while its window closes opens one once that is done.
func TestWindowThatCloses(t *testing.T) {
	control := controlSocket(t)
	w := claim(t, control)
	next := make(chan error, 1)
	var closed atomic.Bool
	go func() {
		w, err := ClaimWindow(t.Context(), control, WindowRequest{})
		if !closed.Load() {
			t.Error("there were two windows")
		}
		w.Close()
		next <- err
	}()
	gone := make(chan error, 1)
	go func() { gone <- AwaitWindowClosed(t.Context(), control) }()
	time.Sleep(100 * time.Millisecond) // it has asked by now
	w.Closing()
	time.Sleep(100 * time.Millisecond)
	closed.Store(true)
	w.Close()
	if err := <-next; err != nil {
		t.Errorf("a window after the first: %v", err)
	}
	if err := <-gone; err != nil {
		t.Errorf("waiting for the window to close: %v", err)
	}
}

// Windows that are opened and closed all the time are never two.
func TestWindowsComeAndGo(t *testing.T) {
	control := controlSocket(t)
	var open, opened, forward atomic.Int32
	var all sync.WaitGroup
	for range 8 {
		all.Go(func() {
			for range 25 {
				w, err := ClaimWindow(t.Context(), control, WindowRequest{})
				if errors.Is(err, ErrWindowOpen) {
					forward.Add(1)
					continue
				}
				if err != nil {
					t.Error(err)
					return
				}
				opened.Add(1)
				if n := open.Add(1); n != 1 {
					t.Errorf("%d windows are open", n)
				}
				select {
				case call := <-w.Calls():
					call.Done()
				case <-time.After(time.Millisecond):
				}
				w.Closing()
				open.Add(-1)
				w.Close()
			}
		})
	}
	all.Wait()
	t.Logf("%d opened, %d came forward", opened.Load(), forward.Load())
}

// Giving up ends the wait.
func TestWindowGivenUp(t *testing.T) {
	control := controlSocket(t)
	claim(t, control)
	ctx, cancel := context.WithTimeout(t.Context(), 100*time.Millisecond)
	defer cancel()
	if _, err := ClaimWindow(ctx, control, WindowRequest{}); !errors.Is(err, context.DeadlineExceeded) {
		t.Errorf("a window that is no longer wanted: %v", err)
	}
	if err := AwaitWindowClosed(ctx, control); !errors.Is(err, context.DeadlineExceeded) {
		t.Errorf("waiting that was given up: %v", err)
	}
}

// A window that crashes leaves its socket behind, and nothing in the way
// of the next one.
func TestCrashedWindow(t *testing.T) {
	if control := os.Getenv("HIDI_TEST_WINDOW"); control != "" {
		if _, err := ClaimWindow(t.Context(), control, WindowRequest{}); err != nil {
			t.Fatal(err)
		}
		os.Stdout.WriteString("open\n")
		time.Sleep(time.Minute)
	}
	control := controlSocket(t)
	cmd := exec.Command(os.Args[0], "-test.run", "^TestCrashedWindow$")
	cmd.Env = append(os.Environ(), "HIDI_TEST_WINDOW="+control)
	out, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	if line, err := bufio.NewReader(out).ReadString('\n'); line != "open\n" {
		t.Errorf("the other window: %q, %v", line, err)
	}
	cmd.Process.Kill()
	cmd.Wait()
	if _, err := os.Lstat(WindowSocket(control)); err != nil {
		t.Errorf("the socket of a window that was killed: %v", err)
	}
	claim(t, control)
}
