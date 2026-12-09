package rawinput

import (
	"testing"
	"time"
	"unsafe"

	"github.com/gethiox/HIDI/internal/control"
)

var (
	procSetCursorPos = user32.NewProc("SetCursorPos")
	procGetCursorPos = user32.NewProc("GetCursorPos")
)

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

// nudge moves the pointer by dx, dy as a mouse would, through the hooks.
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

// The pointer reports how a mouse moves while it follows; held, the pointer
// stays where it is and the movement is reported all the same; following
// again, the first movement is no jump. Where there is no desktop whose
// pointer moves, as on some machines that run tests, nothing reaches the
// hook and the test is skipped.
func TestPointerFollowsAndHolds(t *testing.T) {
	p, err := OpenPointer()
	if err != nil {
		t.Skipf("the pointer cannot be opened: %v", err)
	}
	defer p.Close()
	procSetCursorPos.Call(400, 300) // away from the edges, which stop it
	if err := p.Follow(true); err != nil {
		t.Fatal(err)
	}
	time.Sleep(200 * time.Millisecond) // the hook is set on the pointer's thread
	steps := func(n int, dx, dy int32) {
		for range n {
			nudge(t, dx, dy)
			time.Sleep(10 * time.Millisecond)
		}
	}

	// Free: the pointer moves, and so is it reported.
	steps(6, 0, 4)
	dx, dy := moved(p)
	if dx == 0 && dy == 0 {
		t.Skip("no movement reached the hook: no desktop whose pointer moves")
	}
	if dy <= 0 || dx != 0 {
		t.Errorf("moving down: reported %v, %v", dx, dy)
	}

	// Held: it stays, and the movement is reported.
	if err := p.Grab(); err != nil {
		t.Fatal(err)
	}
	before := cursorAt()
	steps(6, 0, -4)
	dx, dy = moved(p)
	if dy >= 0 || dx != 0 {
		t.Errorf("moving up while held: reported %v, %v", dx, dy)
	}
	if after := cursorAt(); after != before {
		t.Errorf("held, the pointer moved from %v to %v", before, after)
	}
	steps(6, 4, 0)
	dx, dy = moved(p)
	if dx <= 0 || dy != 0 {
		t.Errorf("moving right while held: reported %v, %v", dx, dy)
	}
	if err := p.Release(); err != nil {
		t.Fatal(err)
	}

	// Followed again: what the first movement reports is about as far
	// as it went, wherever the pointer is.
	for range 2 {
		if err := p.Follow(false); err != nil {
			t.Fatal(err)
		}
		time.Sleep(100 * time.Millisecond)
		moved(p)
		procSetCursorPos.Call(900, 700)
		if err := p.Follow(true); err != nil {
			t.Fatal(err)
		}
		time.Sleep(200 * time.Millisecond)
		p.Grab()
		steps(3, 0, 2)
		dx, dy = moved(p)
		if dx != 0 || dy < 0 || dy > 60 {
			t.Errorf("followed again: reported %v, %v for a short move down", dx, dy)
		}
		p.Release()
	}
}
