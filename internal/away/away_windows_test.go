package away

import (
	"context"
	"log/slog"
	"testing"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

var (
	procFindWindow  = user32.NewProc("FindWindowW")
	procSendMessage = user32.NewProc("SendMessageW")
)

// The window takes the messages Windows sends of the session and of
// sleep, as Windows sends them; the system's own are not to be had in a
// test.
func TestWatchWindow(t *testing.T) {
	events := make(chan string, 32)
	h := Handler{
		Away:   func(why Reason) { events <- "away: " + why.String() },
		Back:   func(Reasons) { events <- "back" },
		Quiet:  func() { events <- "quiet" },
		Ending: func() { events <- "ending" },
	}
	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan error, 1)
	go func() { done <- Watch(ctx, slog.New(slog.DiscardHandler), h) }()
	class, _ := windows.UTF16PtrFromString("HIDI session")
	var hwnd uintptr
	for deadline := time.Now().Add(5 * time.Second); hwnd == 0; time.Sleep(5 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatal("no window")
		}
		hwnd, _, _ = procFindWindow.Call(uintptr(unsafe.Pointer(class)), 0)
	}
	send := func(msg, wParam uintptr) { procSendMessage.Call(hwnd, msg, wParam, 0) }
	expect := func(want ...string) {
		t.Helper()
		for _, w := range want {
			select {
			case got := <-events:
				if got != w {
					t.Fatalf("got %q, want %q", got, w)
				}
			default:
				t.Fatalf("nothing came; want %q", w)
			}
		}
	}
	// SendMessage returns once the window has answered.
	send(wmWTSSessionChange, wtsSessionLock)
	expect("away: " + Locked.String())
	send(wmPowerBroadcast, pbtSuspend)
	expect("quiet")
	send(wmPowerBroadcast, pbtResumeAutomatic)
	send(wmWTSSessionChange, wtsSessionUnlock)
	expect("back")
	send(wmWTSSessionChange, wtsConsoleDisconnect)
	expect("away: " + Elsewhere.String())
	send(wmWTSSessionChange, wtsConsoleConnect)
	expect("back")
	// Another program may keep the session from ending.
	send(wmEndSession, 0)
	send(wmEndSession, 1)
	expect("ending")
	cancel()
	select {
	case err := <-done:
		if err != nil {
			t.Error(err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("the watcher did not end")
	}
}
