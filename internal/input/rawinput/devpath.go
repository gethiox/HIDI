package rawinput

import (
	"regexp"
	"strconv"
	"strings"
)

// identity is what the interface path of a device says about it.
type identity struct {
	vendor, product uint16
	// xinput is set for a controller Windows also offers through XInput,
	// its interface for Xbox controllers, which the path marks with IG_.
	xinput bool
	// group is the same for all the interfaces of one piece of hardware
	// and different for another piece of the same model.
	group string
}

// bluetoothID finds the vendor and the product in the path of a Bluetooth
// device, written in capitals.
var bluetoothID = regexp.MustCompile(`_VID&(?:[0-9A-F]{4}|[0-9A-F]{2})([0-9A-F]{4})_PID&([0-9A-F]{4})`)

// bluetoothPath reports whether the path is that of a Bluetooth device: it
// begins with the service the device offers.
func bluetoothPath(path string) bool {
	path = strings.ToUpper(path)
	return strings.Contains(path, "{00001124-") || strings.Contains(path, "{00001812-")
}

// parsePath reads a device interface path as Raw Input reports it, such as
//
//	\\?\HID#VID_046D&PID_C31C&MI_00#7&2a1b3c4d&0&0000#{884b96c3-...}
//
// or, for a Bluetooth and a Bluetooth LE device, where the numbers follow
// that of who gave out the vendor's:
//
//	\\?\HID#{00001124-...}_VID&0002054c_PID&09cc&Col01#8&2a1b3c4d&0&0000#{884b96c3-...}
//	\\?\HID#{00001812-...}_Dev_VID&02045e_PID&0b13_REV&0509_...#9&2a1b3c4d&0&0000#{884b96c3-...}
//
// A keyboard often has several interfaces, one for its keys and one for
// its media keys. They differ in the MI_ and Col parts and in the last
// number of the instance, and share the rest, which is what group keeps.
// For a path that does not have this form, such as that of a built-in
// keyboard, the group is the whole path.
func parsePath(path string) identity {
	id := identity{group: strings.ToUpper(path)}
	parts := strings.Split(path, "#")
	if len(parts) < 3 {
		return id
	}
	hardware := strings.ToUpper(parts[1])
	if m := bluetoothID.FindStringSubmatch(hardware); m != nil {
		id.vendor, id.product = hex16(m[1]), hex16(m[2])
	}
	var kept []string
	for field := range strings.SplitSeq(hardware, "&") {
		switch {
		case strings.HasPrefix(field, "VID_"):
			id.vendor = hex16(field[4:])
		case strings.HasPrefix(field, "PID_"):
			id.product = hex16(field[4:])
		case strings.HasPrefix(field, "IG_"):
			id.xinput = true
			continue
		case strings.HasPrefix(field, "MI_"), strings.HasPrefix(field, "COL"):
			continue // tells the interfaces of one device apart
		}
		kept = append(kept, field)
	}
	// The instance is "7&2a1b3c4d&0&0000": everything before the last
	// part names the place the hardware is plugged in.
	instance := strings.ToUpper(parts[2])
	if i := strings.LastIndex(instance, "&"); i >= 0 {
		instance = instance[:i]
	}
	id.group = strings.Join(kept, "&") + "#" + instance
	return id
}

// instanceID turns the interface path of a device into the name Windows
// knows the device by in its tree of devices:
//
//	\\?\HID#VID_046D&PID_C31C&MI_00#7&2a1b3c4d&0&0000#{884b96c3-...}
//
// becomes HID\VID_046D&PID_C31C&MI_00\7&2a1b3c4d&0&0000. It returns an
// empty string for a path that does not have this form.
func instanceID(path string) string {
	path = strings.TrimPrefix(path, `\\?\`)
	parts := strings.Split(path, "#")
	if len(parts) < 3 {
		return ""
	}
	return strings.Join(parts[:len(parts)-1], `\`)
}

// hex16 reads up to four hexadecimal digits at the start of s.
func hex16(s string) uint16 {
	if len(s) > 4 {
		s = s[:4]
	}
	v, err := strconv.ParseUint(s, 16, 16)
	if err != nil {
		return 0
	}
	return uint16(v)
}
