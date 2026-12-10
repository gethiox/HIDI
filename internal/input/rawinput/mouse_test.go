package rawinput

import "testing"

// A mouse moves by what it reports, every report on its own: nothing that
// came before is carried into the next.
func TestMouseMotionRelative(t *testing.T) {
	var m mouseMotion
	span := func(bool) [2]float64 { t.Error("a mouse asked for the screen"); return [2]float64{} }
	for _, r := range []rawMouse{{x: 40, y: -3}, {x: -1, y: 1}, {x: 0, y: 7}, {x: -1, y: 1}} {
		if dx, dy := m.moved(r, span); dx != float64(r.x) || dy != float64(r.y) {
			t.Errorf("%+v moved %v, %v", r, dx, dy)
		}
	}
}

// A device that tells where it is moves by how far that place moved, from
// its second report on, each device by itself, across the screen it names.
func TestMouseMotionAbsolute(t *testing.T) {
	var m mouseMotion
	span := func(virtual bool) [2]float64 {
		if virtual {
			return [2]float64{2 * 65535, 65535}
		}
		return [2]float64{65535, 65535}
	}
	steps := []struct {
		r      rawMouse
		dx, dy float64
	}{
		{rawMouse{device: 1, flags: mouseMoveAbsolute, x: 1000, y: 1000}, 0, 0},
		{rawMouse{device: 1, flags: mouseMoveAbsolute, x: 1010, y: 990}, 10, -10},
		{rawMouse{device: 2, flags: mouseMoveAbsolute | mouseVirtualDesktop, x: 50000, y: 50000}, 0, 0},
		{rawMouse{device: 2, flags: mouseMoveAbsolute | mouseVirtualDesktop, x: 50001, y: 50002}, 2, 2},
		{rawMouse{device: 1, flags: mouseMoveAbsolute, x: 1010, y: 991}, 0, 1},
		{rawMouse{device: 1, x: 5, y: 5}, 5, 5}, // the same device, relative now
	}
	for i, s := range steps {
		if dx, dy := m.moved(s.r, span); dx != s.dx || dy != s.dy {
			t.Errorf("step %d: moved %v, %v, want %v, %v", i, dx, dy, s.dx, s.dy)
		}
	}
	m.forget()
	if dx, dy := m.moved(rawMouse{device: 1, flags: mouseMoveAbsolute, x: 60000, y: 10}, span); dx != 0 || dy != 0 {
		t.Errorf("first report after forgetting moved %v, %v", dx, dy)
	}
}
