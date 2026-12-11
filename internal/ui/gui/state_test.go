package gui

import (
	"os"
	"path/filepath"
	"slices"
	"testing"
)

func TestWindowState(t *testing.T) {
	path := filepath.Join(t.TempDir(), "state", "window.json")
	// Nothing kept yet, and nowhere to keep anything.
	if s := LoadState(path); len(s.ShowInput) != 0 || len(s.ShowOutput) != 0 {
		t.Errorf("a state before any was kept: %+v", s)
	}
	if err := (State{ShowInput: []string{"x"}}).Save(""); err != nil {
		t.Errorf("keeping nothing: %v", err)
	}

	s := State{ShowInput: []string{"Pad | gamepad | usb-1"}, ShowOutput: []string{"Board | keyboard | "}, HeldAsOneSeen: true}
	if err := s.Save(path); err != nil {
		t.Fatal(err)
	}
	got := LoadState(path)
	if !slices.Equal(got.ShowInput, s.ShowInput) || !slices.Equal(got.ShowOutput, s.ShowOutput) || !got.HeldAsOneSeen {
		t.Errorf("read back: %+v", got)
	}
	// A file that is no state gives a window as it first is.
	os.WriteFile(path, []byte("{nonsense"), 0o644)
	if got := LoadState(path); len(got.ShowInput) != 0 {
		t.Errorf("read from nonsense: %+v", got)
	}
}

// Where the window was is kept with the rest, and the window goes back
// there only where a monitor still shows enough of it to take hold of.
func TestWindowPosition(t *testing.T) {
	path := filepath.Join(t.TempDir(), "window.json")
	if err := (State{Position: &Point{X: 1930, Y: -40}}).Save(path); err != nil {
		t.Fatal(err)
	}
	if got := LoadState(path).Position; got == nil || *got != (Point{1930, -40}) {
		t.Errorf("read back: %+v", got)
	}
	if got := LoadState(filepath.Join(t.TempDir(), "none.json")).Position; got != nil {
		t.Errorf("a position before any was kept: %+v", got)
	}

	two := []Screen{{0, 0, 1920, 1080}, {1920, -200, 2560, 1440}}
	for _, tt := range []struct {
		p    Point
		want bool
	}{
		{Point{100, 100}, true},
		{Point{0, 0}, true},
		{Point{1930, -40}, true},       // on the second monitor, above the first
		{Point{1850, 100}, true},       // its title bar reaches onto the second
		{Point{1850, 1070}, true},      // its bar's end on the second
		{Point{100, 1070}, false},      // only the top of its bar on the first
		{Point{5000, 100}, false},      // where a third monitor was
		{Point{-300, 100}, false},      // off the left edge
		{Point{100, -100}, false},      // above the first monitor
		{Point{4400, 1200}, false},     // only a sliver on the second
		{Point{4360, 1240 - 24}, true}, // just enough of it
	} {
		if got := OnScreen(tt.p, two); got != tt.want {
			t.Errorf("%+v on screen: got %v, want %v", tt.p, got, tt.want)
		}
	}
	if OnScreen(Point{10, 10}, nil) {
		t.Error("on screen with no monitors known")
	}
}

func TestWindowSize(t *testing.T) {
	path := filepath.Join(t.TempDir(), "window.json")
	if err := (State{Size: &Size{1280, 800}, Maximized: true}).Save(path); err != nil {
		t.Fatal(err)
	}
	if got := LoadState(path); got.Size == nil || *got.Size != (Size{1280, 800}) || !got.Maximized {
		t.Errorf("read back: %+v", got)
	}
	for _, tt := range []struct {
		name             string
		want, asked, got Size
		ask              Size
	}{
		{"as asked", Size{1200, 800}, Size{1200, 800}, Size{1200, 800}, Size{1200, 800}},
		// Reported smaller by a scale of 150 %: asked half again as large.
		{"reported scaled down", Size{1200, 800}, Size{1200, 800}, Size{800, 533}, Size{1800, 1201}},
		// Reported larger by a scale of 125 %.
		{"reported scaled up", Size{1000, 700}, Size{1000, 700}, Size{1250, 875}, Size{800, 560}},
		{"nothing reported", Size{1000, 700}, Size{1000, 700}, Size{0, 0}, Size{1000, 700}},
	} {
		if got := Reask(tt.want, tt.asked, tt.got); got != tt.ask {
			t.Errorf("%s: asks for %+v, want %+v", tt.name, got, tt.ask)
		}
	}
}
