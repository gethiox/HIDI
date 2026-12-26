package gui

import (
	"slices"
	"strings"
	"testing"

	"github.com/gethiox/HIDI/internal/ipc"
	"github.com/gethiox/HIDI/internal/output"
)

func TestBluetoothText(t *testing.T) {
	for _, c := range []struct {
		b       *ipc.Bluetooth
		want    string
		problem bool
	}{
		{nil, "disabled", false},
		{&ipc.Bluetooth{}, "starting", false},
		{&ipc.Bluetooth{Problem: "no Bluetooth adapter found"}, "no Bluetooth adapter found", true},
		{&ipc.Bluetooth{Ready: true}, "no receivers connected", false},
		{&ipc.Bluetooth{Ready: true, Name: "HIDI pi", Pairing: true, Receivers: []string{"Pixel"}}, `pairing allowed; connect to "HIDI pi" from the other device`, false},
		{&ipc.Bluetooth{Ready: true, Receivers: []string{"Pixel", "iPad"}}, "connected: Pixel, iPad", false},
	} {
		if got, problem := bluetoothText(c.b); got != c.want || problem != c.problem {
			t.Errorf("%+v: %q, %v", c.b, got, problem)
		}
	}
}

func TestCapture(t *testing.T) {
	var c capture
	one := func(keys ...string) map[string][]string { return map[string][]string{"kbd": keys} }
	steps := []struct {
		down map[string][]string
		done bool
	}{
		{one(), false}, // nothing pressed yet
		{one("KEY_LEFTCTRL"), false},
		{one("KEY_LEFTCTRL", "KEY_LEFTSHIFT"), false},
		{one("KEY_LEFTSHIFT"), false}, // one let go: still counted
		{one(), true},
	}
	for i, s := range steps {
		if got := c.step(s.down); got != s.done {
			t.Fatalf("step %d: done = %v, want %v", i, got, s.done)
		}
	}
	if want := []string{"KEY_LEFTCTRL", "KEY_LEFTSHIFT"}; !slices.Equal(c.keys, want) {
		t.Errorf("keys = %v, want %v", c.keys, want)
	}

	// No more keys than a hand can hold.
	c = capture{}
	c.step(one("KEY_A", "KEY_B", "KEY_C", "KEY_D", "KEY_E"))
	if len(c.keys) != maxToggleKeys {
		t.Errorf("%d keys taken, want %d", len(c.keys), maxToggleKeys)
	}

	// The keys of one keyboard only: the combination is looked for on
	// each device by itself.
	c = capture{}
	c.step(map[string][]string{"a": {"KEY_LEFTCTRL"}})
	c.step(map[string][]string{"a": {"KEY_LEFTCTRL"}, "b": {"KEY_F13"}})
	if !c.step(map[string][]string{"b": {"KEY_F13"}}) {
		t.Error("not complete although the keyboard it began on has no key down")
	}
	if want := []string{"KEY_LEFTCTRL"}; !slices.Equal(c.keys, want) {
		t.Errorf("keys = %v, want %v", c.keys, want)
	}
}

func TestKeysDown(t *testing.T) {
	state := &ipc.Snapshot{Instruments: []ipc.Instrument{
		{Name: "K", Location: "usb-1", Type: "keyboard", Buttons: []ipc.Button{{Name: "KEY_A", Down: true}, {Name: "KEY_B"}, {Name: "KEY_F", Part: "Extra", Down: true}}},
		{Name: "K", Location: "usb-2", Type: "keyboard", Buttons: []ipc.Button{{Name: "KEY_A", Down: true}, {Name: "KEY_C", Down: true}}},
		// Of two that nothing tells apart, each has its own keys.
		{Name: "K", Location: "usb-2", Type: "keyboard", Twin: 1, Buttons: []ipc.Button{{Name: "KEY_D", Down: true}}},
		{Name: "Pad", Type: "gamepad", Buttons: []ipc.Button{{Name: "BTN_SOUTH", Down: true}}},
	}}
	got := keysDown(state)
	if len(got) != 3 || !slices.Equal(got["K | keyboard | usb-2 | 2"], []string{"KEY_D"}) || !slices.Equal(got["K | keyboard | usb-1"], []string{"KEY_A"}) || !slices.Equal(got["K | keyboard | usb-2"], []string{"KEY_A", "KEY_C"}) {
		t.Errorf("keysDown = %q", got)
	}
	if got := keysDown(nil); len(got) != 0 {
		t.Errorf("keysDown without HIDI = %v", got)
	}
}

