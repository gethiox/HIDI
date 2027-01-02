package report

import (
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/gethiox/HIDI/internal/control"
	"github.com/gethiox/HIDI/internal/input"
	"github.com/gethiox/HIDI/internal/settings"
)

func sample() Report {
	pad := Device{Profile: "Default gamepad (factory)", Examined: input.Examined{
		Name: "Wireless Controller aa:bb:cc:dd:ee:ff", Serial: "secret-serial", Hardware: control.HardwareID{Bus: 5, Vendor: 0x054c, Product: 0x09cc, Version: 0x8111},
		Connection: "Bluetooth", Type: control.DeviceGamepad, Why: "game controller buttons: 2, axes: 1",
		Interfaces: []input.ExaminedInterface{{
			Node: "event5", Name: "Wireless Controller", Type: control.DeviceGamepad, Why: "game controller buttons: 2, axes: 1",
			Keys:     []control.Code{control.Key(1), control.Key(2), control.Key(3), control.Key(0x130), control.Key(0x131)},
			Axes:     []input.ExaminedAxis{{Code: control.Axis(0), Ranged: true, Max: 255, Placed: true, At: 128}, {Code: control.Axis(1)}, {Code: control.Axis(2), Ranged: true, Max: 9}},
			Relative: []control.Code{control.Relative(0)},
			Notes:    []string{"udev: ID_INPUT=1"},
		}},
	}}
	s := settings.Default()
	s.Lights.Address = "studio.example:6742"
	s.Output.Connect = []string{"/home/ann/synth"}
	return Report{
		Created: time.Date(2027, 1, 2, 3, 4, 5, 0, time.UTC), HIDI: "hidi 2.1.2 linux/amd64", System: "Linux", Running: "no",
		Devices: []Device{
			{Examined: input.Examined{Name: "Volume", Type: control.DeviceUnknown, Why: "no game controller buttons, and 2 keyboard keys of at least 10"}},
			{Examined: input.Examined{Name: "Locked", Err: errors.New("open /dev/input/event9: permission denied"), Interfaces: []input.ExaminedInterface{{Node: "event9"}}}},
			{Examined: input.Examined{Name: "HIDI", Skipped: true, Why: "made by HIDI to pass on what it does not play"}},
			{Examined: input.Examined{Name: "Mouse", Type: control.DeviceMouse, Why: "moves the pointer and has a left button"}},
			pad,
		},
		Settings: s, SettingsNote: "in use, not the same as the saved ones", Home: "/home/ann",
	}
}

func TestText(t *testing.T) {
	got := string(sample().Text())
	const want = `HIDI report
===========

Check this report before sharing it. It may contain personal information, such as device names.

Created: 2027-01-02 03:04
HIDI:    2.1.2 linux/amd64
System:  Linux
Running: no

Devices
-------

1. Wireless Controller (removed)
   ID:      0005:054c:09cc:8111, Bluetooth
   Type:    game controller (game controller buttons: 2, axes: 1)
   Used:    yes
   Profile: Default gamepad (factory)
   Interface 1: event5, Wireless Controller, game controller (game controller buttons: 2, axes: 1)
      Buttons: BTN_SOUTH, BTN_EAST
      Codes of the 5 keys and buttons: 1-3,130-131
      Axes: ABS_X 0 to 255 at 128, ABS_Y (unknown range and position), ABS_Z 0 to 9 (unknown position)
      Relative axes: REL_X
      udev: ID_INPUT=1

2. Mouse
   ID:      0000:0000:0000:0000, unknown connection
   Type:    mouse (moves the pointer and has a left button)
   Used:    only to move virtual knobs

3. Locked
   ID:      0000:0000:0000:0000, unknown connection
   Used:    no, it cannot be opened: open /dev/input/event9: permission denied
   Interface: event9

4. Volume
   ID:      0000:0000:0000:0000, unknown connection
   Type:    unknown (no game controller buttons, and 2 keyboard keys of at least 10)
   Used:    no, no profile is for it

5. HIDI
   ID:      0000:0000:0000:0000, unknown connection
   Used:    no, made by HIDI to pass on what it does not play

Settings (in use, not the same as the saved ones)
-------------------------------------------------

`
	if !strings.HasPrefix(got, want) {
		t.Errorf("the report is\n%s", got)
	}
	// All the settings but the one address, and nothing that is private.
	for _, line := range strings.Split(string(sample().Settings.Text()), "\n") {
		if line == "" || strings.HasPrefix(line, "#") || strings.HasPrefix(line, "address") || strings.HasPrefix(line, "connect") {
			continue
		}
		if !strings.Contains(got, line+"\n") {
			t.Errorf("the setting %s is missing", line)
		}
	}
	for _, private := range []string{"secret-serial", "aa:bb", "studio.example", "/home/ann", "# "} {
		if strings.Contains(got, private) {
			t.Errorf("the report has %q in it", private)
		}
	}
	for _, line := range []string{`address = "(removed)"`, `connect = ["~/synth"]`} {
		if !strings.Contains(got, line) {
			t.Errorf("the report lacks %s", line)
		}
	}
}

func TestUsed(t *testing.T) {
	for want, d := range map[string]Device{
		"no, not an active device in the settings": {Profile: "P", Blocked: true},
		"yes, but turned off on its card":          {Profile: "P", Off: true},
		"no, no profile is for it":                 {Examined: input.Examined{Type: control.DeviceKeyboard}, Blocked: true},
	} {
		if got := d.used(); got != want {
			t.Errorf("%q, want %q", got, want)
		}
	}
	if r := (Report{DevicesErr: errors.New("no /dev/input")}); !strings.Contains(string(r.Text()), "Failed to list the input devices: no /dev/input") {
		t.Errorf("the report is\n%s", r.Text())
	}
}

// An address on this computer says nothing about the user, and is kept.
func TestLocal(t *testing.T) {
	for address, want := range map[string]bool{
		"127.0.0.1:6742": true, "localhost:1": true, "[::1]:6742": true, "127.3.2.1:1": true,
		"192.168.1.4:6742": false, "studio:6742": false, "half typed": false,
	} {
		if got := local(address); got != want {
			t.Errorf("%s: %v", address, got)
		}
	}
}

// The home directory of a user of Windows is left out however it is written.
func TestPrivateWindows(t *testing.T) {
	r := Report{Home: `C:\Users\Ann`}
	got := r.private(`C:\Users\Ann\x, "C:\\Users\\Ann\\x", C:/Users/Ann/x`)
	if strings.Contains(got, "Ann") || got != `~\x, "~\\x", ~/x` {
		t.Error(got)
	}
}
