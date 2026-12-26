package main

import (
	"errors"
	"log/slog"
	"slices"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/gethiox/HIDI/internal/control"
	"github.com/gethiox/HIDI/internal/instrument"
	"github.com/gethiox/HIDI/internal/ipc"
	"github.com/gethiox/HIDI/internal/light"
	"github.com/gethiox/HIDI/internal/output"
	"github.com/gethiox/HIDI/internal/settings"
)

// The outputs follow the settings while HIDI runs.
func TestLiveNetwork(t *testing.T) {
	log := slog.New(slog.DiscardHandler)
	s := settings.Default()
	n := newNetwork(s, func(string) *slog.Logger { return log }, func() {})
	router := output.NewRouter(func() ([]output.Port, error) { return nil, nil }, output.MatchPorts(nil), nil)
	var address atomic.Pointer[string]
	live := newLiveSettings(runOptions{given: map[string]bool{}}, s, instrument.NewManager(instrument.Options{}), light.NewHub(light.Options{Disabled: true}), &address, router, n,
		log, func([]control.Code) {}, func() {})

	var now ipc.Snapshot
	n.describe(&now)
	if now.NoLocalMIDI || now.Network != nil {
		t.Errorf("at first: %+v", now)
	}
	s.Output.LocalMIDI, s.Output.NetworkMIDI, s.Output.NetworkConnect = false, true, []string{"127.0.0.1:9"}
	live.try(s)
	now = ipc.Snapshot{}
	n.describe(&now)
	if !now.NoLocalMIDI || now.Network == nil || !strings.HasPrefix(now.Network.Name, "HIDI") {
		t.Errorf("turned on: %+v", now)
	}
	if now.Bluetooth != nil {
		t.Errorf("Bluetooth is on: %+v", now.Bluetooth)
	}
	if err := n.pair(); err == nil || !strings.Contains(err.Error(), "bluetooth_midi") {
		t.Errorf("pairing while Bluetooth is off: %v", err)
	}
	s.Output.BluetoothMIDI = true
	live.try(s)
	now = ipc.Snapshot{}
	n.describe(&now)
	if now.Bluetooth == nil || now.Bluetooth.Name != now.Network.Name || now.Bluetooth.Pairing {
		t.Errorf("with Bluetooth: %+v", now.Bluetooth)
	}
	if err := n.pair(); err != nil {
		t.Error(err)
	}
	if now.Serial != nil || n.fine() {
		t.Errorf("the serial port is used: %+v", now.Serial)
	}
	s.Output.SerialMIDI, s.Output.SerialMIDI2, s.Output.SerialPort = true, true, "/dev/ttyACM0"
	live.try(s)
	now = ipc.Snapshot{}
	n.describe(&now)
	if now.Serial == nil || *now.Serial != (ipc.Serial{Port: "/dev/ttyACM0", Baud: 1_000_000, MIDI2: true}) || !live.playing.FineValues {
		t.Errorf("with the serial port: %+v", now.Serial)
	}
	s.Output.SerialMIDI = false
	live.try(s)
	if live.playing.FineValues {
		t.Error("fine values though nothing carries MIDI 2.0")
	}
	now = ipc.Snapshot{}
	n.describe(&now)
	if !now.Bluetooth.Pairing {
		t.Error("nobody can pair")
	}
	live.try(settings.Default())
	now = ipc.Snapshot{}
	n.describe(&now)
	if now.NoLocalMIDI || now.Network != nil || now.Bluetooth != nil {
		t.Errorf("turned off: %+v", now)
	}
}

// What is shown is the version of MIDI in use, not the one asked for.
func TestMIDI2InUse(t *testing.T) {
	was := checkMIDI2
	defer func() { checkMIDI2 = was }()
	log := slog.New(slog.DiscardHandler)
	n := newNetwork(settings.Default(), func(string) *slog.Logger { return log }, func() {})
	for _, c := range []struct {
		wanted, local, able bool
		midi2               bool
		problem             string
	}{
		{false, true, false, false, ""},
		{true, true, true, true, ""},
		{true, false, true, false, ""},
		{true, true, false, false, "old kernel"},
		{false, true, false, false, ""},
	} {
		checkMIDI2 = func() error {
			if !c.able {
				return errors.New("old kernel")
			}
			return nil
		}
		n.local.Store(c.local)
		n.setMIDI2(c.wanted)
		var now ipc.Snapshot
		n.describe(&now)
		if now.MIDI2 != c.midi2 || now.MIDI2Problem != c.problem {
			t.Errorf("%+v: %t, %q", c, now.MIDI2, now.MIDI2Problem)
		}
	}
}

func TestDescribeOutputs(t *testing.T) {
	for _, c := range []struct {
		s    ipc.Snapshot
		want []string
	}{
		{ipc.Snapshot{}, nil},
		{ipc.Snapshot{NoLocalMIDI: true}, []string{"Local MIDI devices are disabled"}},
		{ipc.Snapshot{MIDI2: true}, []string{"Local MIDI devices use MIDI 2.0"}},
		{ipc.Snapshot{MIDI2Problem: "old kernel"}, []string{"Local MIDI devices use MIDI 1.0; MIDI 2.0 is unavailable: old kernel"}},
		{ipc.Snapshot{Network: &ipc.Network{Name: "HIDI pi", Problem: "address already in use"}}, []string{"Network MIDI is unavailable: address already in use"}},
		{ipc.Snapshot{Network: &ipc.Network{Name: "HIDI pi", Port: 5004}}, []string{`Network MIDI "HIDI pi", port 5004`, "  no receivers connected"}},
		{ipc.Snapshot{Network: &ipc.Network{Name: "HIDI pi", Port: 5004, Missing: []string{"mac.local"},
			Receivers: []ipc.Receiver{{Name: "iPad", Address: "10.0.0.5:5004", DelayMS: 2.25}, {Name: "Mac", Address: "10.0.0.6:5004"}}}},
			[]string{`Network MIDI "HIDI pi", port 5004`, "  connected: iPad (10.0.0.5:5004), 2.2 ms", "  connected: Mac (10.0.0.6:5004)", "  unavailable: mac.local"}},
		{ipc.Snapshot{Serial: &ipc.Serial{Problem: "/dev/serial0 is not a serial port"}}, []string{"Serial MIDI is unavailable: /dev/serial0 is not a serial port"}},
		{ipc.Snapshot{Serial: &ipc.Serial{Port: "/dev/serial0", Baud: 31250, Ready: true}}, []string{"Serial MIDI on /dev/serial0: MIDI 1.0, 31250 baud"}},
		{ipc.Snapshot{Bluetooth: &ipc.Bluetooth{Name: "HIDI pi", Problem: "no Bluetooth adapter found"}}, []string{"Bluetooth MIDI is unavailable: no Bluetooth adapter found"}},
		{ipc.Snapshot{Bluetooth: &ipc.Bluetooth{Name: "HIDI pi", Ready: true, Pairing: true}}, []string{`Bluetooth MIDI "HIDI pi"`, "  pairing allowed", "  no receivers connected"}},
		{ipc.Snapshot{Bluetooth: &ipc.Bluetooth{Name: "HIDI pi", Ready: true, Receivers: []string{"Pixel"}}}, []string{`Bluetooth MIDI "HIDI pi"`, "  connected: Pixel"}},
	} {
		var b strings.Builder
		describeOutputs(&b, c.s)
		got := strings.Split(strings.Trim(b.String(), "\n"), "\n")
		if c.want == nil {
			c.want = []string{""}
		}
		if !slices.Equal(got, c.want) {
			t.Errorf("%+v is described as\n%s", c.s, b.String())
		}
	}
}
