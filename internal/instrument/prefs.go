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
}

// DeviceKey names a device for what is chosen for it: by its name, its
// kind and where it is connected, as a snapshot names it. Two keyboards of
// one model are two devices; one that is plugged in elsewhere is another.
func DeviceKey(name, kind, location string) string {
	return name + "\x00" + kind + "\x00" + location
}
