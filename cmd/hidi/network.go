package main

import (
	"context"
	"log/slog"
	"os"
	"sync"
	"sync/atomic"
	"time"

	"github.com/gethiox/HIDI/internal/ipc"
	"github.com/gethiox/HIDI/internal/mdns"
	"github.com/gethiox/HIDI/internal/output/rtpmidi"
	"github.com/gethiox/HIDI/internal/settings"
)

// network is where the instruments send besides, or in place of, their own
// MIDI devices.
type network struct {
	session *rtpmidi.Session
	name    string
	// local says that the instruments have MIDI devices of their own.
	local atomic.Bool
}

// newNetwork returns the network side as the settings have it.
func newNetwork(s settings.Settings, log *slog.Logger, changed func()) *network {
	host, _ := os.Hostname()
	// Several machines of one user may run HIDI, so the name tells them
	// apart. The host of the announcement is not the machine's own name:
	// another program answers for that.
	label := mdns.HostLabel(host)
	name, alias := "HIDI", "hidi"
	if label != "" {
		name, alias = "HIDI "+label, "hidi-"+label
	}
	n := &network{name: name}
	n.local.Store(s.Output.LocalMIDI)
	n.session = rtpmidi.New(rtpmidi.Options{
		Name: name,
		Announce: func(ctx context.Context, port int) {
			mdns.Announce(ctx, mdns.Service{Name: name, Type: "_apple-midi._udp", Host: alias, Port: port}, log)
		},
		Changed: changed,
		Logger:  log,
	})
	n.session.Set(networkOf(s))
	warnSilent(s, log)
	return n
}

// warnSilent says so where the settings leave the instruments nowhere to send.
func warnSilent(s settings.Settings, log *slog.Logger) {
	if !s.Output.LocalMIDI && !s.Output.NetworkMIDI {
		log.Warn("no MIDI output enabled; set local_midi or network_midi to true")
	}
}

// networkOf is what the settings say about the network.
func networkOf(s settings.Settings) rtpmidi.Config {
	return rtpmidi.Config{Enabled: s.Output.NetworkMIDI, Connect: s.Output.NetworkConnect}
}

// start begins the session. It goes on until the returned function is called,
// which is to be after the instruments sent their last.
func (n *network) start() (end func()) {
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		defer close(done)
		n.session.Run(ctx)
	}()
	return sync.OnceFunc(func() {
		cancel()
		select {
		case <-done:
		case <-time.After(time.Second):
		}
	})
}

// describe adds the network to a snapshot.
func (n *network) describe(s *ipc.Snapshot) {
	s.NoLocalMIDI = !n.local.Load()
	now := n.session.Status()
	if !now.Enabled {
		return
	}
	s.Network = &ipc.Network{Name: n.name, Port: now.Port, Problem: now.Problem, Missing: now.Missing, Receivers: []ipc.Receiver{}}
	for _, p := range now.Peers {
		s.Network.Receivers = append(s.Network.Receivers, ipc.Receiver{Name: p.Name, Address: p.Address, DelayMS: float64(p.Delay.Microseconds()) / 1000})
	}
}
