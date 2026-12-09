package rawinput

// cursor turns where the low-level mouse hook says the pointer goes into
// how far it moved. The hook tells places in physical pixels of the screen,
// while GetCursorPos tells a program that is not aware of the scaling of
// the display places in scaled ones: taking where the pointer starts from
// GetCursorPos would turn its first movement into a jump as far as the two
// differ, and while the pointer is kept where it is, every movement. So
// where it starts is the first place the hook tells, which moves nothing.
type cursor struct {
	last  [2]int32 // where the pointer is, as the hook tells it
	known bool     // last is known
}

// moved takes a place the hook tells and returns how far the pointer moved
// to it. Held, the pointer stays where it was: Windows tells the next
// place from there.
func (c *cursor) moved(pt [2]int32, held bool) (dx, dy int32) {
	if !c.known {
		c.last, c.known = pt, true
		return 0, 0
	}
	dx, dy = pt[0]-c.last[0], pt[1]-c.last[1]
	if !held {
		c.last = pt
	}
	return dx, dy
}

// forget makes the next place the hook tells the one the pointer starts at.
func (c *cursor) forget() { *c = cursor{} }
