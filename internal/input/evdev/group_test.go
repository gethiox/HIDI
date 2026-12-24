//go:build linux

package evdev

import (
	"embed"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/gethiox/HIDI/internal/control"
)

func keyCodes(nums ...uint16) []control.Code {
	codes := make([]control.Code, len(nums))
	for i, n := range nums {
		codes[i] = control.Key(n)
	}
	return codes
}

func axisCodes(nums ...uint16) []control.Code {
	codes := make([]control.Code, len(nums))
	for i, n := range nums {
		codes[i] = control.Axis(n)
	}
	return codes
}

// typingKeys returns the codes of the first n keyboard keys.
func typingKeys(n uint16) []control.Code {
	nums := make([]uint16, n)
	for i := range nums {
		nums[i] = uint16(i) + 1
	}
	return keyCodes(nums...)
}

// samsungKeys are the keys of a Bluetooth keyboard with a touchpad that
// says it is a Samsung one (04e8:7021), as the kernel's driver for those
// has them: every key and button in one node, with the special keys as the
// buttons of a joystick, 0x2c0 and up.
func samsungKeys() []control.Code {
	var nums []uint16
	for _, r := range [][2]uint16{
		{0x1, 0x53}, {0x55, 0x64}, {0x66, 0x6f}, {0x71, 0x75}, {0x77, 0x8c}, {0x8e, 0x8e}, {0x90, 0x90}, {0x96, 0x96},
		{0x98, 0x98}, {0x9b, 0x9c}, {0x9e, 0x9f}, {0xa1, 0xa1}, {0xa3, 0xa9}, {0xab, 0xae}, {0xb0, 0xc2}, {0xcc, 0xcc},
		{0xce, 0xd2}, {0xd4, 0xd4}, {0xd8, 0xd9}, {0xdb, 0xdb}, {0xdf, 0xe1}, {0xe4, 0xeb}, {0xf0, 0xf1}, {0xf4, 0xf4},
		{0x100, 0x100}, {0x110, 0x117}, {0x161, 0x162}, {0x166, 0x166}, {0x16a, 0x16a}, {0x16e, 0x16e}, {0x170, 0x170},
		{0x172, 0x172}, {0x174, 0x174}, {0x176, 0x17d}, {0x17f, 0x180}, {0x182, 0x183}, {0x185, 0x185}, {0x188, 0x189},
		{0x18c, 0x193}, {0x195, 0x195}, {0x197, 0x19a}, {0x19c, 0x19c}, {0x1a0, 0x1b1}, {0x1b7, 0x1b7}, {0x1ba, 0x1ba},
		{0x240, 0x24d}, {0x250, 0x251}, {0x254, 0x256}, {0x260, 0x265}, {0x2c0, 0x2c4}, {0x2cc, 0x2cc},
	} {
		for n := r[0]; n <= r[1]; n++ {
			nums = append(nums, n)
		}
	}
	return keyCodes(nums...)
}

// mediaKeys are the keys of samsungKeys that type nothing, as a game
// controller has them that declares every media key there is.
func mediaKeys() []control.Code {
	return slices.DeleteFunc(samsungKeys(), func(c control.Code) bool { return c.Num < 0x55 || c.Num >= 0x100 })
}

func codeRange(from, to uint16) (codes []control.Code) {
	for n := from; n <= to; n++ {
		codes = append(codes, control.Key(n))
	}
	return codes
}

// realDevices are the data of SDL and of libinput, credited with their
// licences in the files. They are in the test program, since the tests are
// also run away from the source.
//
//go:embed testdata/sdl.txt testdata/libinput.txt
var realDevices embed.FS

// realDevice is one of them, with what it is.
type realDevice struct {
	name, kind string
	info       Info
}

