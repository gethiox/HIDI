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
	procPeekMessage   = user32.NewProc("PeekMessageW")
	procGetCursorPos  = user32.NewProc("GetCursorPos")
	procClipCursor    = user32.NewProc("ClipCursor")
	procGetClipCursor = user32.NewProc("GetClipCursor")
	procGetMetrics    = user32.NewProc("GetSystemMetrics")
	// From Windows 10 1607 on; without it the thread is as the program.
	procSetThreadDpiAwarenessContext = user32.NewProc("SetThreadDpiAwarenessContext")
)

// Constants from winuser.h for the pointer.
const (
	wmApp        = 0x8000
	pmNoRemove   = 0
	rimTypeMouse = 0
	usageMouse   = 0x02
	// The messages that ask the pointer's thread to follow or not, and
	// to keep the pointer where it is or not.
	wmFollow    = wmApp + 1
	wmUnfollow  = wmApp + 2
	wmHold      = wmApp + 3
	wmLetGo     = wmApp + 4
	wmRightUp   = wmApp + 5  // the right button that was kept is up
	ridevRemove = 0x00000001 // no more raw input of the kind
	// GetSystemMetrics: the first screen, and every screen together.
	smCXScreen        = 0
	smCYScreen        = 1
	smXVirtualScreen  = 76
	smYVirtualScreen  = 77
	smCXVirtualScreen = 78
	smCYVirtualScreen = 79
	// DPI_AWARENESS_CONTEXT_PER_MONITOR_AWARE_V2: places in the pixels of
	// each screen, as they are.
	dpiPerMonitorAwareV2 = ^uintptr(3)
	// The low-level mouse hook, and the messages of the right button it
	// sees.
	whMouseLL      = 14
	wmRButtonDown  = 0x0204
	wmRButtonUp    = 0x0205
	llmhfInjected  = 0x01
	llmhfInjected2 = 0x02 // LLMHF_LOWER_IL_INJECTED
)

// btnRight is the Linux code of a mouse's right button.
var btnRight = control.Key(0x111)

// msLLHook is MSLLHOOKSTRUCT.
type msLLHook struct {
	pt        [2]int32
	mouseData uint32
	flags     uint32
	time      uint32
	extraInfo uintptr
}

// rect is RECT.
type rect struct{ left, top, right, bottom int32 }

// rawMouseData is RAWMOUSE, after the header of a message of Raw Input.
type rawMouseData struct {
	flags      uint16
	_          uint16
	buttons    uint32
	rawButtons uint32
	lastX      int32
	lastY      int32
	extra      uint32
}

// rawHID is RAWHID: the reports of a HID device in one message of Raw
// Input, count of them of size bytes each, after it.
type rawHID struct {
	size, count uint32
}

// Pointer is the pointer of the system, which every mouse and touchpad
// moves. While it follows (see [Pointer.Follow]) it reports how far the
// mice move, as relative axes in their own counts, read through Raw Input:
// as the devices report it, before the system makes a movement of the
// pointer of it, so that its acceleration, the scaling of the display and
// the edges of the screen change nothing.
//
// While it follows, Grab keeps the pointer where it is: it is confined to
// the pixel it is on, which keeps the mice's reports coming. Clicks still
// reach the system, except for the right button where CatchRight asks:
// a low-level mouse hook keeps it from the system while the pointer is
// held, and it is reported as BTN_RIGHT. Its release is kept and reported
// too, even after the pointer was let go of.
//
// While it follows, it also reads precision touchpads through Raw Input,
// and reports a finger on one as a touchpad does on Linux: BTN_TOUCH, and
// the axes X and Y for where the finger is (see touch.go). The touchpad
// reports its movement as a mouse's too; what makes use of it takes the
// one or the other.
type Pointer struct {
	queue  *queue
	thread uint32
	done   chan struct{}
	close  sync.Once

	// The fields below belong to the pointer's thread.
	hwnd      uintptr // the window Raw Input reports to
	following bool
	touch     bool // Raw Input reports the touchpads
	pads      map[uintptr]*touchReader
	motion    mouseMotion
	buf       []byte
	touched   []control.Event
	// held says that the pointer is kept where it is: confined to clip,
	// where it was confined to before otherwise.
	held   bool
	clip   rect
	before rect
	// instance is the program's module, for the hook; hook is the
	// low-level mouse hook while there is one, and rightDown says that
	// it kept the right button's press from the system.
	instance  windows.Handle
	hook      uintptr
	rightDown bool

	// catchRight says that the right button is to be kept from the
	// system while the pointer is held.
	catchRight atomic.Bool
}

// the pointer whose window receives Raw Input; there is only ever one.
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

