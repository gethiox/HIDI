package rawinput

import (
	"testing"
	"time"
	"unsafe"

	"github.com/gethiox/HIDI/internal/control"
)

var procSetCursorPos = user32.NewProc("SetCursorPos")

// mouseInput is INPUT with a MOUSEINPUT in it.
type mouseInput struct {
	typ    uint32
	_      [unsafe.Sizeof(uintptr(0)) - 4]byte // the union is aligned as a pointer
	dx, dy int32
	data   uint32
	flags  uint32
	time   uint32
	extra  uintptr
}

const (
	inputMouse     = 0
	mouseEventMove = 0x0001
)

// nudge moves the pointer by dx, dy as a mouse would. Raw Input reports
// what is sent so too.
func nudge(t *testing.T, dx, dy int32) {
	t.Helper()
	in := mouseInput{typ: inputMouse, dx: dx, dy: dy, flags: mouseEventMove}
	if n, _, err := procSendInput.Call(1, uintptr(unsafe.Pointer(&in)), unsafe.Sizeof(in)); n != 1 {
		t.Fatalf("SendInput: %v", err)
	}
}

func cursorAt() [2]int32 {
	var pt [2]int32
	procGetCursorPos.Call(uintptr(unsafe.Pointer(&pt)))
	return pt
}

// moved sums the movement the pointer reports until it has been quiet a
// while.
func moved(p *Pointer) (dx, dy float64) {
	for {
		select {
		case ev := <-p.Events():
			switch ev.Code {
			case control.Relative(0):
				dx += ev.Value
			case control.Relative(1):
				dy += ev.Value
			}
		case <-time.After(300 * time.Millisecond):
			return dx, dy
		}
	}
}

// The pointer reports how a mouse moves while it follows, each movement as
// it was sent, whatever came before; held, the pointer stays where it is
// and the movement is reported all the same, also a quick one right after
// the grip; following again changes nothing of that. Where there is no
// desktop whose input reaches Raw Input, as on some machines that run
// tests, nothing is reported and the test is skipped.
func TestPointerFollowsAndHolds(t *testing.T) {
	p, err := OpenPointer()
	if err != nil {
		t.Skipf("the pointer cannot be opened: %v", err)
	}
	defer p.Close()
	procSetCursorPos.Call(400, 300) // away from the edges, which changes nothing now
	if err := p.Follow(true); err != nil {
		t.Fatal(err)
	}
	time.Sleep(200 * time.Millisecond)
	steps := func(n int, dx, dy int32) {
		for range n {
			nudge(t, dx, dy)
			time.Sleep(5 * time.Millisecond)
		}
	}

	// Free: what is sent is reported.
	steps(6, 0, 4)
	dx, dy := moved(p)
	if dx == 0 && dy == 0 {
		t.Skip("no movement reached Raw Input: no desktop whose input it reports")
	}
	if dx != 0 || dy != 24 {
		t.Errorf("moving down by 24: reported %v, %v", dx, dy)
	}

	for round := range 3 {
		// Held: it stays, a quick movement first is no bias for the
		// next, and a movement back undoes one forth exactly.
		if err := p.Grab(); err != nil {
			t.Fatal(err)
		}
		time.Sleep(50 * time.Millisecond)
		before := cursorAt()
		steps(1, 300, -200)
		steps(10, -1, 1)
		dx, dy = moved(p)
		if dx != 290 || dy != -190 {
			t.Errorf("round %d, held: reported %v, %v, want 290, -190", round, dx, dy)
		}
		steps(10, -29, 19)
		if dx, dy = moved(p); dx != -290 || dy != 190 {
			t.Errorf("round %d, held, back: reported %v, %v, want -290, 190", round, dx, dy)
		}
		if after := cursorAt(); after != before {
			t.Errorf("round %d: held, the pointer moved from %v to %v", round, before, after)
		}
		if err := p.Release(); err != nil {
			t.Fatal(err)
		}
		// Let go, the pointer moves again.
		time.Sleep(50 * time.Millisecond)
		start := cursorAt()
		steps(5, 10, 0)
		moved(p)
		if cursorAt() == start {
			t.Errorf("round %d: let go, the pointer stayed at %v", round, start)
		}
		// Followed again.
		p.Follow(false)
		time.Sleep(50 * time.Millisecond)
		steps(3, 5, 5)
		if dx, dy = moved(p); dx != 0 || dy != 0 {
			t.Errorf("round %d: not following, reported %v, %v", round, dx, dy)
		}
		p.Follow(true)
		time.Sleep(100 * time.Millisecond)
	}
}
