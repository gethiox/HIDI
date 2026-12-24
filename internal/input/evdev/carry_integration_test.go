//go:build linux

package evdev

import (
	"slices"
	"testing"
	"time"

	"github.com/gethiox/HIDI/internal/control"
	"github.com/gethiox/HIDI/internal/input/evdev/uinput"
)

// Codes of the wheel of a mouse, in its whole steps and in fine ones.
const relWheel, relWheelHiRes = 0x08, 0x0b

// combinedSpec is a keyboard and a mouse in one node, as the kernel makes
// one of Logitech's K400 and of the mice of its Lightspeed receivers.
func combinedSpec(name, phys string) virtualSpec {
	return virtualSpec{
		name: name, phys: phys,
		keys: append(typingNums(100), 0x110, 0x111, 0x112, 0x113),
		rels: []uint16{relX, relY, relWheel, relWheelHiRes},
	}
}

// samsungSpec is a Bluetooth keyboard with a touchpad as the kernel's driver
// for Samsung's makes one: see samsungKeys.
func samsungSpec(name, phys string) virtualSpec {
	spec := virtualSpec{
		name: name, phys: phys,
		axes: map[uint16]axisRange{0x20: {0, 1023}}, // ABS_VOLUME
		rels: []uint16{relX, relY, 0x06, relWheel, relWheelHiRes},
	}
	for _, k := range samsungKeys() {
		spec.keys = append(spec.keys, k.Num)
	}
	return spec
}

// systemPointer reads a node as the desktop would, and hands over what it
// does as a pointer, packet by packet.
type systemPointer struct{ packets chan []uinput.Event }

func watchPointer(t *testing.T, path string) *systemPointer {
	t.Helper()
	n := openNode(t, path)
	n.carries = true
	p := &systemPointer{packets: make(chan []uinput.Event, 64)}
	go func() {
		var packet []uinput.Event
		for {
			_, err := n.Read(nil)
			if err != nil {
				return
			}
			for _, ev := range n.Moves() {
				if ev.Type != evSyn {
					packet = append(packet, ev)
					continue
				}
				p.packets <- packet
				packet = nil
			}
		}
	}()
	return p
}

func (p *systemPointer) want(t *testing.T, what string, want ...uinput.Event) {
	t.Helper()
	select {
	case got := <-p.packets:
		if !slices.Equal(got, want) {
			t.Errorf("%s: the system got %v, want %v", what, got, want)
		}
	case <-time.After(2 * time.Second):
		t.Errorf("%s: the system got nothing, want %v", what, want)
	}
}

func (p *systemPointer) wantNothing(t *testing.T, what string) {
	t.Helper()
	select {
	case got := <-p.packets:
		t.Errorf("%s: the system got %v, want nothing", what, got)
	case <-time.After(200 * time.Millisecond):
	}
}

// Everything the pointer of a keyboard and a mouse in one does reaches the
// system while the keyboard is held, through a mouse of HIDI's own, except
// for what HIDI keeps.
func TestCombinedPointer(t *testing.T) {
	t.Run("wireless receiver", func(t *testing.T) {
		testCombinedPointer(t, combinedSpec("HIDI test combined", "hidi-combined/input0"))
	})
	t.Run("Samsung", func(t *testing.T) {
		testCombinedPointer(t, samsungSpec("HIDI test Samsung", "hidi-samsung/input0"))
	})
}