// run is the pointer's thread: its window receives what Raw Input reports
// while the thread handles messages.
func (p *Pointer) run(ready chan<- error) {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	defer close(p.done)
	defer currentPointer.Store(nil)
	// Places in the pixels of the screens as they are, as ClipCursor and
	// GetCursorPos have them, whatever the program is.
	if procSetThreadDpiAwarenessContext.Find() == nil {
		procSetThreadDpiAwarenessContext.Call(dpiPerMonitorAwareV2)
	}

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
	// The window Raw Input reports to.
	className, _ := windows.UTF16PtrFromString("HIDI pointer")
	class := wndClassEx{wndProc: pointerProcCallback, instance: instance, className: className}
	class.size = uint32(unsafe.Sizeof(class))
	if r, _, err := procRegisterClassEx.Call(uintptr(unsafe.Pointer(&class))); r != 0 || errors.Is(err, windows.ERROR_CLASS_ALREADY_EXISTS) {
		p.hwnd, _, _ = procCreateWindowEx.Call(0, uintptr(unsafe.Pointer(className)), 0, 0, 0, 0, 0, 0, hwndMessage, 0, uintptr(instance), 0)
	}
	if p.hwnd == 0 {
		ready <- errors.New("no window for Raw Input could be made")
		return
	}
	p.instance = instance
	ready <- nil

	defer procDestroyWindow.Call(p.hwnd)
	defer p.hookRight(false)
	defer p.follow(false)
	for {
		r, _, _ := procGetMessage.Call(uintptr(unsafe.Pointer(&msg)), 0, 0, 0)
		if int32(r) <= 0 {
			return // WM_QUIT
		}
		switch msg.message {
		case wmFollow:
			p.follow(true)
		case wmUnfollow:
			p.follow(false)
		case wmHold:
			p.hold(true)
		case wmLetGo:
			p.hold(false)
		case wmRightUp:
			p.hookRight(p.held && p.catchRight.Load())
		default:
			procDispatchMessage.Call(uintptr(unsafe.Pointer(&msg)))
		}
	}
}

// follow asks Raw Input for the reports of mice and precision touchpads,
// in the background too, or asks it to stop. Not following, the pointer
// is not held either.
func (p *Pointer) follow(on bool) {
	if on == p.following {
		return
	}
	if !on {
		p.hold(false)
	}
	p.following = on
	p.motion.forget()
	mouse := rawInputDevice{usagePage: usagePageDesktop, usage: usageMouse, flags: ridevInputSink, target: p.hwnd}
	if !on {
		mouse.flags, mouse.target = ridevRemove, 0
	}
	procRegisterRawInputDevices.Call(uintptr(unsafe.Pointer(&mouse)), 1, unsafe.Sizeof(mouse))
	p.readTouchpads(on)
}

// hold confines the pointer to the pixel it is on, or lets it go back to
// where it was confined before: the whole of the screens, mostly.
func (p *Pointer) hold(on bool) {
	switch {
	case on && p.following && !p.held:
		var pt [2]int32
		procGetCursorPos.Call(uintptr(unsafe.Pointer(&pt)))
		procGetClipCursor.Call(uintptr(unsafe.Pointer(&p.before)))
		p.clip = rect{pt[0], pt[1], pt[0] + 1, pt[1] + 1}
		procClipCursor.Call(uintptr(unsafe.Pointer(&p.clip)))
		p.held = true
		p.hookRight(p.catchRight.Load())
	case !on && p.held:
		p.held = false
		if p.before == p.screens() {
			procClipCursor.Call(0)
		} else {
			procClipCursor.Call(uintptr(unsafe.Pointer(&p.before)))
		}
		// A right button that is down keeps the hook until it is up,
		// for the system not to see a release without its press.
		p.hookRight(p.rightDown)
	}
}

// hookRight installs the low-level mouse hook that keeps the right button
// from the system, or removes it. Windows calls the hook on this thread,
// while it waits for messages.
func (p *Pointer) hookRight(on bool) {
	switch {
	case on && p.hook == 0:
		p.hook, _, _ = procSetWindowsHookEx.Call(whMouseLL, mouseHookCallback, uintptr(p.instance), 0)
	case !on && p.hook != 0:
		procUnhookWindowsHookEx.Call(p.hook)
		p.hook, p.rightDown = 0, false
	}
}

// mouseHookCallback is mouseHook as Windows calls it, made once.
var mouseHookCallback = windows.NewCallback(mouseHook)

// mouseHook sees every click before other programs do. Returning 1
// swallows it: the right button's press while the pointer is held, and
// the release of a press it swallowed. What programs click is let through.
func mouseHook(code int32, wParam, lParam uintptr) uintptr {
	if p := currentPointer.Load(); p != nil && code >= 0 {
		// lParam is the address of a structure owned by Windows.
		info := *(*msLLHook)(*(*unsafe.Pointer)(unsafe.Pointer(&lParam)))
		if info.flags&(llmhfInjected|llmhfInjected2) == 0 {
			switch wParam {
			case wmRButtonDown:
				if p.held && p.catchRight.Load() {
					p.rightDown = true
					p.queue.put(control.Event{Code: btnRight, Value: 1, Time: time.Now()})
					return 1
				}
			case wmRButtonUp:
				if p.rightDown {
					p.rightDown = false
					p.queue.put(control.Event{Code: btnRight, Value: 0, Time: time.Now()})
					// The hook goes, unless the pointer is still held;
					// not from within the hook itself.
					procPostThreadMessage.Call(uintptr(p.thread), wmRightUp, 0, 0)
					return 1
				}
			}
		}
	}
	r, _, _ := procCallNextHookEx.Call(0, uintptr(code), wParam, lParam)
	return r
}