func readRealDevices(t *testing.T, file string) (devices []realDevice) {
	t.Helper()
	data, err := realDevices.ReadFile("testdata/" + file)
	if err != nil {
		t.Fatal(err)
	}
	ranges := func(s string) (codes []uint16) {
		if s == "-" {
			return nil
		}
		for r := range strings.SplitSeq(s, ",") {
			from, to, more := strings.Cut(r, "-")
			if !more {
				to = from
			}
			a, errA := strconv.ParseUint(from, 16, 16)
			z, errZ := strconv.ParseUint(to, 16, 16)
			if errA != nil || errZ != nil {
				t.Fatalf("not a range of codes: %q", r)
			}
			for ; a <= z; a++ {
				codes = append(codes, uint16(a))
			}
		}
		return codes
	}
	for line := range strings.Lines(string(data)) {
		if strings.HasPrefix(line, "#") {
			continue
		}
		f := strings.Split(strings.TrimSpace(line), " | ")
		if len(f) != 7 {
			t.Fatalf("not a device: %q", line)
		}
		info := Info{Name: f[0], Keys: keyCodes(ranges(f[3])...), Axes: axisCodes(ranges(f[4])...), Rels: ranges(f[5]), Props: ranges(f[6])}
		info.Relative = len(info.Rels) > 0
		if bus := ranges(f[2]); len(bus) == 1 {
			info.Hardware.Bus = bus[0]
		}
		devices = append(devices, realDevice{name: f[0], kind: f[1], info: info})
	}
	return devices
}

// Real game controllers, keyboards and mice are taken for what they are,
// and nothing else is taken for a game controller or a keyboard.
func TestRealDevices(t *testing.T) {
	for file, count := range map[string]int{"sdl.txt": 79, "libinput.txt": 77} {
		devices := readRealDevices(t, file)
		if len(devices) != count {
			t.Errorf("%s: %d devices, want %d", file, len(devices), count)
		}
		for _, d := range devices {
			got := describeDevice([]Info{d.info}).Type
			ok := got.String() == d.kind
			switch d.kind {
			case "other": // a touchpad by itself is a pointer to HIDI
				ok = got == control.DeviceUnknown || got == control.DeviceMouse
			case "keys":
				ok = got == control.DeviceUnknown || got == control.DeviceKeyboard
			}
			if strings.HasPrefix(d.name, "Wiimote") && len(d.info.Keys) > 0 {
				ok = got == control.DeviceGamepad // which SDL cannot tell from what a node has
			}
			if !ok {
				t.Errorf("%s: %v, want %s", d.name, got, d.kind)
			}
		}
	}
}

// Hardware is a game controller for its axes alone only where nothing says
// that they are something else.
func TestPedals(t *testing.T) {
	usb := control.HardwareID{Bus: busUSB, Vendor: 0x1234, Product: 1}
	for _, tt := range []struct {
		name string
		info Info
		want control.DeviceType
	}{
		{"pedals", Info{Hardware: usb, Axes: axisCodes(0, 1, 2)}, control.DeviceGamepad},
		{"pedals with an axis nobody knows", Info{Hardware: usb, Axes: axisCodes(3, 4, 5, 0x28)}, control.DeviceGamepad},
		{"handbrake", Info{Hardware: usb, Axes: axisCodes(6)}, control.DeviceGamepad},
		{"accelerometer", Info{Hardware: usb, Axes: axisCodes(0, 1, 2), Props: []uint16{6}}, control.DeviceUnknown},
		{"accelerometer of a laptop", Info{Hardware: control.HardwareID{Bus: 0x19}, Axes: axisCodes(0, 1, 2)}, control.DeviceUnknown},
		{"volume control", Info{Hardware: usb, Axes: axisCodes(0x20)}, control.DeviceUnknown},
		{"axes nobody knows", Info{Hardware: usb, Axes: axisCodes(0x28, 0x29)}, control.DeviceUnknown},
		{"touch surface", Info{Hardware: usb, Axes: axisCodes(0, 1, 0x2f, 0x35, 0x36)}, control.DeviceUnknown},
		{"denied by udev", Info{Hardware: usb, Axes: axisCodes(0, 1, 2), NoGame: true}, control.DeviceUnknown},
		{"axes and a key", Info{Hardware: usb, Axes: axisCodes(0, 1, 2), Keys: keyCodes(113)}, control.DeviceUnknown},
	} {
		if got := describeDevice([]Info{tt.info}).Type; got != tt.want {
			t.Errorf("%s: %v, want %v", tt.name, got, tt.want)
		}
	}
	// A keyboard keeps its slider, as a part of the keyboard.
	keyboard := []Info{{Hardware: usb, Keys: typingKeys(100)}, {Hardware: usb, Axes: axisCodes(0)}}
	if got := splitByKind(keyboard); len(got) != 1 || describeDevice(keyboard).Type != control.DeviceKeyboard {
		t.Errorf("a keyboard with a slider: %v, %v", got, describeDevice(keyboard).Type)
	}
}

