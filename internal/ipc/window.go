package ipc

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

// Of the windows that show one HIDI there is one at a time. The process
// of the window holds a lock for as long as it lives, and answers on a
// socket of its own; another that would open a window finds the lock held,
// asks the window to come forward over that socket, and ends. The system
// lets go of the lock however the process ends, so nothing has to be
// cleared away after a crash, and HIDI itself need not run for any of it.
//
// The lock is on the second byte of the file whose first byte [Listen]
// locks: a file more in the state directory would be a stranger to
// earlier versions of HIDI.

// ErrWindowOpen is returned by [ClaimWindow] when the window is open
// already. It has been asked to come forward, and did.
var ErrWindowOpen = errors.New("the window is already open")

var errWindowStuck = errors.New("the window is already open but does not respond")

// windowPatience is how long a window is given to come forward. One that
// takes longer is not replaced by a second one.
var windowPatience = 10 * time.Second

// windowRetry is the pause between two attempts to reach the window or to
// become it: it may be about to open, or about to close.
const windowRetry = 50 * time.Millisecond

// WindowRequest is what the window is asked to show as it comes forward.
type WindowRequest struct {
	// Settings opens the settings page.
	Settings bool `json:"settings,omitempty"`
	// Edit is a profile file to open in the editor.
	Edit string `json:"edit,omitempty"`
}

// WindowCall is a request the window has yet to carry out.
type WindowCall struct {
	WindowRequest
	// Done is to be called once the window has come forward.
	Done func()
}

type windowHello struct {
	PID int `json:"pid"`
}

type windowAnswer struct {
	OK bool `json:"ok"`
}

// Window is the right to be the window of a HIDI. A nil Window is that of
// a window nobody can call.
type Window struct {
	lock     *os.File
	listener net.Listener
	calls    chan WindowCall
	stop     context.CancelFunc
	conns    sync.WaitGroup
	// Unreachable is why the window cannot be asked to come forward, if
	// it cannot. It is the only one all the same.
	Unreachable error
}

// WindowSocket returns the path of the socket of the window that shows the
// HIDI with the given control socket.
func WindowSocket(control string) string {
	return strings.TrimSuffix(control, ".sock") + "-window.sock"
}

func openWindowLock(control string) (*os.File, error) {
	if err := os.MkdirAll(filepath.Dir(control), 0o700); err != nil {
		return nil, fmt.Errorf("creating the directory of the control socket: %w", err)
	}
	lock, err := os.OpenFile(control+".lock", os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return nil, fmt.Errorf("opening the lock of the window: %w", err)
	}
	return lock, nil
}

// ClaimWindow makes the caller the window of the HIDI with the given
// control socket. If there is a window it is asked to come forward
// instead, and the error is [ErrWindowOpen]; after any error at all the
// caller must not open a window.
func ClaimWindow(ctx context.Context, control string, ask WindowRequest) (*Window, error) {
	lock, err := openWindowLock(control)
	if err != nil {
		return nil, err
	}
	ctx, cancel := context.WithTimeoutCause(ctx, windowPatience, errWindowStuck)
	defer cancel()
	for {
		ours, err := tryLockWindow(lock)
		if err != nil {
			lock.Close()
			return nil, fmt.Errorf("locking the window: %w", err)
		}
		if ours {
			return newWindow(control, lock), nil
		}
		if callWindow(ctx, control, ask) == nil {
			lock.Close()
			return nil, ErrWindowOpen
		}
		// It is about to open, or about to close.
		select {
		case <-ctx.Done():
			lock.Close()
			return nil, context.Cause(ctx)
		case <-time.After(windowRetry):
		}
	}
}

// ShowWindow asks the window to come forward, and keeps trying while it
// does not answer until ctx ends or its patience does.
func ShowWindow(ctx context.Context, control string, ask WindowRequest) error {
	ctx, cancel := context.WithTimeoutCause(ctx, windowPatience, errWindowStuck)
	defer cancel()
	for callWindow(ctx, control, ask) != nil {
		select {
		case <-ctx.Done():
			return context.Cause(ctx)
		case <-time.After(windowRetry):
		}
	}
	return nil
}