// keepHeld confines the pointer again where something else let it go:
// Windows does when another window comes to the front.
func (p *Pointer) keepHeld() {
	var now rect
	procGetClipCursor.Call(uintptr(unsafe.Pointer(&now)))
	if now != p.clip {
		procClipCursor.Call(uintptr(unsafe.Pointer(&p.clip)))
	}
}

// screens is where the pointer may be on every screen together.
func (p *Pointer) screens() rect {
	metric := func(i uintptr) int32 { r, _, _ := procGetMetrics.Call(i); return int32(r) }
	x, y := metric(smXVirtualScreen), metric(smYVirtualScreen)
	return rect{x, y, x + metric(smCXVirtualScreen), y + metric(smCYVirtualScreen)}
}

// span is how wide and high the first screen is, or every screen
// together, in pixels: where a device that tells where it is reports.
func span(virtual bool) [2]float64 {
	metric := func(i uintptr) float64 { r, _, _ := procGetMetrics.Call(i); return float64(int32(r)) }
	if virtual {
		return [2]float64{metric(smCXVirtualScreen), metric(smCYVirtualScreen)}
	}
	return [2]float64{metric(smCXScreen), metric(smCYScreen)}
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
		return // the mice still turn knobs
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
// of mice and touchpads.
func pointerProc(hwnd, msg, wParam, lParam uintptr) uintptr {
	if p := currentPointer.Load(); p != nil && uint32(msg) == wmInput {
		p.input(lParam)
	}
	r, _, _ := procDefWindowProc.Call(hwnd, msg, wParam, lParam)
	return r
}

// input handles one message from Raw Input: a report of a mouse, or
// reports of a touchpad.
func (p *Pointer) input(lParam uintptr) {
	if !p.following {
		return
	}
	headerSize := unsafe.Sizeof(rawInputHeader{})
	var size uint32
	procGetRawInputData.Call(lParam, ridInput, 0, uintptr(unsafe.Pointer(&size)), headerSize)
	if uintptr(size) < headerSize+unsafe.Sizeof(rawMouseData{}) && uintptr(size) < headerSize+unsafe.Sizeof(rawHID{}) {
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
	if header.typ == rimTypeMouse {
		if uintptr(len(data)) < headerSize+unsafe.Sizeof(rawMouseData{}) {
			return
		}
		m := (*rawMouseData)(unsafe.Pointer(&data[headerSize]))
		p.mouse(rawMouse{device: header.device, flags: m.flags, x: m.lastX, y: m.lastY})
		return
	}
	if header.typ != rimTypeHID || !p.touch || uintptr(len(data)) < headerSize+unsafe.Sizeof(rawHID{}) {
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

// mouse reports how far a mouse moved, and keeps a held pointer where it
// is.
func (p *Pointer) mouse(r rawMouse) {
	if p.held {
		p.keepHeld()
	}
	dx, dy := p.motion.moved(r, span)
	now := time.Now()
	if dx != 0 {
		p.queue.put(control.Event{Code: control.Relative(0), Value: dx, Time: now})
	}
	if dy != 0 {
		p.queue.put(control.Event{Code: control.Relative(1), Value: dy, Time: now})
	}
}

// Follow asks Raw Input for the reports of the mice and touchpads, or
// asks it to stop.
func (p *Pointer) Follow(on bool) error {
	msg := uintptr(wmUnfollow)
	if on {
		msg = wmFollow
	}
	return p.post(msg)
}

// post asks the pointer's thread to do something.
func (p *Pointer) post(msg uintptr) error {
	if r, _, err := procPostThreadMessage.Call(uintptr(p.thread), msg, 0, 0); r == 0 {
		return err
	}
	return nil
}

// CatchRight asks that the right button be kept from the system while the
// pointer is held, and reported as BTN_RIGHT; see [Pointer].
func (p *Pointer) CatchRight(on bool) { p.catchRight.Store(on) }

// Touchpad reports whether a precision touchpad is present, which tells
// where the finger is while the pointer follows.
func (p *Pointer) Touchpad() bool { return precisionTouchpad() }

// precisionTouchpad reports whether Windows lists a precision touchpad.
func precisionTouchpad() bool {
	handles, _ := deviceHandles()
	for _, h := range handles {
		if info, ok := deviceInfo(h); ok && info.typ == rimTypeHID && info.usagePage == pageDigitizer && info.usage == usageTouchpad {
			return true
		}
	}
	return false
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
func (p *Pointer) Grab() error { return p.post(wmHold) }

// Release lets the pointer move again.
func (p *Pointer) Release() error { return p.post(wmLetGo) }

// Close lets the pointer go and ends the events.
func (p *Pointer) Close() error {
	p.close.Do(func() {
		procPostThreadMessage.Call(uintptr(p.thread), wmQuit, 0, 0)
		select {
		case <-p.done:
		case <-time.After(time.Second):
		}
		p.queue.close()
	})
	return nil
}
