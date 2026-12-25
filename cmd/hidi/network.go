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
	"github.com/gethiox/HIDI/internal/output/blemidi"
	"github.com/gethiox/HIDI/internal/output/rtpmidi"
	"github.com/gethiox/HIDI/internal/settings"
)

// network is where the instruments send besides, or in place of, their own
// MIDI devices: over the network and over Bluetooth.
type network struct {
	session   *rtpmidi.Session
	bluetooth *blemidi.Session
	name      string // what others see on both
	// local says that the instruments have MIDI devices of their own, and
	// midi2 that these send MIDI 2.0.
	local, midi2 atomic.Bool
	// midi2Problem is why they do not, though the settings ask for it.
	midi2Problem atomic.Pointer[string]
	log          *slog.Logger
}

// newNetwork returns the network side as the settings have it.
func newNetwork(s settings.Settings, log, bluetoothLog *slog.Logger, changed func()) *network {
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
	n.bluetooth = blemidi.New(blemidi.Options{Name: name, Changed: changed, Logger: bluetoothLog})
	n.bluetooth.Set(s.Output.BluetoothMIDI)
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
	if !s.Output.LocalMIDI && !s.Output.NetworkMIDI && !s.Output.BluetoothMIDI {
		log.Warn("no MIDI output enabled; set local_midi, network_midi or bluetooth_midi to true")
	}
}

// networkOf is what the settings say about the network.
func networkOf(s settings.Settings) rtpmidi.Config {
	return rtpmidi.Config{Enabled: s.Output.NetworkMIDI, Connect: s.Output.NetworkConnect}
}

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

// describe adds the network and Bluetooth to a snapshot.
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
	now := n.session.Status()
	if !now.Enabled {
		return
	}
	s.Network = &ipc.Network{Name: n.name, Port: now.Port, Problem: now.Problem, Missing: now.Missing, Receivers: []ipc.Receiver{}}
	for _, p := range now.Peers {
		s.Network.Receivers = append(s.Network.Receivers, ipc.Receiver{Name: p.Name, Address: p.Address, DelayMS: float64(p.Delay.Microseconds()) / 1000})
	}
}
