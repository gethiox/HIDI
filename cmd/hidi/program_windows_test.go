package main

import (
	"os/exec"
	"syscall"
	"testing"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

// ownGroup has the console tell this program alone of a Ctrl+Break.
func ownGroup(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{CreationFlags: windows.CREATE_NEW_PROCESS_GROUP}
}

var waysToStop = map[string]func(*testing.T, *program){
	"interrupt": func(t *testing.T, p *program) {
		if err := windows.GenerateConsoleCtrlEvent(windows.CTRL_BREAK_EVENT, uint32(p.cmd.Process.Pid)); err != nil {
			t.Skip("the tests run without a console:", err)
		}
	},
	// What Windows sends to every window as the user signs out. The
	// answer comes once HIDI has stopped.
	"sign-out": func(t *testing.T, p *program) {
		user32 := windows.NewLazySystemDLL("user32.dll")
		const wmQueryEndSession, wmEndSession = 0x0011, 0x0016
		hwnd := sessionWindow(p.cmd.Process.Pid)
		for deadline := time.Now().Add(5 * time.Second); hwnd == 0 && time.Now().Before(deadline); time.Sleep(10 * time.Millisecond) {
			hwnd = sessionWindow(p.cmd.Process.Pid)
		}
		if hwnd == 0 {
			t.Fatal("hidi has no window that is told of the session")
		}
		send := user32.NewProc("SendMessageW")
		if ok, _, _ := send.Call(hwnd, wmQueryEndSession, 0, 0); ok == 0 {
			t.Error("hidi keeps the session from ending")
		}
		send.Call(hwnd, wmEndSession, 1, 0)
	},
}

// sessionWindow finds the window of the package away in a process.
func sessionWindow(pid int) uintptr {
	find := windows.NewLazySystemDLL("user32.dll").NewProc("FindWindowExW")
	class, _ := windows.UTF16PtrFromString("HIDI session")
	for hwnd := uintptr(0); ; {
		if hwnd, _, _ = find.Call(0, hwnd, uintptr(unsafe.Pointer(class)), 0); hwnd == 0 {
			return 0
		}
		var owner uint32
		windows.GetWindowThreadProcessId(windows.HWND(hwnd), &owner)
		if int(owner) == pid {
			return hwnd
		}
	}
}

func (p *program) dump() {} // nothing asks for it here
