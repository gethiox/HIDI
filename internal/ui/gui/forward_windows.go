//go:build (amd64 || arm64) && !cgo && !headless

package gui

import rl "github.com/gen2brain/raylib-go/raylib"

// hasDisplay reports whether there is a desktop to open a window on.
func hasDisplay() bool { return true }

// raise asks Windows to bring the window to the front, which it does for a
// window whose process was given the right to: see package ipc.
func raise() bool {
	if rl.IsWindowMinimized() {
		rl.RestoreWindow()
	}
	rl.SetWindowFocused()
	return false
}

// insist puts the window above all others for a moment, after which it
// stays on top of them. The keyboard stays where it is; that is up to
// Windows.
func (f *forwarding) insist() (hidden bool) {
	rl.SetWindowState(rl.FlagWindowTopmost)
	rl.ClearWindowState(rl.FlagWindowTopmost)
	return false
}
