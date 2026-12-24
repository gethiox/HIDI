package away

import (
	"context"
	"errors"
	"fmt"
	"runtime"
	"sync"
	"unsafe"

	"golang.org/x/sys/windows"
)

var (
	user32                = windows.NewLazySystemDLL("user32.dll")
	wtsapi                = windows.NewLazySystemDLL("wtsapi32.dll")
	procRegisterClassEx   = user32.NewProc("RegisterClassExW")
	procCreateWindowEx    = user32.NewProc("CreateWindowExW")
	procDestroyWindow     = user32.NewProc("DestroyWindow")
	procDefWindowProc     = user32.NewProc("DefWindowProcW")
	procGetMessage        = user32.NewProc("GetMessageW")
	procDispatchMessage   = user32.NewProc("DispatchMessageW")
	procPostMessage       = user32.NewProc("PostMessageW")
	procPostQuitMessage   = user32.NewProc("PostQuitMessage")
	procRegisterSession   = wtsapi.NewProc("WTSRegisterSessionNotification")
	procUnregisterSession = wtsapi.NewProc("WTSUnRegisterSessionNotification")
	procSetWinEventHook   = user32.NewProc("SetWinEventHook")
	procUnhookWinEvent    = user32.NewProc("UnhookWinEvent")
	procOpenInputDesktop  = user32.NewProc("OpenInputDesktop")
	procCloseDesktop      = user32.NewProc("CloseDesktop")
	procGetThreadDesktop  = user32.NewProc("GetThreadDesktop")
	procGetObjectInfo     = user32.NewProc("GetUserObjectInformationW")
)

const (
	wmClose              = 0x0010
	wmDestroy            = 0x0002
	wmEndSession         = 0x0016
	wmPowerBroadcast     = 0x0218
	wmWTSSessionChange   = 0x02B1
	notifyForThisSession = 0

	// WM_WTSSESSION_CHANGE's reasons.
	wtsConsoleConnect    = 0x1
	wtsConsoleDisconnect = 0x2
	wtsRemoteConnect     = 0x3
	wtsRemoteDisconnect  = 0x4
	wtsSessionLock       = 0x7
	wtsSessionUnlock     = 0x8

	// WM_POWERBROADCAST's events.
	pbtSuspend         = 0x4
	pbtResumeSuspend   = 0x7
	pbtResumeAutomatic = 0x12

	eventSystemDesktopSwitch = 0x0020
	winEventOutOfContext     = 0x0000
	uoiName                  = 2
	desktopReadObjects       = 0x0001
)

type wndClassEx struct {
	size       uint32
	style      uint32
	wndProc    uintptr
	clsExtra   int32
	wndExtra   int32
	instance   windows.Handle
	icon       windows.Handle
	cursor     windows.Handle
	background windows.Handle
	menuName   *uint16
	className  *uint16
	iconSm     windows.Handle
}

type message struct {
	hwnd    uintptr
	message uint32
	wParam  uintptr
	lParam  uintptr
	time    uint32
	pt      [2]int32
	private uint32
}

// The window's procedure is called on the window's thread, and finds the
// tracker there.
var (
	currentMu sync.Mutex
	current   *tracker
)

var (
	procCallback  = windows.NewCallback(windowProc)
	eventCallback = windows.NewCallback(winEventProc)
)

// desktops says that the desktop that has the input can be told; it
// belongs to the window's thread. See [inputHere].
var desktops bool

// desktopName returns the name of a desktop, or "" where it is not told.
func desktopName(desktop uintptr) string {
	var name [256]uint16
	var need uint32
	if r, _, _ := procGetObjectInfo.Call(desktop, uoiName, uintptr(unsafe.Pointer(&name[0])), uintptr(len(name)*2), uintptr(unsafe.Pointer(&need))); r == 0 {
		return ""
	}
	return windows.UTF16ToString(name[:])
}

// inputHere reports whether the desktop that has the input is the one
// HIDI's windows are on. Windows does not let a program open the secure
// desktop, that of the lock screen, of Ctrl+Alt+Del and of the prompts of
// the User Account Control, so while it has the input, opening the input
// desktop fails.
func inputHere() bool {
	own, _, _ := procGetThreadDesktop.Call(uintptr(windows.GetCurrentThreadId()))
	name := desktopName(own)
	input, _, _ := procOpenInputDesktop.Call(0, 0, desktopReadObjects)
	if input == 0 {
		return false
	}
	defer procCloseDesktop.Call(input)
	return name != "" && desktopName(input) == name
}

// desktopSwitched looks at which desktop has the input. Every switch may
// have kept keys from HIDI, even one that is over by the time HIDI looks,
// as a quick prompt of the User Account Control can be.
func desktopSwitched(t *tracker) {
	if t == nil || !desktops {
		return
	}
	t.setOrMissed(Secure, !inputHere())
}

