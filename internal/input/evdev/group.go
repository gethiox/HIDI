//go:build linux

package evdev

import (
	"cmp"
	"fmt"
	"slices"
	"strconv"
	"strings"

	"github.com/gethiox/HIDI/internal/control"
)

// The kernel creates one event node for every interface a piece of hardware
// presents. A keyboard commonly has a second node for its media keys, and a
// game controller may have separate nodes for a touchpad and motion sensors.
// The functions in this file decide which nodes belong together and what
// kind of device they form. They are pure, so the rules can be tested
// without devices.

// Key code ranges from linux/input-event-codes.h.
const (
	keyTyping     = 0x100 // codes below this are keyboard keys
	btnLeft       = 0x110 // the primary mouse button
	btnMouseEnd   = 0x120 // behind the last mouse button
	btnJoystick   = 0x120 // start of the joystick and gamepad buttons
	btnDigi       = 0x140 // end of the joystick and gamepad buttons
	btnToolFinger = 0x145 // a finger on a touchpad
	btnTouch      = 0x14a // something touches a touch surface
	btnTriggerMin = 0x2c0 // start of the extra joystick buttons
	btnTriggerMax = 0x2e7 // end of the extra joystick buttons

	// minKeyboardKeys is how many keyboard keys a node must have to count
	// as a keyboard. Power buttons, headsets and mice expose a handful of
	// keys; macro pads and keyboards expose many.
	minKeyboardKeys = 10
	// wholeKeyboardKeys is how many keyboard keys make a node a keyboard
	// even though it is a pointer as well. A mouse with keys for its
	// extra buttons has a few; a keyboard that is also a pointer, real or
	// made by a program that combines the two, has all of them.
	wholeKeyboardKeys = 60
)

// groupKey identifies the hardware a node belongs to. Two nodes with equal
// keys are interfaces of the same device.
type groupKey struct {
	hardware control.HardwareID
	location string
	uniq     string
	// path is set only for a node that cannot be matched to others and
	// stands alone.
	path string
}

func groupKeyOf(info Info) groupKey {
	key := groupKey{hardware: info.Hardware, location: location(info.Phys), uniq: info.Uniq}
	// What says that two nodes are one piece of hardware is a unique id,
	// or a location that names an interface of the hardware, which the
	// kernel writes as ".../input0". A node with neither stands alone,
	// however much else it shares with another. Devices that programs
	// create are of that kind: an input remapper makes a keyboard, a
	// mouse and a game controller that all report the same identity and
	// the same made-up location, and they are three devices.
	if key.uniq == "" && key.location == info.Phys {
		key.path = info.Path
	}
	return key
}

// location strips the interface suffix from a physical location:
// "usb-0000:00:14.0-2/input1" becomes "usb-0000:00:14.0-2". The interfaces
// of one USB device differ only in that suffix. Bluetooth devices report the
// address of the host adapter here and are told apart by their unique id.
func location(phys string) string {
	if i := strings.LastIndex(phys, "/input"); i >= 0 {
		if _, err := strconv.Atoi(phys[i+len("/input"):]); err == nil {
			return phys[:i]
		}
	}
	return phys
}

// nodeNumber returns the number in a path like /dev/input/event12, or a
// large number for other paths so that they sort last.
func nodeNumber(path string) int {
	if i := strings.LastIndex(path, "event"); i >= 0 {
		if n, err := strconv.Atoi(path[i+len("event"):]); err == nil {
			return n
		}
	}
	return 1 << 30
}

// sortNodes orders infos by node number. The kernel numbers the interfaces
// of a device in order, so the main interface comes first.
func sortNodes(infos []Info) {
	slices.SortStableFunc(infos, func(a, b Info) int {
		return cmp.Or(cmp.Compare(nodeNumber(a.Path), nodeNumber(b.Path)), cmp.Compare(a.Path, b.Path))
	})
}

