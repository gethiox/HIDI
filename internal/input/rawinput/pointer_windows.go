package rawinput

import (
	"errors"
	"fmt"
	"runtime"
	"sync"
	"sync/atomic"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"

	"github.com/gethiox/HIDI/internal/control"
)

var (
	procGetCursorPos = user32.NewProc("GetCursorPos")
	procPeekMessage  = user32.NewProc("PeekMessageW")
)

// Constants from winuser.h for the pointer.
const (
	whMouseLL   = 14
	wmMouseMove = 0x0200
	wmApp       = 0x8000
	pmNoRemove  = 0
	// The messages that ask the pointer's thread to follow or not.
	wmFollow   = wmApp + 1
	wmUnfollow = wmApp + 2
)

// msllHook is MSLLHOOKSTRUCT: what the mouse hook is told of a movement.
type msllHook struct {
	pt        [2]int32
	mouseData uint32
	flags     uint32
	time      uint32
	extraInfo uintptr
}

// Pointer is the pointer of the system, which every mouse and touchpad
// moves: Windows does not say which of them moved it without Raw Input,
// and what a hook keeps from other programs Raw Input does not report
// either. It reports the movement as relative axes, in pixels, while it
// follows (see [Pointer.Follow]); then a low-level mouse hook sees every
// movement before the system does. Following is what costs: every program
// then waits for HIDI before the pointer moves, so the hook is there only
// while it is asked for.
//
// While it follows, Grab keeps the pointer where it is: the hook swallows
// every movement, and reports how far the pointer would have gone.
type Pointer struct {
	queue  *queue
	thread uint32
	done   chan struct{}
	hold   atomic.Bool
	close  sync.Once

	// The fields below belong to the pointer's thread.
	hook uintptr
	last [2]int32 // where the pointer is
}

// the pointer whose hook runs; there is only ever one.
var currentPointer atomic.Pointer[Pointer]

// OpenPointer starts the pointer, not following yet.
func OpenPointer() (*Pointer, error) {
	p := &Pointer{queue: newQueue(), done: make(chan struct{})}
	if !currentPointer.CompareAndSwap(nil, p) {
		return nil, errors.New("the pointer is already open")
	}
	ready := make(chan error, 1)
	go p.run(ready)
	if err := <-ready; err != nil {
		currentPointer.Store(nil)
		p.queue.close()
		return nil, err
	}
	return p, nil
}

// run is the pointer's thread: the hook is called on the thread that
// installed it, while that thread handles messages.
func (p *Pointer) run(ready chan<- error) {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	defer close(p.done)
	defer currentPointer.Store(nil)

	var instance windows.Handle
	if err := windows.GetModuleHandleEx(0, nil, &instance); err != nil {
		ready <- fmt.Errorf("finding the program's module: %w", err)
		return
	}
	// The thread has a message queue from its first look into it; only
	// then can messages be posted to it.
	var msg message
	procPeekMessage.Call(uintptr(unsafe.Pointer(&msg)), 0, 0, 0, pmNoRemove)
	p.thread = windows.GetCurrentThreadId()
	ready <- nil

	defer p.unhook()
	for {
		r, _, _ := procGetMessage.Call(uintptr(unsafe.Pointer(&msg)), 0, 0, 0)
		if int32(r) <= 0 {
			return // WM_QUIT
		}
		switch msg.message {
		case wmFollow:
			if p.hook != 0 {
				break
			}
			var pt [2]int32
			procGetCursorPos.Call(uintptr(unsafe.Pointer(&pt)))
			p.last = pt
			hook, _, _ := procSetWindowsHookEx.Call(whMouseLL, mouseHookCallback, uintptr(instance), 0)
			p.hook = hook
		case wmUnfollow:
			p.unhook()
		default:
			procDispatchMessage.Call(uintptr(unsafe.Pointer(&msg)))
		}
	}
}

// mouseHookCallback is mouseHook as Windows calls it, made once: Go has
// room for only so many callbacks.
var mouseHookCallback = windows.NewCallback(mouseHook)

func (p *Pointer) unhook() {
	if p.hook != 0 {
		procUnhookWindowsHookEx.Call(p.hook)
		p.hook = 0
	}
}

// mouseHook sees every movement of the pointer before the system does.
// Returning 1 swallows it: the pointer stays where it is.
func mouseHook(code int32, wParam, lParam uintptr) uintptr {
	p := currentPointer.Load()
	if code >= 0 && p != nil && wParam == wmMouseMove {
		// lParam is the address of a structure owned by Windows.
		info := *(*msllHook)(*(*unsafe.Pointer)(unsafe.Pointer(&lParam)))
		dx, dy := info.pt[0]-p.last[0], info.pt[1]-p.last[1]
		now := time.Now()
		if dx != 0 {
			p.queue.put(control.Event{Code: control.Relative(0), Value: float64(dx), Time: now})
		}
		if dy != 0 {
			p.queue.put(control.Event{Code: control.Relative(1), Value: float64(dy), Time: now})
		}
		if p.hold.Load() {
			return 1 // the pointer stays at last
		}
		p.last = info.pt
	}
	r, _, _ := procCallNextHookEx.Call(0, uintptr(code), wParam, lParam)
	return r
}

// Follow installs the hook, or removes it.
func (p *Pointer) Follow(on bool) error {
	msg := uintptr(wmUnfollow)
	if on {
		msg = wmFollow
	}
	if r, _, err := procPostThreadMessage.Call(uintptr(p.thread), msg, 0, 0); r == 0 {
		return err
	}
	return nil
}

// Info describes the pointer.
func (p *Pointer) Info() control.DeviceInfo {
	return control.DeviceInfo{Name: "Pointer", Type: control.DeviceMouse}
}

// Events returns the channel the movement arrives on.
func (p *Pointer) Events() <-chan control.Event { return p.queue.out }

// Err reports why the events ended.
func (p *Pointer) Err() error {
	select {
	case <-p.done:
		return ErrClosed
	default:
		return nil
	}
}

// Grab keeps the pointer where it is while it follows.
func (p *Pointer) Grab() error {
	p.hold.Store(true)
	return nil
}

// Release lets the pointer move again.
func (p *Pointer) Release() error {
	p.hold.Store(false)
	return nil
}

// Close removes the hook and ends the events.
func (p *Pointer) Close() error {
	p.close.Do(func() {
		p.hold.Store(false)
		procPostThreadMessage.Call(uintptr(p.thread), wmQuit, 0, 0)
		select {
		case <-p.done:
		case <-time.After(time.Second):
		}
		p.queue.close()
	})
	return nil
}
