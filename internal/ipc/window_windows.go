package ipc

import (
	"errors"
	"os"

	"golang.org/x/sys/windows"
)

// tryLockWindow takes the lock of the window if nobody has it.
func tryLockWindow(f *os.File) (bool, error) {
	at := windows.Overlapped{Offset: 1}
	err := windows.LockFileEx(windows.Handle(f.Fd()), windows.LOCKFILE_EXCLUSIVE_LOCK|windows.LOCKFILE_FAIL_IMMEDIATELY, 0, 1, 0, &at)
	if errors.Is(err, windows.ERROR_LOCK_VIOLATION) || errors.Is(err, windows.ERROR_IO_PENDING) {
		return false, nil
	}
	return err == nil, err
}

var allowSetForegroundWindow = windows.NewLazySystemDLL("user32.dll").NewProc("AllowSetForegroundWindow")

// allowForeground lets another process bring its window to the front, if
// this one may. Where it may not, the button in the task bar flashes.
func allowForeground(pid int) {
	if pid > 0 && allowSetForegroundWindow.Find() == nil {
		allowSetForegroundWindow.Call(uintptr(pid))
	}
}