// What udev's rules and its hardware database say of the very device
// counts; what udev makes of it by itself does not. The texts are what udev
// kept of devices with these identities.
func TestDeniedByUdev(t *testing.T) {
	stick := Info{Keys: keyCodes(0x120, 0x121), Axes: axisCodes(0, 1)}
	for _, tt := range []struct {
		name, data string
		info       Info
		want       bool
	}{
		{"no udev", "", stick, false},
		{"nothing on input", "I:1\nV:1\n", stick, false},
		{"stick", "I:1\nE:ID_INPUT=1\nE:ID_INPUT_JOYSTICK=1\n", stick, false},
		{"stick corrected to be one", "E:ID_INPUT=1\nE:ID_INPUT_JOYSTICK=1\nE:ID_INPUT_ACCELEROMETER=0\n", stick, false},
		{"ASRock LED controller", "I:1\nE:ID_INPUT=\nE:ID_INPUT_JOYSTICK=\nE:ID_INPUT_KEY=\nV:1\n", stick, true},
		{"Cooler Master ARGB controller", "E:ID_INPUT=0\nE:ID_INPUT_JOYSTICK=1\nE:ID_INPUT_MOUSE=0\n", stick, true},
		{"joystick of a keyboard", "E:ID_INPUT=1\nE:ID_INPUT_JOYSTICK=0\n", stick, true},
		{"the same with libwacom", "I:1\nE:ID_INPUT=1\nE:ID_SERIAL=noserial\nV:1\n", stick, true},
		{"box with one button, which udev takes for nothing", "E:ID_INPUT=1\n", Info{Keys: keyCodes(0x120)}, false},
		{"stick with keys, which udev takes for keys", "E:ID_INPUT=1\nE:ID_INPUT_KEY=1\n", stick, false},
		{"pedals, which udev takes for an accelerometer", "E:ID_INPUT=1\nE:ID_INPUT_ACCELEROMETER=1\n", Info{Axes: axisCodes(0, 1, 2)}, false},
	} {
		if got := deniedByUdev(tt.data, tt.info); got != tt.want {
			t.Errorf("%s: %v, want %v", tt.name, got, tt.want)
		}
	}
}

func TestLocation(t *testing.T) {
	tests := map[string]string{
		"usb-0000:00:14.0-2/input0":   "usb-0000:00:14.0-2",
		"usb-0000:00:14.0-2/input12":  "usb-0000:00:14.0-2",
		"usb-0000:00:14.0-2.1/input1": "usb-0000:00:14.0-2.1",
		"aa:bb:cc:dd:ee:ff":           "aa:bb:cc:dd:ee:ff", // Bluetooth
		"isa0060/serio0/input0":       "isa0060/serio0",
		"usb-0000:00:14.0-2/inputfoo": "usb-0000:00:14.0-2/inputfoo",
		"":                            "",
	}
	for phys, want := range tests {
		if got := location(phys); got != want {
			t.Errorf("location(%q) = %q, want %q", phys, got, want)
		}
	}
}

