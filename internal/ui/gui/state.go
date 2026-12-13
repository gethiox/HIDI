package gui

import (
	"encoding/json"
	"os"
	"path/filepath"
)

// State is how the window was left, as far as it takes that up again the
// next time: nothing the user sets, and so no part of the settings. It is
// kept in a file of its own among what HIDI notes for itself.
type State struct {
	// ShowInput lists the instruments whose keys, buttons and axes are
	// drawn, and ShowOutput those whose notes and controllers are, each
	// by [EntryKey].
	ShowInput  []string `json:"show_input"`
	ShowOutput []string `json:"show_output"`
	// HeldAsOneSeen says that the warning about keyboards Windows holds
	// as one was acknowledged, and is not shown again.
	HeldAsOneSeen bool `json:"held_as_one_seen,omitempty"`
	// Position is where the window's top left corner was on the screen
	// when it was last moved or closed, if it was noted.
	Position *Point `json:"position,omitempty"`
	// Size is how large the window was, in the units the window reports
	// its size in, when it was last resized or closed while neither
	// maximized nor minimized; Maximized says that it was maximized.
	Size      *Size `json:"size,omitempty"`
	Maximized bool  `json:"maximized,omitempty"`
	// NoPressChoice says that pressing a control on the device does not
	// choose it on the profile page; it does unless this was turned off.
	NoPressChoice bool `json:"no_press_choice,omitempty"`
}

// Size is the width and height of the window.
type Size struct {
	W int `json:"w"`
	H int `json:"h"`
}

// Reask returns the size to ask the window for so that it reports want,
// where asking for asked made it report got. Where the display is scaled,
// the size a window is asked for and the size it reports can be apart by
// the scale, differently on each system; the size that is kept is the one
// reported, so that it stays the same from start to start.
func Reask(want, asked, got Size) Size {
	if got.W <= 0 || got.H <= 0 {
		return want
	}
	return Size{(asked.W*want.W + got.W/2) / got.W, (asked.H*want.H + got.H/2) / got.H}
}

// Point is a place on the screen, in the system's screen coordinates.
type Point struct {
	X int `json:"x"`
	Y int `json:"y"`
}

// Screen is the room one monitor takes on the desktop.
type Screen struct{ X, Y, Width, Height int }

// grip is how much of the window's top edge, from its left corner, has
// to be on a monitor for the window to be put back where it was: enough
// of its title bar to take hold of and drag.
const (
	gripWide = 120
	gripHigh = 24
)

// OnScreen reports whether a window with its top left corner at p could
// be taken hold of on one of the screens: a window put back where it was
// last must not be lost on a monitor that is no longer there.
// Both ends of that stretch of the title bar have to be on a monitor,
// the same or two side by side.
func OnScreen(p Point, screens []Screen) bool {
	on := func(x, y int) bool {
		for _, s := range screens {
			if x >= s.X && y >= s.Y && x < s.X+s.Width && y < s.Y+s.Height {
				return true
			}
		}
		return false
	}
	return on(p.X, p.Y) && on(p.X+gripWide-1, p.Y+gripHigh-1)
}

// LoadState reads how the window was left. A file that is missing or
// cannot be read gives a window as it first is: the file is a
// convenience.
func LoadState(path string) State {
	var s State
	if path == "" {
		return s
	}
	if data, err := os.ReadFile(path); err == nil {
		if json.Unmarshal(data, &s) != nil {
			return State{}
		}
	}
	return s
}

// Save writes how the window is left, whole or not at all. An empty path
// keeps nothing.
func (s State) Save(path string) error {
	if path == "" {
		return nil
	}
	data, err := json.MarshalIndent(s, "", "  ")
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	return writeWhole(path, append(data, '\n'))
}
