package rawinput

// What Windows calls the kinds of raw input devices, from winuser.h.
const (
	rimTypeMouse    = 0
	rimTypeKeyboard = 1
	rimTypeHID      = 2
)

// interfaceKind is what HIDI makes of an interface of a device.
type interfaceKind uint8

const (
	kindOther interfaceKind = iota
	kindKeyboard
	kindMedia      // the media keys of a keyboard, or of something else
	kindController // a game controller
	kindSteam      // the interface a Steam Controller of 2026 reports on
	kindMouse      // which HIDI follows as the one pointer Windows has
)

// kindOf tells the kind of an interface by what Windows says of it: its type,
// and for a HID interface its usage and its maker.
func kindOf(typ uint32, usagePage, usage uint16, vendor, product uint32) interfaceKind {
	switch {
	case typ == rimTypeMouse:
		return kindMouse
	case typ == rimTypeKeyboard:
		return kindKeyboard
	case typ != rimTypeHID:
		return kindOther
	case isConsumerControl(usagePage, usage):
		return kindMedia
	case isGameController(usagePage, usage):
		return kindController
	case isSteamInterface(usagePage, usage, uint16(vendor), uint16(product)):
		return kindSteam
	}
	return kindOther
}

// connection says how a device is connected, by the path of its interface.
func connection(id identity, path string) string {
	switch {
	case bluetoothPath(path):
		return "Bluetooth"
	case id.vendor != 0:
		return "USB"
	}
	return ""
}
