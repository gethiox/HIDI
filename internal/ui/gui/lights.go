package gui

import "github.com/gethiox/HIDI/internal/ipc"

// What HIDI does with the lights of a keyboard, as a snapshot and the
// "device_lights" request write it.
const (
	LightsOn        = ""
	LightsOff       = "off"
	LightsSimulated = "simulated"
)

// NextLightMode is what a click on the sign of a keyboard's lights makes
// of them: on goes off, off is shown in the window only, and that goes on
// again. Lights that are on and that HIDI cannot reach are as good as
// off, and go to being shown at once.
func NextLightMode(in ipc.Instrument) string {
	switch in.LightMode {
	case LightsOff:
		return LightsSimulated
	case LightsSimulated:
		return "on"
	}
	if !in.Lit {
		return LightsSimulated
	}
	return LightsOff
}

// LightStates names what is done with the lights of a keyboard now and
// what a click makes of it, as the note on the sign says them.
func LightStates(in ipc.Instrument) (now, next string) {
	name := func(mode string) string {
		switch mode {
		case LightsOff:
			return "Disabled"
		case LightsSimulated:
			return "Simulated"
		}
		return "Enabled"
	}
	now = name(in.LightMode)
	if in.LightMode == LightsOn && !in.Lit {
		why := in.LightNote
		if why == "" {
			why = "looking for the keyboard"
		}
		now = "Disabled (" + why + ")"
	}
	return now, name(NextLightMode(in))
}
