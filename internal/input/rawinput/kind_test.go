package rawinput

import "testing"

func TestKindOf(t *testing.T) {
	for _, tt := range []struct {
		name            string
		typ             uint32
		page, usage     uint16
		vendor, product uint32
		want            interfaceKind
	}{
		{"mouse", rimTypeMouse, 0, 0, 0, 0, kindMouse},
		{"keyboard", rimTypeKeyboard, 0, 0, 0, 0, kindKeyboard},
		{"media keys", rimTypeHID, pageConsumer, usageConsumerControl, 1, 2, kindMedia},
		{"gamepad", rimTypeHID, pageDesktop, usageGamepad, 1, 2, kindController},
		{"joystick", rimTypeHID, pageDesktop, usageJoystick, 1, 2, kindController},
		{"Steam Controller", rimTypeHID, usagePageVendor, 1, valveVendor, 0x1302, kindSteam},
		{"something of its maker's", rimTypeHID, usagePageVendor, 1, 1, 2, kindOther},
		{"system control", rimTypeHID, pageDesktop, 0x80, 1, 2, kindOther},
		{"a type nobody knows", 9, pageDesktop, usageGamepad, 1, 2, kindOther},
	} {
		if got := kindOf(tt.typ, tt.page, tt.usage, tt.vendor, tt.product); got != tt.want {
			t.Errorf("%s: %d, want %d", tt.name, got, tt.want)
		}
	}
}

func TestConnection(t *testing.T) {
	for path, want := range map[string]string{
		`\\?\HID#VID_046D&PID_C31C&MI_00#7&2a1b3c4d&0&0000#{884b96c3-56ef-11d1-bc8c-00a0c91405dd}`:                                       "USB",
		`\\?\HID#{00001124-0000-1000-8000-00805f9b34fb}_VID&0002054c_PID&09cc&Col01#8&2a1b3c4d&0&0000#{884b96c3-56ef}`:                   "Bluetooth",
		`\\?\HID#{00001812-0000-1000-8000-00805f9b34fb}_Dev_VID&02045e_PID&0b13_REV&0509_aabbccddeeff#9&2a1b3c4d&0&0000#{884b96c3-56ef}`: "Bluetooth",
		`\\?\ACPI#PNP0303#4&2a1b3c4d&0#{884b96c3-56ef}`:                                                                                  "",
	} {
		if got := connection(parsePath(path), path); got != want {
			t.Errorf("%s: %q, want %q", path, got, want)
		}
	}
}
