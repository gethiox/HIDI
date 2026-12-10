package rawinput

// A mouse is read through Raw Input as the device reports it: how far it
// moved, in its own counts, before the system makes a movement of the
// pointer of it, with its acceleration, the scaling of the display and
// the edges of the screen. Those counts are what Linux reports of a mouse
// too. Some devices report where they are instead, from 0 to 65535 across
// the screen: the pointer of a remote desktop or a virtual machine, and
// some tablets. Their movement is how far that place moved, from the
// second report on.

// Flags of RAWMOUSE.
const (
	mouseMoveAbsolute   = 0x01 // the report says where, not how far
	mouseVirtualDesktop = 0x02 // across every screen, not the first
)

// rawMouse is what Raw Input says of one report of a mouse.
type rawMouse struct {
	device uintptr // whose report it is
	flags  uint16
	x, y   int32
}

// mouseMotion turns the reports of every mouse into movement.
type mouseMotion struct {
	at map[uintptr][2]int32 // where each device that tells it was last
}

// moved returns how far a report moved: in counts for a mouse, and in
// pixels for a device that tells where it is, which span says the screen
// is wide and high (every screen, for one that says so). The first report
// of such a device moves nothing.
func (m *mouseMotion) moved(r rawMouse, span func(virtual bool) [2]float64) (dx, dy float64) {
	if r.flags&mouseMoveAbsolute == 0 {
		return float64(r.x), float64(r.y)
	}
	if m.at == nil {
		m.at = map[uintptr][2]int32{}
	}
	last, known := m.at[r.device]
	m.at[r.device] = [2]int32{r.x, r.y}
	if !known {
		return 0, 0
	}
	size := span(r.flags&mouseVirtualDesktop != 0)
	return float64(r.x-last[0]) * size[0] / 65535, float64(r.y-last[1]) * size[1] / 65535
}

// forget makes the next report of every device that tells where it is the
// one it starts at: following again, or after a while, it may be anywhere.
func (m *mouseMotion) forget() { m.at = nil }
