package rawinput

import "testing"

// The hook tells places in physical pixels; where the pointer starts is
// taken from it alone, so a scaled display moves nothing by itself, held
// or free.
func TestCursorMoves(t *testing.T) {
	type step struct {
		pt     [2]int32
		held   bool
		dx, dy int32
	}
	for name, steps := range map[string][]step{
		"free": {
			{pt: [2]int32{1500, 900}},
			{pt: [2]int32{1503, 898}, dx: 3, dy: -2},
			{pt: [2]int32{1503, 910}, dy: 12},
		},
		// Held, the pointer stays at its first place, and Windows tells
		// every next place from there.
		"held": {
			{pt: [2]int32{1500, 900}, held: true},
			{pt: [2]int32{1500, 905}, held: true, dy: 5},
			{pt: [2]int32{1500, 905}, held: true, dy: 5},
			{pt: [2]int32{1496, 900}, held: true, dx: -4},
		},
		"let go": {
			{pt: [2]int32{100, 100}, held: true},
			{pt: [2]int32{100, 110}, held: true, dy: 10},
			{pt: [2]int32{100, 107}, dy: 7},
			{pt: [2]int32{100, 108}, dy: 1},
		},
	} {
		var c cursor
		for i, s := range steps {
			dx, dy := c.moved(s.pt, s.held)
			if dx != s.dx || dy != s.dy {
				t.Errorf("%s, step %d: moved %d, %d, want %d, %d", name, i, dx, dy, s.dx, s.dy)
			}
		}
	}
}

// Following again starts from wherever the pointer is then.
func TestCursorForgets(t *testing.T) {
	var c cursor
	c.moved([2]int32{10, 10}, false)
	c.forget()
	if dx, dy := c.moved([2]int32{900, 700}, true); dx != 0 || dy != 0 {
		t.Errorf("first place after forgetting moved %d, %d", dx, dy)
	}
	if dx, dy := c.moved([2]int32{900, 701}, true); dx != 0 || dy != 1 {
		t.Errorf("moved %d, %d, want 0, 1", dx, dy)
	}
}
