//go:build linux

package evdev

import (
	"fmt"
	"os"
	"strings"

	"golang.org/x/sys/unix"

	"github.com/gethiox/HIDI/internal/control"
)

// udevData is where udev keeps what it knows of each device. Where there is
// no udev, as in a container, there is no such directory.
const udevData = "/run/udev/data"

// readUdev returns what udev keeps of the device node, or "" for nothing.
func (n *Node) readUdev(dir string) string {
	var stat unix.Stat_t
	if err := unix.Stat(n.info.Path, &stat); err != nil {
		return ""
	}
	data, err := os.ReadFile(fmt.Sprintf("%s/c%d:%d", dir, unix.Major(stat.Rdev), unix.Minor(stat.Rdev)))
	if err != nil {
		return ""
	}
	return string(data)
}

// deniedByUdev reports whether udev says that a node is no game controller
// although it looks like one. What tells is what a rule or the hardware
// database (60-input-id.hwdb) says of the very device: it has corrections
// for the LED controllers of some mainboards and for keyboards that report
// a joystick nobody can move. What udev makes of a device by itself is not
// asked: HIDI has rules of its own.
//
// A correction sets ID_INPUT_JOYSTICK, or ID_INPUT as a whole, to 0 or to
// nothing. The rules of libwacom remove the 0 again, and leave a device
// that is of no kind at all, which one with two buttons of a joystick or
// more never is by itself.
func deniedByUdev(data string, info Info) bool {
	input, joystick := "", ""
	var hasInput, hasJoystick, otherKind bool
	for line := range strings.Lines(data) {
		name, value, ok := strings.Cut(strings.TrimSpace(line), "=")
		if !ok {
			continue
		}
		switch {
		case name == "E:ID_INPUT":
			hasInput, input = true, value
		case name == "E:ID_INPUT_JOYSTICK":
			hasJoystick, joystick = true, value
		case strings.HasPrefix(name, "E:ID_INPUT_"):
			otherKind = true
		}
	}
	off := func(value string) bool { return value == "" || value == "0" }
	switch {
	case hasInput && off(input), hasJoystick && off(joystick):
		return true
	case !hasInput || hasJoystick || otherKind:
		return false
	}
	buttons := 0
	for _, key := range info.Keys {
		if key.Kind == control.KindKey && gameButton(key.Num) {
			buttons++
		}
	}
	return buttons >= 2
}
