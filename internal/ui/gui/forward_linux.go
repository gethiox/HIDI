//go:build (amd64 || arm64) && !cgo && !headless

package gui

import (
	"os"

	"github.com/ebitengine/purego"
	rl "github.com/gen2brain/raylib-go/raylib"
)

// The libraries a window is opened with ask for the front as a program
// that does so by itself, which many window managers decline: the window
// only asks for attention. Here it is the user who asked, by starting HIDI
// again, and the request of a task bar says so.

// x11Message is an XClientMessageEvent, and as large as any XEvent.
type x11Message struct {
	kind    int32
	_       uint64  // serial
	_       int32   // send_event
	_       uintptr // display
	window  uint64
	message uint64
	format  int32
	data    [5]int64
	_       [96]byte
}

const (
	x11ClientMessage = 33
	x11ToManager     = 1<<19 | 1<<20 // SubstructureNotifyMask | SubstructureRedirectMask
	x11FromUser      = 2             // the "source indication" of a task bar or pager
)

// x11Window returns the window's number for X11, or 0 on Wayland, where the
// library gives an address instead. It opens the window there wherever it
// finds the variable set, and says nowhere that it did.
func x11Window() uint64 {
	if _, wayland := os.LookupEnv("WAYLAND_DISPLAY"); wayland {
		return 0
	}
	return uint64(uintptr(rl.GetWindowHandle()))
}

// hasDisplay reports whether there is a desktop to open a window on. Without
// one the library would take over the screen of the text console.
func hasDisplay() bool {
	_, wayland := os.LookupEnv("WAYLAND_DISPLAY")
	_, x11 := os.LookupEnv("DISPLAY")
	return wayland || x11
}

// raise asks the desktop to bring the window to the front, and reports
// whether it is done with that: on Wayland a window cannot tell.
func raise() bool {
	if rl.IsWindowMinimized() {
		rl.RestoreWindow()
	}
	rl.SetWindowFocused()
	window := x11Window()
	if window == 0 {
		return false
	}
	// Without the library or the display, what was asked for above is all.
	if lib, err := purego.Dlopen("libX11.so.6", purego.RTLD_NOW); err == nil {
		raiseX11(lib, window)
	}
	return true
}

func raiseX11(lib uintptr, window uint64) {
	var (
		open     func(name *byte) uintptr
		rootOf   func(display uintptr) uint64
		intern   func(display uintptr, name string, onlyIfExists int32) uint64
		send     func(display uintptr, window uint64, propagate int32, mask int64, event *x11Message) int32
		property func(display uintptr, window, name uint64, offset, length int64, remove int32, kind uint64, isKind *uint64, format *int32, items, left *uint64, value **uint64) int32
		free     func(value *uint64) int32
		shut     func(display uintptr) int32
	)
	purego.RegisterLibFunc(&open, lib, "XOpenDisplay")
	purego.RegisterLibFunc(&rootOf, lib, "XDefaultRootWindow")
	purego.RegisterLibFunc(&intern, lib, "XInternAtom")
	purego.RegisterLibFunc(&send, lib, "XSendEvent")
	purego.RegisterLibFunc(&property, lib, "XGetWindowProperty")
	purego.RegisterLibFunc(&free, lib, "XFree")
	purego.RegisterLibFunc(&shut, lib, "XCloseDisplay")
	display := open(nil)
	if display == 0 {
		return
	}
	defer shut(display) // and sends what is waiting to be sent
	root := rootOf(display)
	// workspace reads a property that is the number of a workspace.
	workspace := func(of uint64, name string) (n int64, ok bool) {
		var kind, items, left uint64
		var format int32
		var value *uint64
		const cardinal = 6 // XA_CARDINAL
		if property(display, of, intern(display, name, 0), 0, 1, 0, cardinal, &kind, &format, &items, &left, &value) != 0 || value == nil {
			return 0, false
		}
		defer free(value)
		return int64(*value & (1<<32 - 1)), items == 1 && format == 32
	}
	tell := func(message string, data ...int64) {
		m := &x11Message{kind: x11ClientMessage, window: window, format: 32, message: intern(display, message, 0)}
		copy(m.data[:], data)
		send(display, root, 0, x11ToManager, m)
	}
	// It comes to the workspace the user is on, as a new one would, unless
	// it is on every one.
	const every = 1<<32 - 1
	here, ok := workspace(root, "_NET_CURRENT_DESKTOP")
	if is, known := workspace(window, "_NET_WM_DESKTOP"); ok && known && is != here && is != every {
		tell("_NET_WM_DESKTOP", here, x11FromUser)
	}
	tell("_NET_ACTIVE_WINDOW", x11FromUser)
}

// insist shows the window anew: a window that opens is shown where the
// user is, in front. It is for Wayland, where a window that is behind
// others or minimized neither knows nor can do anything about it.
func (f *forwarding) insist() (hidden bool) {
	// The library draws in step with the monitor by waiting for word of
	// the frame before, which never comes for a window hidden meanwhile: it
	// would never be drawn again. The pacer keeps the rate from here on.
	rl.ClearWindowState(rl.FlagVsyncHint)
	rl.SetWindowState(rl.FlagWindowHidden)
	return true
}