// typesText reports whether a node has a key for every letter, as only a
// keyboard does. A game controller may have a lot of keys as well, since
// some declare every media key there is, but not these.
func typesText(info Info) bool {
	for _, row := range [][2]uint16{{16, 25}, {30, 38}, {44, 50}} { // KEY_Q to KEY_P, KEY_A to KEY_L, KEY_Z to KEY_M
		for code := row[0]; code <= row[1]; code++ {
			if !slices.Contains(info.Keys, control.Key(code)) {
				return false
			}
		}
	}
	return true
}

// hasStick reports whether a node has the two axes of a stick.
func hasStick(info Info) bool {
	return slices.Contains(info.Axes, control.Axis(0)) && slices.Contains(info.Axes, control.Axis(1))
}

// nodeType classifies a single node by the controls it has.
//
// A button of a game controller makes a node one, unless it is a keyboard
// without a stick: the kernel's driver for Samsung's Bluetooth keyboards
// reports their special keys as such buttons, in one node with everything
// else the keyboard has. Keyboards of other makers present themselves as
// Samsung's.
func nodeType(info Info) control.DeviceType {
	keyboardKeys := 0
	var mouseButton, gameButton bool
	for _, key := range info.Keys {
		switch n := key.Num; {
		case n < keyTyping:
			keyboardKeys++
		case n == btnLeft:
			mouseButton = true
		case n >= btnJoystick && n < btnDigi, n >= btnTriggerMin && n <= btnTriggerMax:
			gameButton = true
		}
	}
	switch {
	case gameButton && (hasStick(info) || !typesText(info)):
		return control.DeviceGamepad
	case info.Relative && mouseButton && keyboardKeys < wholeKeyboardKeys:
		return control.DeviceMouse
	case keyboardKeys >= minKeyboardKeys:
		return control.DeviceKeyboard
	}
	return control.DeviceUnknown
}

// deviceType classifies a device from its nodes, which must be sorted. The
// first node that can be classified decides: the main interface of a
// keyboard is its keyboard, even if it also has a pointing stick, and the
// main interface of a mouse is its pointer, even if it also presents a
// keyboard for its extra buttons.
func deviceType(infos []Info) control.DeviceType {
	for _, info := range infos {
		if t := nodeType(info); t != control.DeviceUnknown {
			return t
		}
	}
	return control.DeviceUnknown
}

// deviceName picks the name of a device from its nodes: the shortest one,
// because the others are usually that name with a suffix such as
// "Consumer Control" or "Touchpad".
func deviceName(infos []Info) string {
	name := ""
	for _, info := range infos {
		if info.Name != "" && (name == "" || len(info.Name) < len(name)) {
			name = info.Name
		}
	}
	return name
}

// partNames returns the part name for each node of a device, which must be
// sorted. See [control.Event] for what a part is.
//
// A node becomes a named part only if one of its axes is also an axis of the
// main part, because then the code alone no longer says which control moved:
// the touchpad of a game controller reports ABS_X just like its left stick.
// Nodes that only add keys, such as the media keys of a keyboard, join the
// main part, so that a profile can name every key the same way.
func partNames(infos []Info) []string {
	parts := make([]string, len(infos))
	if len(infos) == 0 {
		return parts
	}
	name := deviceName(infos)
	mainAxes := map[control.Code]bool{}
	used := map[string]bool{"": true}
	for i, info := range infos {
		collides := false
		for _, axis := range info.Axes {
			if mainAxes[axis] {
				collides = true
				break
			}
		}
		if !collides {
			for _, axis := range info.Axes {
				mainAxes[axis] = true
			}
			continue
		}

		part := strings.TrimSpace(strings.TrimPrefix(info.Name, name))
		if part == "" || used[part] {
			part = fmt.Sprintf("part %d", i+1)
		}
		used[part] = true
		parts[i] = part
	}
	return parts
}

