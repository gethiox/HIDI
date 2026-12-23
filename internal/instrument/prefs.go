package instrument

// Prefs is what the user chose for one device, apart from its profile:
// it is about this one device, not a kind of device. HIDI keeps it for
// the next start (see [Options.SavePrefs]). The zero value is a device
// as HIDI comes.
type Prefs struct {
	// Off says that the device is turned off by itself, by its own
	// switch or its profile's hidi_device_toggle: it plays nothing, and
	// is given back to the system, also while HIDI is on.
	Off bool `json:"off,omitempty"`
	// Lights is what HIDI does with the lights of the keyboard.
	Lights LightMode `json:"lights,omitempty"`
	// RawPort is the Virtual Raw MIDI port the instrument has, where they
	// are in use: the number of one, from 1, [output.RawByMode] for one
	// HIDI gives it, or [output.RawNone].
	RawPort int `json:"raw_midi_port,omitempty"`
}

// LightMode is what HIDI does with the lights of a keyboard.
type LightMode string

const (
	// LightsOn lights the keys through OpenRGB, where OpenRGB has the
	// keyboard: as HIDI comes.
	LightsOn LightMode = ""
	// LightsOff leaves the lights of the keyboard alone.
	LightsOff LightMode = "off"
	// LightsSimulated leaves them alone too, and shows in the window
	// what they would show.
	LightsSimulated LightMode = "simulated"
)

// ParseLightMode reads a light mode as it is written: "on" or empty,
// "off" or "simulated".
func ParseLightMode(s string) (LightMode, bool) {
	switch LightMode(s) {
	case LightsOn, "on":
		return LightsOn, true
	case LightsOff, LightsSimulated:
		return LightMode(s), true
	}
	return LightsOn, false
}

// DeviceKey names a device for what is chosen for it: by its name, its
// kind and where it is connected, as a snapshot names it. Two keyboards of
// one model are two devices; one that is plugged in elsewhere is another.
func DeviceKey(name, kind, location string) string {
	return name + "\x00" + kind + "\x00" + location
}
