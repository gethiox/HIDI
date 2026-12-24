package priority

import (
	"context"
	"unsafe"

	"golang.org/x/sys/windows"
)

// raise does it once for the whole process. Windows itself has the
// programs that a program of a high priority starts run at the normal one.
//
// It also tells Windows not to save power on HIDI. By itself Windows may
// take a program that shows no window for one that can wait, and run it
// slowly.
func raise(context.Context) string {
	const (
		processPowerThrottling = 4 // of PROCESS_INFORMATION_CLASS
		executionSpeed         = 0x1
		ignoreTimerResolution  = 0x4
	)
	throttling := struct{ version, control, state uint32 }{1, executionSpeed | ignoreTimerResolution, 0}
	set := windows.NewLazySystemDLL("kernel32.dll").NewProc("SetProcessInformation")
	if set.Find() == nil {
		set.Call(uintptr(windows.CurrentProcess()), processPowerThrottling, uintptr(unsafe.Pointer(&throttling)), unsafe.Sizeof(throttling))
	}
	if err := windows.SetPriorityClass(windows.CurrentProcess(), windows.HIGH_PRIORITY_CLASS); err != nil {
		return ""
	}
	return "high"
}
