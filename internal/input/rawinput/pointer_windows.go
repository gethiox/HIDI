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
	wmFollow    = wmApp + 1
	wmUnfollow  = wmApp + 2
	ridevRemove = 0x00000001 // no more raw input of the kind
)

// rawHID is RAWHID: the reports of a HID device in one message of Raw
// Input, count of them of size bytes each, after it.
type rawHID struct {
	size, count uint32
}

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
//
// While it follows, it also reads precision touchpads through Raw Input,
// and reports a finger on one as a touchpad does on Linux: BTN_TOUCH, and
// the axes X and Y for where the finger is (see touch.go). The pointer's
// own movement then comes from that finger too; what makes use of it
// takes the one or the other.
type Pointer struct {
	queue  *queue
	thread uint32
	done   chan struct{}
	hold   atomic.Bool
	close  sync.Once

	// The fields below belong to the pointer's thread.
	hook    uintptr
	last    [2]int32 // where the pointer is
	hwnd    uintptr  // the window Raw Input reports to
	touch   bool     // Raw Input reports the touchpads
	pads    map[uintptr]*touchReader
	buf     []byte
	touched []control.Event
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
	// A window for Raw Input to report touchpads to. Without one the
	// pointer works still, without them.
	className, _ := windows.UTF16PtrFromString("HIDI pointer")
	class := wndClassEx{wndProc: pointerProcCallback, instance: instance, className: className}
	class.size = uint32(unsafe.Sizeof(class))
	if r, _, err := procRegisterClassEx.Call(uintptr(unsafe.Pointer(&class))); r != 0 || errors.Is(err, windows.ERROR_CLASS_ALREADY_EXISTS) {
		p.hwnd, _, _ = procCreateWindowEx.Call(0, uintptr(unsafe.Pointer(className)), 0, 0, 0, 0, 0, 0, hwndMessage, 0, uintptr(instance), 0)
	}
	ready <- nil

	defer func() {
		if p.hwnd != 0 {
			procDestroyWindow.Call(p.hwnd)
		}
	}()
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
			p.readTouchpads(true)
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
	p.readTouchpads(false)
}

// readTouchpads asks Raw Input for the reports of precision touchpads, in
// the background too, or asks it to stop.
func (p *Pointer) readTouchpads(on bool) {
	if p.hwnd == 0 || on == p.touch {
		return
	}
	request := rawInputDevice{usagePage: pageDigitizer, usage: usageTouchpad, flags: ridevInputSink, target: p.hwnd}
	if !on {
		request.flags, request.target = ridevRemove, 0
	}
	if r, _, _ := procRegisterRawInputDevices.Call(uintptr(unsafe.Pointer(&request)), 1, unsafe.Sizeof(request)); r == 0 && on {
		return // the pointer's movement still turns knobs
	}
	p.touch = on
	for handle, r := range p.pads {
		if r != nil {
			r.follow.unfollow()
		}
		if !on {
			delete(p.pads, handle) // the number may be given out again
		}
	}
}

// pointerProcCallback is pointerProc as Windows calls it, made once.
var pointerProcCallback = windows.NewCallback(pointerProc)

// pointerProc receives the messages of the pointer's window: the reports
// of touchpads.
func pointerProc(hwnd, msg, wParam, lParam uintptr) uintptr {
	if p := currentPointer.Load(); p != nil && uint32(msg) == wmInput {
		p.input(lParam)
	}
	r, _, _ := procDefWindowProc.Call(hwnd, msg, wParam, lParam)
	return r
}

// input handles one message from Raw Input: reports of a touchpad.
func (p *Pointer) input(lParam uintptr) {
	if !p.touch {
		return
	}
	headerSize := unsafe.Sizeof(rawInputHeader{})
	var size uint32
	procGetRawInputData.Call(lParam, ridInput, 0, uintptr(unsafe.Pointer(&size)), headerSize)
	if uintptr(size) < headerSize+unsafe.Sizeof(rawHID{}) {
		return
	}
	if int(size) > len(p.buf) {
		p.buf = make([]byte, size)
	}
	r, _, _ := procGetRawInputData.Call(lParam, ridInput, uintptr(unsafe.Pointer(&p.buf[0])), uintptr(unsafe.Pointer(&size)), headerSize)
	if int32(r) <= 0 || uintptr(r) < headerSize+unsafe.Sizeof(rawHID{}) {
		return
	}
	data := p.buf[:r]
	header := (*rawInputHeader)(unsafe.Pointer(&data[0]))
	if header.typ != rimTypeHID {
		return
	}
	if p.pads == nil {
		p.pads = map[uintptr]*touchReader{}
	}
	reader, known := p.pads[header.device]
	if !known {
		reader, _ = newTouchReader(header.device) // nil: of no use
		p.pads[header.device] = reader
	}
	if reader == nil {
		return
	}
	hidHeader := (*rawHID)(unsafe.Pointer(&data[headerSize]))
	reports := data[headerSize+unsafe.Sizeof(rawHID{}):]
	now := time.Now()
	for i := range int(hidHeader.count) {
		size := int(hidHeader.size)
		if size == 0 || (i+1)*size > len(reports) {
			break
		}
		p.touched = reader.read(reports[i*size:(i+1)*size], now, p.touched[:0])
		for _, ev := range p.touched {
			p.queue.put(ev)
		}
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