func TestGroupKey(t *testing.T) {
	usb := control.HardwareID{Bus: 3, Vendor: 1, Product: 2}
	base := Info{Path: "/dev/input/event3", Hardware: usb, Phys: "usb-1/input0"}

	same := base
	same.Path, same.Phys = "/dev/input/event4", "usb-1/input1"
	if groupKeyOf(base) != groupKeyOf(same) {
		t.Error("two interfaces of one USB device are not grouped")
	}

	otherPort := base
	otherPort.Phys = "usb-2/input0"
	if groupKeyOf(base) == groupKeyOf(otherPort) {
		t.Error("identical devices on different ports are grouped")
	}

	otherModel := base
	otherModel.Hardware.Product = 9
	if groupKeyOf(base) == groupKeyOf(otherModel) {
		t.Error("different models at the same location are grouped")
	}

	// Bluetooth devices share the adapter's address as their location and
	// differ in their unique id.
	bt1 := Info{Path: "/dev/input/event5", Phys: "adapter", Uniq: "aa"}
	bt2 := Info{Path: "/dev/input/event6", Phys: "adapter", Uniq: "bb"}
	if groupKeyOf(bt1) == groupKeyOf(bt2) {
		t.Error("two Bluetooth devices on one adapter are grouped")
	}

	// Devices a program makes report whatever the program likes. An input
	// remapper gives its keyboard, its mouse and its game controller one
	// identity and one made-up location; they are three devices.
	made1 := Info{Path: "/dev/input/event20", Phys: "input-remapper", Hardware: control.HardwareID{Bus: 3, Vendor: 1, Product: 1}}
	made2 := made1
	made2.Path = "/dev/input/event21"
	if groupKeyOf(made1) == groupKeyOf(made2) {
		t.Error("two devices made by a program are grouped because they report the same location")
	}
	// The device through which it passes a keyboard on names the
	// keyboard's interfaces, and those still belong together.
	passed1 := Info{Path: "/dev/input/event22", Phys: "input-remapper/usb-1/input0"}
	passed2 := Info{Path: "/dev/input/event23", Phys: "input-remapper/usb-1/input1"}
	if groupKeyOf(passed1) != groupKeyOf(passed2) {
		t.Error("the interfaces of a keyboard that is passed on are not grouped")
	}

	// Nodes that report nothing to match on stand alone.
	anon1 := Info{Path: "/dev/input/event7"}
	anon2 := Info{Path: "/dev/input/event8"}
	if groupKeyOf(anon1) == groupKeyOf(anon2) {
		t.Error("nodes without a location or unique id are grouped")
	}
}

func TestSortNodes(t *testing.T) {
	infos := []Info{{Path: "/dev/input/event10"}, {Path: "/dev/input/event9"}, {Path: "/dev/input/event2"}}
	sortNodes(infos)
	got := []string{infos[0].Path, infos[1].Path, infos[2].Path}
	if want := []string{"/dev/input/event2", "/dev/input/event9", "/dev/input/event10"}; !slices.Equal(got, want) {
		t.Errorf("order = %v, want %v (numeric, not alphabetical)", got, want)
	}
}

