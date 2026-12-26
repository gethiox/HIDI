package main

import (
	"context"
	"errors"
	"log/slog"
	"os"
	"sync"
	"sync/atomic"
	"time"

	"github.com/gethiox/HIDI/internal/backend"
	"github.com/gethiox/HIDI/internal/ipc"
	"github.com/gethiox/HIDI/internal/mdns"
	"github.com/gethiox/HIDI/internal/output"
	"github.com/gethiox/HIDI/internal/output/blemidi"
	"github.com/gethiox/HIDI/internal/output/rtpmidi"
	"github.com/gethiox/HIDI/internal/output/serialmidi"
	"github.com/gethiox/HIDI/internal/settings"
)

// network is where the instruments send besides, or in place of, their own
// MIDI devices: over the network, over Bluetooth and over a serial port.
type network struct {
	session   *rtpmidi.Session
	bluetooth *blemidi.Session
	serial    *serialmidi.Session
	name      string // what others see on both
	// local says that the instruments have MIDI devices of their own, and
	// midi2 that these send MIDI 2.0.
	local, midi2 atomic.Bool
	// midi2Problem is why they do not, though the settings ask for it.
	midi2Problem atomic.Pointer[string]
	log          *slog.Logger
}

// newNetwork returns the network side as the settings have it. logger gives
// each part a log by its name.
func newNetwork(s settings.Settings, logger func(string) *slog.Logger, changed func()) *network {
	log := logger("network")
	host, _ := os.Hostname()
	// Several machines of one user may run HIDI, so the name tells them
	// apart. The host of the announcement is not the machine's own name:
	// another program answers for that.
	label := mdns.HostLabel(host)
	name, alias := "HIDI", "hidi"
	if label != "" {
		name, alias = "HIDI "+label, "hidi-"+label
	}
	n := &network{name: name, log: log}
	n.local.Store(s.Output.LocalMIDI)
	n.setMIDI2(s.Output.MIDI2)
	n.session = rtpmidi.New(rtpmidi.Options{
		Name: name,
		Announce: func(ctx context.Context, port int) {
			mdns.Announce(ctx, mdns.Service{Name: name, Type: "_apple-midi._udp", Host: alias, Port: port}, log)
		},
		Changed: changed,
		Logger:  log,
	})
	n.session.Set(networkOf(s))
	n.bluetooth = blemidi.New(blemidi.Options{Name: name, Changed: changed, Logger: logger("bluetooth")})
	n.bluetooth.Set(s.Output.BluetoothMIDI)
	n.serial = serialmidi.New(serialmidi.Options{Changed: changed, Logger: logger("serial")})
	n.serial.Set(serialOf(s))
	warnSilent(s, log)
	return n
}

// checkMIDI2 is a variable for the tests, which run where there is no MIDI.
var checkMIDI2 = backend.CheckMIDI2

// setMIDI2 has the MIDI devices opened from now on send MIDI 2.0, or not, and
// reports whether that is a change. Where the system cannot, they go on with
// MIDI 1.0 and that is logged.
func (n *network) setMIDI2(on bool) (changed bool) {
	n.midi2Problem.Store(nil)
	if on {
		if err := checkMIDI2(); err != nil {
			n.log.Warn("MIDI 2.0 unavailable; using MIDI 1.0", "error", err)
			problem := err.Error()
			n.midi2Problem.Store(&problem)
			on = false
		}
	}
	return n.midi2.Swap(on) != on
}

// warnSilent says so where the settings leave the instruments nowhere to send.
func warnSilent(s settings.Settings, log *slog.Logger) {
	if !s.Output.LocalMIDI && !s.Output.NetworkMIDI && !s.Output.BluetoothMIDI && !s.Output.SerialMIDI {
		log.Warn("no MIDI output enabled; set local_midi, network_midi, bluetooth_midi or serial_midi to true")
	}
}

// networkOf is what the settings say about the network.
func networkOf(s settings.Settings) rtpmidi.Config {
	return rtpmidi.Config{Enabled: s.Output.NetworkMIDI, Connect: s.Output.NetworkConnect}
}

// serialOf is what the settings say about the serial port.
func serialOf(s settings.Settings) serialmidi.Config {
	return serialmidi.Config{Enabled: s.Output.SerialMIDI, Port: s.Output.SerialPort, Baud: s.Output.SerialBaud, MIDI2: s.Output.SerialMIDI2}
}

// with returns the endpoint of an instrument that sends to e, its own MIDI
// device, if it has one, and to whatever all share. fine says that e carries
// MIDI 2.0.
func (n *network) with(e output.Endpoint, fine bool) output.Endpoint {
	return output.WithBuses(e, fine, n.session, n.bluetooth, n.serial)
}

// fine reports whether anything carries MIDI 2.0, for which the instruments
// send smaller changes.
func (n *network) fine() bool { return n.local.Load() && n.midi2.Load() || n.serial.Fine() }

// start begins the sessions. They go on until the returned function is called,
// which is to be after the instruments sent their last.
func (n *network) start() (end func()) {
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		defer close(done)
		var sessions sync.WaitGroup
		sessions.Go(func() { n.session.Run(ctx) })
		sessions.Go(func() { n.bluetooth.Run(ctx) })
		sessions.Go(func() { n.serial.Run(ctx) })
		sessions.Wait()
	}()
	return sync.OnceFunc(func() {
		cancel()
		select {
		case <-done:
		case <-time.After(time.Second):
		}
	})
}

// pair lets a new Bluetooth device be paired for a while.
func (n *network) pair() error {
	if !n.bluetooth.Pair() {
		return errors.New("pairing unavailable; Bluetooth MIDI is disabled (enable it in the settings or set bluetooth_midi to true)")
	}
	return nil
}

// describe adds the network, Bluetooth and the serial port to a snapshot.
func (n *network) describe(s *ipc.Snapshot) {
	s.NoLocalMIDI = !n.local.Load()
	if !s.NoLocalMIDI {
		s.MIDI2 = n.midi2.Load()
		if problem := n.midi2Problem.Load(); problem != nil {
			s.MIDI2Problem = *problem
		}
	}
	if now := n.bluetooth.Status(); now.Enabled {
		s.Bluetooth = &ipc.Bluetooth{Name: n.name, Ready: now.Ready, Problem: now.Problem, Pairing: !now.Pairing.IsZero(), Receivers: append([]string{}, now.Receivers...)}
	}
	if now := n.serial.Status(); now.Enabled {
		s.Serial = &ipc.Serial{Port: now.Port, Baud: now.Speed(), MIDI2: now.MIDI2, Ready: now.Ready, Problem: now.Problem}
	}
	now := n.session.Status()
	if !now.Enabled {
		return
	}
	s.Network = &ipc.Network{Name: n.name, Port: now.Port, Problem: now.Problem, Missing: now.Missing, Receivers: []ipc.Receiver{}}
	for _, p := range now.Peers {
		s.Network.Receivers = append(s.Network.Receivers, ipc.Receiver{Name: p.Name, Address: p.Address, DelayMS: float64(p.Delay.Microseconds()) / 1000})
	}
}
