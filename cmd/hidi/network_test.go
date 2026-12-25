package main

import (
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
	n := newNetwork(s, log, func() {})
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
	live.try(settings.Default())
	now = ipc.Snapshot{}
	n.describe(&now)
	if now.NoLocalMIDI || now.Network != nil {
		t.Errorf("turned off: %+v", now)
	}
}

func TestDescribeOutputs(t *testing.T) {
	for _, c := range []struct {
		s    ipc.Snapshot
		want []string
	}{
		{ipc.Snapshot{}, nil},
		{ipc.Snapshot{NoLocalMIDI: true}, []string{"Local MIDI devices are disabled"}},
		{ipc.Snapshot{Network: &ipc.Network{Name: "HIDI pi", Problem: "address already in use"}}, []string{"Network MIDI is unavailable: address already in use"}},
		{ipc.Snapshot{Network: &ipc.Network{Name: "HIDI pi", Port: 5004}}, []string{`Network MIDI "HIDI pi", port 5004`, "  no receivers connected"}},
		{ipc.Snapshot{Network: &ipc.Network{Name: "HIDI pi", Port: 5004, Missing: []string{"mac.local"},
			Receivers: []ipc.Receiver{{Name: "iPad", Address: "10.0.0.5:5004", DelayMS: 2.25}, {Name: "Mac", Address: "10.0.0.6:5004"}}}},
			[]string{`Network MIDI "HIDI pi", port 5004`, "  connected: iPad (10.0.0.5:5004), 2.2 ms", "  connected: Mac (10.0.0.6:5004)", "  unavailable: mac.local"}},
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