func TestNodeType(t *testing.T) {
	tests := []struct {
		name string
		info Info
		want control.DeviceType
	}{
		{"keyboard", Info{Keys: typingKeys(100)}, control.DeviceKeyboard},
		{"macro pad", Info{Keys: typingKeys(minKeyboardKeys)}, control.DeviceKeyboard},
		{"power button", Info{Keys: keyCodes(116)}, control.DeviceUnknown},
		{"media keys only", Info{Keys: typingKeys(minKeyboardKeys - 1)}, control.DeviceUnknown},
		{"mouse", Info{Keys: keyCodes(0x110, 0x111, 0x112), Relative: true}, control.DeviceMouse},
		{"mouse with keys for its buttons", Info{Keys: append(typingKeys(20), keyCodes(0x110, 0x111)...), Relative: true}, control.DeviceMouse},
		{"keyboard that is also a pointer", Info{Keys: append(typingKeys(100), keyCodes(0x110, 0x111)...), Relative: true}, control.DeviceKeyboard},
		{"touchpad", Info{Keys: keyCodes(0x110, 0x14a), Axes: axisCodes(0, 1)}, control.DeviceUnknown},
		{"gamepad", Info{Keys: keyCodes(0x130, 0x131), Axes: axisCodes(0, 1)}, control.DeviceGamepad},
		{"joystick", Info{Keys: keyCodes(0x120), Axes: axisCodes(0, 1)}, control.DeviceGamepad},
		{"throttle with extra buttons", Info{Keys: keyCodes(0x2c0)}, control.DeviceGamepad},
		{"keyboard with a touchpad and buttons of a joystick", Info{Keys: samsungKeys(), Axes: axisCodes(0x20), Relative: true, Rels: []uint16{relX, relY}}, control.DeviceKeyboard},
		{"keyboard with a touchpad that tells where the finger is", Info{Keys: append(samsungKeys(), keyCodes(0x145, 0x14a)...), Axes: axisCodes(0, 1, 0x20)}, control.DeviceKeyboard},
		{"small keyboard with a button of a joystick", Info{Keys: append(codeRange(16, 50), keyCodes(0x120, 0x121)...)}, control.DeviceKeyboard},
		{"gamepad with every media key", Info{Keys: append(mediaKeys(), keyCodes(0x130, 0x131)...), Axes: axisCodes(0, 1, 0x20)}, control.DeviceGamepad},
		{"arcade stick with every media key", Info{Keys: append(mediaKeys(), keyCodes(0x130, 0x131)...), Axes: axisCodes(0x10, 0x11, 0x20)}, control.DeviceGamepad},
		{"button box with a few media keys", Info{Keys: keyCodes(113, 114, 115, 164, 0x120, 0x121)}, control.DeviceGamepad},
		{"button box with a single button", Info{Keys: keyCodes(0x120)}, control.DeviceGamepad},
		{"media keys of a Chicony keyboard", Info{Keys: append(mediaKeys(), keyCodes(0x101, 0x102, 0x109, 0x130, 0x131)...), Axes: axisCodes(0x20)}, control.DeviceKeyboard},
		{"media keys with programmable ones", Info{Keys: append(typingKeys(12), append(codeRange(0x290, 0x2ad), codeRange(0x2c0, 0x2c1)...)...)}, control.DeviceKeyboard},
		{"programmable keys alone", Info{Keys: append(codeRange(0x290, 0x2ad), codeRange(0x2c0, 0x2c1)...)}, control.DeviceUnknown},
		{"special keys of a Sony laptop", Info{Keys: append(typingKeys(20), keyCodes(0x121)...)}, control.DeviceKeyboard},
		{"mouse with twenty buttons", Info{Keys: codeRange(0x110, 0x123), Relative: true}, control.DeviceMouse},
		{"mouse with twenty buttons and keys", Info{Keys: append(typingKeys(20), codeRange(0x110, 0x123)...), Relative: true}, control.DeviceMouse},
		{"joystick with forty buttons", Info{Keys: append(codeRange(0x120, 0x12f), codeRange(0x2c0, 0x2d7)...)}, control.DeviceGamepad},
		{"gamepad that also types", Info{Keys: append(typingKeys(100), keyCodes(0x130, 0x131)...), Axes: axisCodes(0, 1)}, control.DeviceGamepad},
		{"mouse with every media key", Info{Keys: append(mediaKeys(), keyCodes(0x110, 0x111)...), Relative: true}, control.DeviceMouse},
		{"gamepad udev denies", Info{Keys: keyCodes(0x130, 0x131), Axes: axisCodes(0, 1), NoGame: true}, control.DeviceUnknown},
		{"keyboard udev denies to be a gamepad", Info{Keys: typingKeys(100), NoGame: true}, control.DeviceKeyboard},
		{"motion sensors", Info{Axes: axisCodes(0, 1, 2)}, control.DeviceUnknown},
		{"nothing", Info{}, control.DeviceUnknown},
	}
	for _, tt := range tests {
		if got := nodeType(tt.info); got != tt.want {
			t.Errorf("%s: nodeType = %v, want %v", tt.name, got, tt.want)
		}
	}
}

func TestDeviceType(t *testing.T) {
	keyboard := Info{Keys: typingKeys(100)}
	mouse := Info{Keys: keyCodes(0x110), Relative: true}
	media := Info{Keys: keyCodes(113, 114, 115)}
	pad := Info{Keys: keyCodes(0x130), Axes: axisCodes(0, 1)}
	sensors := Info{Axes: axisCodes(0, 1, 2)}

	tests := []struct {
		name  string
		nodes []Info
		want  control.DeviceType
	}{
		{"keyboard with media keys", []Info{keyboard, media}, control.DeviceKeyboard},
		{"keyboard with a pointing stick", []Info{keyboard, mouse}, control.DeviceKeyboard},
		// A mouse that presents a keyboard for its extra buttons must not
		// be taken for a keyboard: grabbing it would take the pointer away.
		{"mouse with a keyboard interface", []Info{mouse, keyboard}, control.DeviceMouse},
		{"controller with sensors", []Info{pad, sensors}, control.DeviceGamepad},
		{"unclassifiable first node", []Info{media, keyboard}, control.DeviceKeyboard},
		{"nothing recognisable", []Info{media, sensors}, control.DeviceUnknown},
		{"no nodes", nil, control.DeviceUnknown},
	}
	for _, tt := range tests {
		if got := deviceType(tt.nodes); got != tt.want {
			t.Errorf("%s: deviceType = %v, want %v", tt.name, got, tt.want)
		}
	}
}