// splitByKind divides the nodes of one piece of hardware, which must be
// sorted, into the devices they make, as indexes into infos, each sorted.
//
// Hardware that is more than one kind of device is a device of each kind,
// as Windows has it, where every kind is an interface of its own: a
// flight stick that also types keys is a game controller and a keyboard,
// a keyboard with a game controller in it the same, and a keyboard with a
// pointing stick, or a mouse with a keyboard for its extra buttons, a
// keyboard and a mouse. So a game controller's buttons are numbered the
// same on both systems, and a keyboard is drawn as one wherever it is.
// Nodes that are none of these by themselves go along: those with axes,
// such as the touchpad and the motion sensors of a game controller, with
// the game controller; those with keys alone, such as media keys, with
// the keyboard. Where there is no such device, they go with the first
// device; media keys that have no keyboard to go with but a game
// controller, which Windows leaves alone, are a device of their own.
func splitByKind(infos []Info) [][]int {
	byKind := map[control.DeviceType][]int{}
	var kinds []control.DeviceType // in the order they first come
	var withAxes, keysAlone []int
	for i, info := range infos {
		switch t := nodeType(info); {
		case t != control.DeviceUnknown:
			if byKind[t] == nil {
				kinds = append(kinds, t)
			}
			byKind[t] = append(byKind[t], i)
		case len(info.Axes) == 0 && len(info.Keys) > 0:
			keysAlone = append(keysAlone, i)
		default:
			withAxes = append(withAxes, i)
		}
	}
	if len(kinds) == 0 {
		// Nothing tells kinds apart: one device, as it comes.
		if len(infos) == 0 {
			return nil
		}
		all := make([]int, len(infos))
		for i := range all {
			all[i] = i
		}
		return [][]int{all}
	}
	add := func(kind control.DeviceType, nodes []int) {
		byKind[kind] = append(byKind[kind], nodes...)
		slices.Sort(byKind[kind])
	}
	if byKind[control.DeviceGamepad] != nil {
		add(control.DeviceGamepad, withAxes)
	} else {
		add(kinds[0], withAxes)
	}
	var extra []int
	switch {
	case byKind[control.DeviceKeyboard] != nil:
		add(control.DeviceKeyboard, keysAlone)
	case byKind[control.DeviceGamepad] != nil:
		extra = keysAlone
	default:
		add(kinds[0], keysAlone)
	}
	out := make([][]int, 0, len(kinds)+1)
	for _, kind := range kinds {
		out = append(out, byKind[kind])
	}
	if len(extra) > 0 {
		out = append(out, extra)
	}
	return out
}

// mouseButton reports whether a key code is a button of a mouse.
func mouseButton(code uint16) bool { return code >= btnLeft && code < btnMouseEnd }

// pointer reports whether a node moves the pointer as a mouse does: it
// tells how far it moved, both ways, and has a button to click.
func pointer(info Info) bool {
	return slices.Contains(info.Rels, relX) && slices.Contains(info.Rels, relY) && slices.Contains(info.Keys, control.Key(btnLeft))
}

// touchpad reports whether a node is a touchpad: a surface a finger moves
// the pointer on, which reports where the finger is and has a button to
// click. A touchscreen has no button, and a pen no finger.
func touchpad(info Info) bool {
	var finger, touch, button bool
	for _, key := range info.Keys {
		switch key.Num {
		case btnToolFinger:
			finger = true
		case btnTouch:
			touch = true
		case btnLeft:
			button = true
		}
	}
	return finger && touch && button && slices.Contains(info.Axes, control.Axis(0)) && slices.Contains(info.Axes, control.Axis(1))
}

// describeDevice builds the description of a device from its nodes, which
// must be sorted. A touchpad by itself, as a laptop's is, counts as a
// mouse: it moves the pointer as one does. The touchpad of a game
// controller is part of the controller.
func describeDevice(infos []Info) control.DeviceInfo {
	d := control.DeviceInfo{Name: deviceName(infos), Type: deviceType(infos)}
	if d.Type == control.DeviceUnknown && slices.ContainsFunc(infos, touchpad) {
		d.Type = control.DeviceMouse
	}
	if len(infos) > 0 {
		d.Hardware = infos[0].Hardware
		d.Location = location(infos[0].Phys)
	}
	for _, info := range infos {
		if info.Uniq != "" {
			d.Serial = info.Uniq
			break
		}
	}
	return d
}
