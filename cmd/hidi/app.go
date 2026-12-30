package main

import (
	"context"
	"errors"
	"log/slog"
	"os"
	"os/exec"
	"sync"
	"time"

	"github.com/gethiox/HIDI/internal/ipc"
	"github.com/gethiox/HIDI/internal/ui/tray"
)

// HIDI started without a command is an application: the instruments run,
// an icon sits in the tray, and the window is opened from the icon, or at
// once where the settings say so. The window is a process of its own, the
// same "hidi gui" anyone can start: it holds what a graphics driver may do
// away from the instruments, and gives all its memory back when closed.

// windowProcess is the window of the application.
type windowProcess struct {
	ctx    context.Context
	args   []string // of "hidi gui"
	socket string   // the control socket
	log    *slog.Logger

	mu      sync.Mutex
	running bool
	done    chan struct{} // closed when the window that runs has closed
	failed  bool          // the last window ended with an error
}

// broke reports whether the last window ended with an error, as it does
// when there is no display to open it on.
func (w *windowProcess) broke() bool {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.failed
}

// startWindow runs the window until it closes; tests replace it.
var startWindow = func(ctx context.Context, args []string) error {
	exe, err := os.Executable()
	if err != nil {
		return err
	}
	// A window opened by another start of HIDI is as good as this one.
	cmd := exec.CommandContext(ctx, exe, append([]string{"gui", "--wait"}, args...)...)
	prepareWindow(cmd)
	// Why a window could not be opened is said by the window.
	cmd.Stderr = os.Stderr
	cmd.WaitDelay = 2 * time.Second
	return cmd.Run()
}

// showWindow brings the window that is open to the front; tests replace it.
var showWindow = ipc.ShowWindow

// forward brings the window to the front, or opens it anew if it closed
// meanwhile.
func (w *windowProcess) forward(done <-chan struct{}) {
	ctx, cancel := context.WithCancel(w.ctx)
	defer cancel()
	go func() {
		select {
		case <-done:
			cancel()
		case <-ctx.Done():
		}
	}()
	err := showWindow(ctx, w.socket, ipc.WindowRequest{})
	if err == nil || w.ctx.Err() != nil {
		return
	}
	select {
	case <-done:
		w.open()
	default:
		w.log.Warn("window could not be brought to the front", "error", err)
	}
}

// open opens the window, or brings it to the front if it is open, and
// returns a channel that is closed when it has closed.
func (w *windowProcess) open() <-chan struct{} {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.running {
		go w.forward(w.done)
		return w.done
	}
	w.running, w.done = true, make(chan struct{})
	done := w.done
	go func() {
		err := startWindow(w.ctx, w.args)
		if err != nil && w.ctx.Err() == nil {
			w.log.Error("window failed to open or closed unexpectedly", "error", err)
		}
		w.mu.Lock()
		w.running, w.failed = false, err != nil && w.ctx.Err() == nil
		w.mu.Unlock()
		close(done)
	}()
	return done
}

// wait returns once no window is open.
func (w *windowProcess) wait() {
	w.mu.Lock()
	running, done := w.running, w.done
	w.mu.Unlock()
	if running {
		<-done
	}
}

// localHIDI is the HIDI of this very process, as the icon needs it.
type localHIDI struct {
	host ipc.Host
}

func (l localHIDI) Watch(ctx context.Context, logs int, onSnapshot func(ipc.Snapshot), onLog func(ipc.LogLine)) error {
	changes, stop := l.host.Changes.Listen()
	defer stop()
	for {
		onSnapshot(l.host.Snapshot())
		select {
		case <-ctx.Done():
			return nil
		case <-changes:
		}
		// An icon need not follow every note.
		select {
		case <-ctx.Done():
			return nil
		case <-time.After(100 * time.Millisecond):
		}
	}
}

// Toggle and ToggleLearning turn over in one step where the host can, as
// the control socket does: a click on the icon and the toggle of a device
// at the same moment then both count.
func (l localHIDI) Toggle(ctx context.Context) (ipc.Snapshot, error) {
	if l.host.Toggle != nil {
		l.host.Toggle()
	} else {
		l.host.SetActive(!l.host.Snapshot().Active)
	}
	return l.host.Snapshot(), nil
}

func (l localHIDI) ToggleLearning(ctx context.Context) (ipc.Snapshot, error) {
	switch {
	case l.host.SetLearning == nil:
	case l.host.ToggleLearning != nil:
		l.host.ToggleLearning()
	default:
		l.host.SetLearning(!l.host.Snapshot().Learning)
	}
	return l.host.Snapshot(), nil
}

// newTrayHost shows the icon; tests replace it.
var newTrayHost = tray.NewHost

// trayWait is how long a desktop is given to show the icon before HIDI
// takes it for a desktop without icons.
var trayWait = 2 * time.Second

// desktop is what the application has beside the instruments.
type desktop struct {
	// windowArgs are the options of the window, or nil if there cannot
	// be one: it needs the control socket.
	windowArgs []string
	socket     string // the control socket
	// show opens the window at once.
	show bool
	host ipc.Host
	log  *slog.Logger
	// quit ends HIDI.
	quit func()
	// failed, if set, is told when HIDI ends because it had nothing to
	// show itself with: no icon, and a window that could not be opened.
	failed func()
}

// fail ends HIDI after the window that stood in for the icon has closed.
func (d desktop) fail(w *windowProcess) {
	if w.broke() && d.failed != nil {
		d.failed()
	}
	d.quit()
}

// run shows the icon and opens the window when asked to, until ctx ends.
// Choosing to quit from the icon ends HIDI. Where the desktop has no place
// for an icon, the window is opened instead, and closing it ends HIDI:
// nothing else would show that HIDI runs, or offer a way to end it.
func (d desktop) run(ctx context.Context) {
	window := &windowProcess{ctx: ctx, args: d.windowArgs, socket: d.socket, log: d.log}
	host, err := newTrayHost()
	if err == nil {
		defer host.Close()
		// A desktop that is still starting gets a moment to show icons.
		for wait := trayWait; !tray.Shown(host) && wait > 0 && ctx.Err() == nil; wait -= trayWait / 20 {
			time.Sleep(trayWait / 20)
		}
		if !tray.Shown(host) {
			err = errors.New("desktop does not support tray icons; on GNOME, install the AppIndicator extension")
		}
	}
	if err != nil {
		if d.windowArgs == nil {
			d.log.Warn("tray icon and control socket unavailable; running in headless mode", "error", err)
			<-ctx.Done()
			return
		}
		d.log.Warn("tray icon unavailable; opening the window instead (closing it quits HIDI)", "error", err)
		closed := window.open()
		if host == nil {
			<-closed
			d.fail(window)
			return
		}
		// The icon may still come, with a panel that starts late. If it
		// has not by the time the window is closed, HIDI ends.
		go func() {
			<-closed
			if !tray.Shown(host) {
				d.fail(window)
			}
		}()
	}
	opts := tray.Options{QuitLabel: tray.QuitAllLabel}
	if d.windowArgs != nil {
		opts.Open = func() { window.open() }
		if d.show {
			window.open()
		}
	}
	if err := tray.Run(ctx, localHIDI{d.host}, host, d.log, opts); err != nil {
		d.log.Error("tray icon error", "error", err)
	}
	d.quit()
	window.wait()
}