func TestPartNames(t *testing.T) {
	tests := []struct {
		name  string
		nodes []Info
		want  []string
	}{
		{
			"keyboard: extra key nodes join the main part",
			[]Info{
				{Name: "ACME Keyboard", Keys: typingKeys(100)},
				{Name: "ACME Keyboard Consumer Control", Keys: keyCodes(113, 114, 115)},
				{Name: "ACME Keyboard Keyboard", Keys: typingKeys(100)}, // an N-key rollover interface
			},
			[]string{"", "", ""},
		},
		{
			"controller: nodes repeating an axis become parts",
			[]Info{
				{Name: "Wireless Controller", Keys: keyCodes(0x130), Axes: axisCodes(0, 1, 3, 4)},
				{Name: "Wireless Controller Touchpad", Keys: keyCodes(0x110), Axes: axisCodes(0, 1)},
				{Name: "Wireless Controller Motion Sensors", Axes: axisCodes(0, 1, 2)},
			},
			[]string{"", "Touchpad", "Motion Sensors"},
		},
		{
			"axes that do not collide join the main part",
			[]Info{
				{Name: "Stick", Axes: axisCodes(0, 1)},
				{Name: "Stick Throttle", Axes: axisCodes(2)},
			},
			[]string{"", ""},
		},
		{
			"parts without a distinct name are numbered",
			[]Info{
				{Name: "Pad", Axes: axisCodes(0)},
				{Name: "Pad", Axes: axisCodes(0)},
				{Name: "Pad Extra", Axes: axisCodes(0)},
				{Name: "Pad Extra", Axes: axisCodes(0)},
			},
			[]string{"", "part 2", "Extra", "part 4"},
		},
		{"no nodes", nil, []string{}},
	}
	for _, tt := range tests {
		if got := partNames(tt.nodes); !slices.Equal(got, tt.want) {
			t.Errorf("%s: partNames = %q, want %q", tt.name, got, tt.want)
		}
	}
}

func TestSplitByKind(t *testing.T) {
	mouse := Info{Name: "X Mouse", Keys: keyCodes(0x110, 0x111), Relative: true}
	tests := []struct {
		name  string
		nodes []Info
		want  [][]int
	}{
		{
			// VKB's sticks present a keyboard, to type what their buttons
			// are set up to type, media keys and a mouse.
			"a flight stick that types: a game controller, a keyboard with the media keys, a mouse",
			[]Info{
				{Name: "VKBsim Gladiator EVO R", Keys: keyCodes(0x120, 0x121, 0x2c0), Axes: axisCodes(0, 1)},
				{Name: "VKBsim Gladiator EVO R Keyboard", Keys: typingKeys(100)},
				{Name: "VKBsim Gladiator EVO R Consumer Control", Keys: keyCodes(113, 114, 115)},
				mouse,
			},
			[][]int{{0}, {1, 2}, {3}},
		},
		{
			"a game controller keeps its touchpad and motion sensors",
			[]Info{
				{Name: "Wireless Controller", Keys: keyCodes(0x130), Axes: axisCodes(0, 1, 3, 4)},
				{Name: "Wireless Controller Touchpad", Keys: keyCodes(0x110), Axes: axisCodes(0, 1)},
				{Name: "Wireless Controller Motion Sensors", Axes: axisCodes(0, 1, 2)},
			},
			[][]int{{0, 1, 2}},
		},
		{
			"a keyboard keeps its media keys and second interface",
			[]Info{
				{Name: "ACME Keyboard", Keys: typingKeys(100)},
				{Name: "ACME Keyboard Consumer Control", Keys: keyCodes(113, 114, 115)},
				{Name: "ACME Keyboard Keyboard", Keys: typingKeys(100)},
			},
			[][]int{{0, 1, 2}},
		},
		{
			"a keyboard with a pointing stick: a keyboard and a mouse",
			[]Info{{Name: "Laptop Keyboard", Keys: typingKeys(100)}, mouse},
			[][]int{{0}, {1}},
		},
		{
			"a mouse with a keyboard for its buttons: a mouse and a keyboard",
			[]Info{mouse, {Name: "X Mouse Keyboard", Keys: typingKeys(100)}},
			[][]int{{0}, {1}},
		},
		{
			"a game controller's media keys, with no keyboard, are a device of their own",
			[]Info{
				{Name: "Pad", Keys: keyCodes(0x130), Axes: axisCodes(0, 1)},
				{Name: "Pad Consumer Control", Keys: keyCodes(113, 114)},
			},
			[][]int{{0}, {1}},
		},
		{
			"a graphics tablet and the keyboard that types for its buttons are two",
			[]Info{
				{Name: "Tablet Pen", Keys: keyCodes(0x140, 0x14a, 0x14b), Axes: axisCodes(0, 1, 0x18)},
				{Name: "Tablet Keyboard", Keys: typingKeys(100)},
			},
			[][]int{{1}, {0}},
		},
		{
			"what only looks like a game controller is not the keyboard's",
			[]Info{
				{Name: "K", Keys: typingKeys(100)},
				{Name: "K Gamepad", Keys: keyCodes(0x130, 0x131), Axes: axisCodes(0, 1), NoGame: true},
				{Name: "K Consumer Control", Keys: keyCodes(113, 114)},
			},
			[][]int{{0, 2}, {1}},
		},
		{
			"a node that is no kind of device stays one",
			[]Info{{Name: "Power Button", Keys: keyCodes(116)}},
			[][]int{{0}},
		},
		{"no nodes", nil, nil},
	}
	for _, tt := range tests {
		if got := splitByKind(tt.nodes); !slices.EqualFunc(got, tt.want, slices.Equal) {
			t.Errorf("%s: splitByKind = %v, want %v", tt.name, got, tt.want)
		}
	}
}