func testCombinedPointer(t *testing.T, spec virtualSpec) {
	const keyA, left, right = 30, 0x110, 0x111
	board := createVirtualDevice(t, spec)
	w := startWatcher(t)
	d := awaitDevice(t, w, spec.name)
	if d.Info().Type != control.DeviceKeyboard || !d.HasPointer() {
		t.Fatalf("the device is a %v, with a pointer: %v", d.Info().Type, d.HasPointer())
	}
	if err := d.PreparePointer(); err != nil {
		t.Fatal(err)
	}
	d.carry.mu.Lock()
	path := d.carry.out.Path
	d.carry.mu.Unlock()
	direct, through := watchPointer(t, board.path), watchPointer(t, path)
	keys := startReader(openNode(t, board.path))

	move := func(x, y int32) []uinput.Event {
		return []uinput.Event{{Type: evRel, Code: relX, Value: x}, {Type: evRel, Code: relY, Value: y}}
	}
	button := func(code uint16, v int32) uinput.Event { return uinput.Event{Type: evKey, Code: code, Value: v} }
	report := func(events ...uinput.Event) {
		t.Helper()
		if err := board.dev.Report(events...); err != nil {
			t.Fatal(err)
		}
	}
	// drain takes what HIDI itself got, for the device to go on.
	drain := func(n int) {
		t.Helper()
		for range n {
			awaitEvent(t, d)
		}
	}

	// Free, the system has the pointer from the device.
	report(move(1, 2)...)
	direct.want(t, "free", move(1, 2)...)
	through.wantNothing(t, "free")
	drain(2)
	keys.next(t)
	keys.next(t)

	// Grabbed, it has it from HIDI, packets, wheels and buttons as they
	// were; the keys it does not get.
	if err := d.Grab(); err != nil {
		t.Fatal(err)
	}
	report(move(3, -4)...)
	through.want(t, "movement", move(3, -4)...)
	drain(2)
	wheel := []uinput.Event{{Type: evRel, Code: relWheel, Value: -1}, {Type: evRel, Code: relWheelHiRes, Value: -120}}
	report(wheel...)
	through.want(t, "the wheel", wheel...)
	report(button(left, 1))
	through.want(t, "a click", button(left, 1))
	report(append(move(5, 5), button(left, 0))...)
	through.want(t, "the end of a drag", append(move(5, 5), button(left, 0))...)
	drain(4)
	report(button(keyA, 1))
	report(button(keyA, 0))
	drain(2)
	through.wantNothing(t, "a key")

	// A button the layout binds is HIDI's alone, the rest goes on.
	d.KeepPointer(false, []control.Code{control.Key(right)})
	report(button(right, 1))
	report(button(right, 0))
	report(move(1, 0)[0])
	through.want(t, "movement beside a bound button", move(1, 0)[0])
	drain(3)

	// Kept, the pointer stands still, and a button that was down comes up.
	report(button(left, 1))
	through.want(t, "a click", button(left, 1))
	d.KeepPointer(true, nil)
	report(append(move(7, 7), button(left, 0))...)
	through.want(t, "the release of a kept pointer", button(left, 0))
	report(button(right, 1))
	report(button(right, 0))
	through.wantNothing(t, "a kept pointer")
	drain(6)

	// Shared, the open keys are typed on and the pointer is as before.
	d.KeepPointer(false, nil)
	if err := d.Share([]control.Code{control.Key(keyA), control.Key(left)}); err != nil {
		t.Fatal(err)
	}
	d.pass.mu.Lock()
	typed := startReader(openNode(t, d.pass.out.Path))
	d.pass.mu.Unlock()
	report(button(keyA, 1))
	if got := typed.next(t); got.Code != control.Key(keyA) || !got.Pressed() {
		t.Errorf("typed %v, want KEY_A pressed", got)
	}
	report(button(keyA, 0))
	typed.next(t)
	report(button(left, 1))
	through.want(t, "a click while shared", button(left, 1))
	if !typed.quiet() {
		t.Error("a click was typed on the keyboard as well")
	}
	drain(3)
	if !keys.quiet() {
		t.Error("the device itself delivered keys to others while it was held")
	}

	// Released with the button down, the system sees it come up.
	if err := d.Release(); err != nil {
		t.Fatal(err)
	}
	through.want(t, "the release of the device", button(left, 0))
	report(button(left, 0))
	report(move(2, 2)...)
	through.wantNothing(t, "free again")
	drain(3)

	// A click read while the device was still held, and passed on only now,
	// would stay pressed: its end goes to the system by itself.
	late := &Node{carries: true, heldBefore: true, moves: []uinput.Event{button(left, 1), {Type: evSyn}}}
	d.carry.forward(late)
	through.wantNothing(t, "a click that comes after the release")

	// HIDI's own mouse never became a device of the watcher.
	select {
	case other := <-w.Devices():
		if other.Info().Name != d.Info().Name {
			t.Errorf("the watcher delivered %q", other.Info().Name)
		}
		other.Close()
	case <-time.After(300 * time.Millisecond):
	}
}

// A mouse, and a keyboard whose mouse is a node of its own, are held whole
// or node by node, and have no pointer to pass on.
func TestPlainMouseIsNotCombined(t *testing.T) {
	createVirtualDevice(t, virtualSpec{name: "HIDI test mouse", phys: "hidi-mouse/input0", keys: []uint16{0x110, 0x111}, rels: []uint16{relX, relY}})
	w := startWatcher(t)
	if d := awaitDevice(t, w, "HIDI test mouse"); d.Info().Type != control.DeviceMouse || d.HasPointer() {
		t.Errorf("the mouse is a %v, with a pointer to pass on: %v", d.Info().Type, d.HasPointer())
	}
}