// desktopBack ends Secure if the input is on HIDI's desktop again, for
// where the switch back went untold.
func desktopBack(t *tracker) {
	if t != nil && desktops && t.on[Secure] && inputHere() {
		t.set(Secure, false)
	}
}

// winEventProc is told of the switches between desktops, on the window's
// thread.
func winEventProc(hook, event, hwnd, object, child, thread, at uintptr) uintptr {
	if uint32(event) == eventSystemDesktopSwitch {
		currentMu.Lock()
		t := current
		currentMu.Unlock()
		desktopSwitched(t)
	}
	return 0
}

// watch follows the session through a window that is never shown: it is
// told of the session's lock and of its connection to the screen by the
// terminal services, and of sleep by the power broadcasts, which go to
// windows of the top level only. The window answers the broadcast that
// the system is about to sleep once HIDI is quiet; the system gives it
// about two seconds.
func watch(ctx context.Context, t *tracker) error {
	currentMu.Lock()
	if current != nil {
		currentMu.Unlock()
		return errors.New("session is already being monitored")
	}
	current = t
	currentMu.Unlock()
	defer func() {
		currentMu.Lock()
		current = nil
		currentMu.Unlock()
	}()

	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	var instance windows.Handle
	if err := windows.GetModuleHandleEx(0, nil, &instance); err != nil {
		return fmt.Errorf("finding the program's module: %w", err)
	}
	className, _ := windows.UTF16PtrFromString("HIDI session")
	class := wndClassEx{wndProc: procCallback, instance: instance, className: className}
	class.size = uint32(unsafe.Sizeof(class))
	if r, _, err := procRegisterClassEx.Call(uintptr(unsafe.Pointer(&class))); r == 0 && !errors.Is(err, windows.ERROR_CLASS_ALREADY_EXISTS) {
		return fmt.Errorf("registering the window class: %w", err)
	}
	hwnd, _, err := procCreateWindowEx.Call(0, uintptr(unsafe.Pointer(className)), 0, 0, 0, 0, 0, 0, 0, 0, uintptr(instance), 0)
	if hwnd == 0 {
		return fmt.Errorf("creating the window: %w", err)
	}
	if r, _, err := procRegisterSession.Call(hwnd, notifyForThisSession); r == 0 {
		t.log.Debug("screen lock detection unavailable; sleep detection active", "error", err)
	} else {
		defer procUnregisterSession.Call(hwnd)
	}
	// A secure desktop has the input when HIDI starts only where the
	// input desktop cannot be told at all, as in a service: HIDI is
	// started by its user, on the desktop. There switches are not
	// followed, lest HIDI take itself for away for good.
	desktops = inputHere()
	if !desktops {
		t.log.Debug("active desktop detection unavailable")
	} else if hook, _, err := procSetWinEventHook.Call(eventSystemDesktopSwitch, eventSystemDesktopSwitch, 0, eventCallback, 0, 0, winEventOutOfContext); hook == 0 {
		desktops = false
		t.log.Debug("desktop switch detection unavailable", "error", err)
	} else {
		defer procUnhookWinEvent.Call(hook)
	}

	stop := context.AfterFunc(ctx, func() { procPostMessage.Call(hwnd, wmClose, 0, 0) })
	defer stop()
	var msg message
	for {
		r, _, _ := procGetMessage.Call(uintptr(unsafe.Pointer(&msg)), 0, 0, 0)
		if int32(r) <= 0 {
			return nil
		}
		procDispatchMessage.Call(uintptr(unsafe.Pointer(&msg)))
	}
}

func windowProc(hwnd, msg, wParam, lParam uintptr) uintptr {
	currentMu.Lock()
	t := current
	currentMu.Unlock()
	switch uint32(msg) {
	case wmWTSSessionChange:
		if t == nil {
			break
		}
		switch wParam {
		case wtsSessionLock:
			t.set(Locked, true)
		case wtsSessionUnlock:
			t.set(Locked, false)
			desktopBack(t)
		case wtsConsoleDisconnect, wtsRemoteDisconnect:
			t.set(Elsewhere, true)
		case wtsConsoleConnect, wtsRemoteConnect:
			t.set(Elsewhere, false)
			desktopBack(t)
		}
		return 0
	case wmPowerBroadcast:
		if t == nil {
			break
		}
		switch wParam {
		case pbtSuspend:
			t.set(Asleep, true) // returns once HIDI is quiet
		case pbtResumeSuspend, pbtResumeAutomatic:
			t.set(Asleep, false)
			desktopBack(t)
		}
		return 1
	case wmEndSession:
		// wParam is 0 where another program kept the session from ending.
		if t != nil && wParam != 0 {
			t.log.Info("session ending; stopping HIDI")
			if t.h.Ending != nil {
				t.h.Ending()
			}
		}
		return 0
	case wmClose:
		procDestroyWindow.Call(hwnd)
		return 0
	case wmDestroy:
		procPostQuitMessage.Call(0)
		return 0
	}
	r, _, _ := procDefWindowProc.Call(hwnd, msg, wParam, lParam)
	return r
}