// AwaitWindowClosed returns once no window is open.
func AwaitWindowClosed(ctx context.Context, control string) error {
	lock, err := openWindowLock(control)
	if err != nil {
		return err
	}
	defer lock.Close() // and lets go of it
	for {
		if free, err := tryLockWindow(lock); free || err != nil {
			return err
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(4 * windowRetry):
		}
	}
}

// callWindow asks the window once.
func callWindow(ctx context.Context, control string, ask WindowRequest) error {
	var dialer net.Dialer
	conn, err := dialer.DialContext(ctx, "unix", WindowSocket(control))
	if err != nil {
		return err
	}
	defer conn.Close()
	stop := context.AfterFunc(ctx, func() { conn.Close() })
	defer stop()
	in := json.NewDecoder(conn)
	var hello windowHello
	if err := in.Decode(&hello); err != nil {
		return err
	}
	// Only a program the user has just dealt with may bring a window to
	// the front on Windows. That is this one; it passes the right on.
	allowForeground(hello.PID)
	if err := json.NewEncoder(conn).Encode(ask); err != nil {
		return err
	}
	var answer windowAnswer
	if err := in.Decode(&answer); err != nil {
		return err
	}
	if !answer.OK {
		return errors.New("the window did not come forward")
	}
	return nil
}

// newWindow starts to answer for the window whose lock is held.
func newWindow(control string, lock *os.File) *Window {
	ctx, stop := context.WithCancel(context.Background())
	w := &Window{lock: lock, calls: make(chan WindowCall), stop: stop}
	path := WindowSocket(control)
	// Whoever holds the lock is alone: a socket that is there was left
	// behind by a window that crashed.
	if err := os.Remove(path); err != nil && !errors.Is(err, os.ErrNotExist) {
		w.Unreachable = err
		return w
	}
	l, err := net.Listen("unix", path)
	if err != nil {
		w.Unreachable = err
		return w
	}
	os.Chmod(path, 0o600) // the directory keeps others out already
	w.listener = l
	w.conns.Go(func() {
		for {
			conn, err := l.Accept()
			if ctx.Err() != nil {
				if err == nil {
					conn.Close()
				}
				return
			}
			if err != nil {
				time.Sleep(100 * time.Millisecond) // momentary, as in Serve
				continue
			}
			w.conns.Go(func() { w.answer(ctx, conn) })
		}
	})
	return w
}

// answer hands the request of a connection to the window, and says so once
// it is done. It gives up when the other side does.
func (w *Window) answer(ctx context.Context, conn net.Conn) {
	defer conn.Close()
	stop := context.AfterFunc(ctx, func() { conn.Close() })
	defer stop()
	conn.SetDeadline(time.Now().Add(windowPatience))
	if json.NewEncoder(conn).Encode(windowHello{os.Getpid()}) != nil {
		return
	}
	line, err := bufio.NewReaderSize(conn, maxRequest).ReadSlice('\n')
	var ask WindowRequest
	if err != nil || json.Unmarshal(line, &ask) != nil {
		return
	}
	gone, left := context.WithCancel(ctx)
	defer left()
	go func() {
		defer left()
		conn.Read(make([]byte, 1)) // nothing more is sent: it returns when the other side leaves
	}()
	done := make(chan struct{})
	select {
	case w.calls <- WindowCall{ask, sync.OnceFunc(func() { close(done) })}:
	case <-gone.Done():
		return
	}
	select {
	case <-done:
		json.NewEncoder(conn).Encode(windowAnswer{OK: true})
	case <-gone.Done():
	}
}

// Calls are the requests for the window.
func (w *Window) Calls() <-chan WindowCall {
	if w == nil {
		return nil
	}
	return w.calls
}

// Closing says that the window is about to close and carries out no more
// requests. Those who asked wait for it to have closed, and open their own.
func (w *Window) Closing() {
	if w == nil {
		return
	}
	w.stop()
	if w.listener != nil {
		w.listener.Close() // also removes the socket file
	}
	w.conns.Wait()
}

// Close gives up the right to be the window, once the window has closed.
func (w *Window) Close() {
	if w == nil {
		return
	}
	w.Closing()
	w.lock.Close()
}