func TestTogglePort(t *testing.T) {
	usb := output.Port{ID: "24:0", Name: "USB MIDI Interface MIDI 1"}
	synth := output.Port{ID: "128:0", Name: "FLUID Synth"}
	connect := []string{"usb midi", "Old Piano"}
	if !portChosen(connect, usb) || portChosen(connect, synth) {
		t.Fatal("portChosen is wrong")
	}
	if got, _ := togglePort(connect, synth); !slices.Equal(got, []string{"usb midi", "Old Piano", "FLUID Synth"}) {
		t.Errorf("adding = %v", got)
	}
	// An entry that is a part of the name may select other ports too: it
	// stays, and is named.
	if got, still := togglePort(connect, usb); !slices.Equal(got, connect) || still != "usb midi" {
		t.Errorf("removing what a part of a name selects = %v, still %q", got, still)
	}
	// The whole name, in whatever case, and the ID are taken out.
	if got, still := togglePort([]string{"usb midi interface midi 1", "Old Piano"}, usb); !slices.Equal(got, []string{"Old Piano"}) || still != "" {
		t.Errorf("removing by name = %v, still %q", got, still)
	}
	if got, _ := togglePort([]string{"24:0"}, usb); len(got) != 0 {
		t.Errorf("removing by ID = %v", got)
	}
	if got, want := absentPorts(connect, []output.Port{usb, synth}), []string{"Old Piano"}; !slices.Equal(got, want) {
		t.Errorf("absentPorts = %v, want %v", got, want)
	}
}

func TestAddAddress(t *testing.T) {
	list := []string{"studio.local"}
	if got, ok := addAddress(list, "10.0.0.5:5010"); !ok || len(got) != 2 || got[1] != "10.0.0.5:5010" || len(list) != 1 {
		t.Errorf("%q, %v", got, ok)
	}
	for _, bad := range []string{"", "studio.local", "mac:midi"} {
		if got, ok := addAddress(list, bad); ok || len(got) != 1 {
			t.Errorf("%q was added: %q", bad, got)
		}
	}
}

func TestNetworkText(t *testing.T) {
	for _, c := range []struct {
		n       *ipc.Network
		want    string
		problem bool
	}{
		{nil, "disabled", false},
		{&ipc.Network{Name: "HIDI pi"}, "starting", false},
		{&ipc.Network{Name: "HIDI pi", Problem: "address already in use"}, "address already in use", true},
		{&ipc.Network{Name: "HIDI pi", Port: 5004}, `visible as "HIDI pi", no receivers connected`, false},
		{&ipc.Network{Name: "HIDI pi", Port: 5004, Receivers: []ipc.Receiver{{Name: "iPad", DelayMS: 2.24}, {Name: "Mac"}}}, "connected: iPad (2.2 ms), Mac", false},
	} {
		if got, problem := networkText(c.n); got != c.want || problem != c.problem {
			t.Errorf("%+v: %q, %v", c.n, got, problem)
		}
	}
}

func TestSerialText(t *testing.T) {
	for _, c := range []struct {
		p       ipc.Serial
		want    string
		problem bool
	}{
		{ipc.Serial{}, "starting", false},
		{ipc.Serial{Problem: "/dev/serial0 is not a serial port"}, "/dev/serial0 is not a serial port", true},
		{ipc.Serial{Ready: true, Baud: 31250}, "sending MIDI 1.0 at 31250 baud", false},
		{ipc.Serial{Ready: true, Baud: 1000000, MIDI2: true}, "sending MIDI 2.0 at 1000000 baud", false},
	} {
		if got, problem := serialText(&c.p); got != c.want || problem != c.problem {
			t.Errorf("%+v: %q, %v", c.p, got, problem)
		}
	}
	if got := serialPorts("/dev/a", []string{"/dev/b", "/dev/a"}); len(got) != 2 {
		t.Errorf("the ports to choose from: %q", got)
	}
	if got := serialPorts("/dev/serial0", []string{"/dev/b"}); len(got) != 2 || serialName(got[0]) != "serial0" {
		t.Errorf("the ports to choose from: %q", got)
	}
}

func TestMIDIVersion(t *testing.T) {
	for _, c := range []struct {
		s              ipc.Snapshot
		label, mention string
		problem        bool
	}{
		{ipc.Snapshot{}, "MIDI 1.0", "can be enabled", false},
		{ipc.Snapshot{NoLocalMIDI: true}, "MIDI 1.0", "Network and Bluetooth", false},
		{ipc.Snapshot{MIDI2: true}, "MIDI 2.0", "without MIDI 2.0 support", false},
		{ipc.Snapshot{MIDI2: true, Network: &ipc.Network{}}, "MIDI 2.0", "Network and Bluetooth", false},
		{ipc.Snapshot{NoLocalMIDI: true, Serial: &ipc.Serial{MIDI2: true}}, "MIDI 2.0", "Serial MIDI uses MIDI 2.0", false},
		{ipc.Snapshot{NoLocalMIDI: true, Serial: &ipc.Serial{}}, "MIDI 1.0", "Serial MIDI uses MIDI 1.0", false},
		{ipc.Snapshot{Serial: &ipc.Serial{MIDI2: true}}, "MIDI 1.0", "Serial MIDI uses MIDI 2.0", false},
		{ipc.Snapshot{MIDI2Problem: "old kernel"}, "MIDI 1.0", "old kernel", true},
	} {
		label, about, problem := midiVersion(&c.s)
		if label != c.label || !strings.Contains(about, c.mention) || problem != c.problem {
			t.Errorf("%+v: %q, %q, %t", c.s, label, about, problem)
		}
	}
}
