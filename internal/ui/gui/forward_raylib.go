//go:build (linux || windows) && (amd64 || arm64) && !cgo && !headless

package gui

import (
	"time"

	rl "github.com/gen2brain/raylib-go/raylib"

	"github.com/gethiox/HIDI/internal/ipc"
)

// forwardWait is how long the desktop is given to bring the window to the
// front before the window insists. hiddenWait is how long it is hidden
// then, where that takes hiding it: hidden and shown in one go it has not
// been hidden at all to some desktops.
const (
	forwardWait = 400 * time.Millisecond
	hiddenWait  = 150 * time.Millisecond
)

// forwarding is a window on its way to the front.
type forwarding struct {
	insistAt  time.Time // when to look whether it got there
	showAt    time.Time // when to show it again, once it is hidden
	maximized bool
}

// carryOut does what another start of HIDI asks of the window that is
// open: it comes to the front, with what was asked for.
func (w *window) carryOut(ask ipc.WindowRequest) {
	if ask.Settings {
		w.gear.set(true, time.Now())
	}
	if ask.Edit != "" {
		w.editProfile(ask.Edit, "")
	}
	if !w.forward.showAt.IsZero() {
		return // on its way already
	}
	w.forward.insistAt = time.Time{}
	if !raise() {
		w.forward.insistAt = time.Now().Add(forwardWait)
	}
}

// follow sees to it that the window gets to the front.
func (f *forwarding) follow() {
	now := time.Now()
	switch {
	case !f.showAt.IsZero() && now.After(f.showAt):
		f.showAt = time.Time{}
		rl.ClearWindowState(rl.FlagWindowHidden)
		if f.maximized {
			rl.MaximizeWindow()
		}
		rl.SetWindowFocused()
	case !f.insistAt.IsZero() && now.After(f.insistAt):
		f.insistAt = time.Time{}
		if rl.IsWindowFocused() {
			return
		}
		f.maximized = rl.IsWindowMaximized()
		if f.insist() {
			f.showAt = now.Add(hiddenWait)
		}
	}
}