func TestDescribeDevice(t *testing.T) {
	hw := control.HardwareID{Bus: 5, Vendor: 0x054c, Product: 0x09cc, Version: 0x8111}
	got := describeDevice([]Info{
		{Name: "Wireless Controller", Hardware: hw, Phys: "adapter", Keys: keyCodes(0x130)},
		{Name: "Wireless Controller Touchpad", Hardware: hw, Phys: "adapter", Uniq: "aa:bb"},
	})
	want := control.DeviceInfo{
		Hardware: hw, Name: "Wireless Controller", Serial: "aa:bb",
		Location: "adapter", Type: control.DeviceGamepad,
	}
	if got != want {
		t.Errorf("describeDevice = %+v, want %+v", got, want)
	}
	if got := describeDevice(nil); got != (control.DeviceInfo{}) {
		t.Errorf("describeDevice(nil) = %+v, want the zero value", got)
	}
}

func TestIsEventNode(t *testing.T) {
	for name, want := range map[string]bool{
		"event0": true, "event17": true, "event": false, "event1a": false,
		"mouse0": false, "js0": false, "by-id": false, "": false,
	} {
		if got := isEventNode(name); got != want {
			t.Errorf("isEventNode(%q) = %v, want %v", name, got, want)
		}
	}
}

// A laptop's touchpad stands alone and counts as a mouse; a game
// controller's touchpad is part of the controller, and a touchscreen,
// which has no button, is no mouse.
func TestTouchpadIsAMouse(t *testing.T) {
	pad := Info{Name: "SynPS/2 Synaptics TouchPad", Keys: keyCodes(btnLeft, btnToolFinger, btnTouch), Axes: axisCodes(0, 1, 0x35, 0x36)}
	if got := describeDevice([]Info{pad}).Type; got != control.DeviceMouse {
		t.Errorf("a touchpad is a %v", got)
	}
	screen := Info{Name: "Touchscreen", Keys: keyCodes(btnToolFinger, btnTouch), Axes: axisCodes(0, 1)}
	if got := describeDevice([]Info{screen}).Type; got != control.DeviceUnknown {
		t.Errorf("a touchscreen is a %v", got)
	}
	controller := Info{Name: "Wireless Controller", Keys: keyCodes(0x130), Axes: axisCodes(0, 1)}
	if got := describeDevice([]Info{controller, pad}).Type; got != control.DeviceGamepad {
		t.Errorf("a controller with a touchpad is a %v", got)
	}
}
