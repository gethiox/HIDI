package gui

import (
	"testing"

	"github.com/gethiox/HIDI/internal/ipc"
)

// A click on the sign goes round on, off, shown only; lights that are on
// and dark skip being off. The note says what is and what comes.
func TestLightStates(t *testing.T) {
	for _, tt := range []struct {
		in        ipc.Instrument
		now, next string
		mode      string
	}{
		{ipc.Instrument{Lit: true}, "Enabled", "Disabled", LightsOff},
		{ipc.Instrument{LightNote: "unsupported device"}, "Disabled (unsupported device)", "Simulated", LightsSimulated},
		{ipc.Instrument{LightNote: "no OpenRGB server"}, "Disabled (no OpenRGB server)", "Simulated", LightsSimulated},
		{ipc.Instrument{}, "Disabled (looking for the keyboard)", "Simulated", LightsSimulated},
		{ipc.Instrument{LightMode: LightsOff}, "Disabled", "Simulated", LightsSimulated},
		{ipc.Instrument{LightMode: LightsSimulated, Simulated: true}, "Simulated", "Enabled", "on"},
	} {
		now, next := LightStates(tt.in)
		if now != tt.now || next != tt.next || NextLightMode(tt.in) != tt.mode {
			t.Errorf("%+v: %q, %q, %q; want %q, %q, %q", tt.in, now, next, NextLightMode(tt.in), tt.now, tt.next, tt.mode)
		}
	}
}
