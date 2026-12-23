package main

import (
	"context"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/gethiox/HIDI/internal/config"
	"github.com/gethiox/HIDI/internal/control"
	"github.com/gethiox/HIDI/internal/input"
	"github.com/gethiox/HIDI/internal/instrument"
	"github.com/gethiox/HIDI/internal/midi"
	"github.com/gethiox/HIDI/internal/output"
)

// stillDevice is a device nobody touches.
type stillDevice struct {
	info   control.DeviceInfo
	events chan control.Event
	once   *sync.Once
}

func (d stillDevice) Info() control.DeviceInfo     { return d.info }
func (d stillDevice) Events() <-chan control.Event { return d.events }
func (d stillDevice) Err() error                   { return nil }
func (d stillDevice) Grab() error                  { return nil }
func (d stillDevice) Release() error               { return nil }
func (d stillDevice) Close() error {
	d.once.Do(func() { close(d.events) })
	return nil
}

// patientEndpoint is a MIDI device that can be connected to any port.
type patientEndpoint struct{}

func (patientEndpoint) Send([]midi.Message) error    { return nil }
func (patientEndpoint) Close() error                 { return nil }
func (patientEndpoint) Connect(string) (bool, error) { return true, nil }

// TestSnapshotOrder: devices that nothing tells apart keep their places,
// and so their raw MIDI ports, from one snapshot to the next. The window
// draws many a second, and the names of the ports jumped between the cards
// where the order was another each time.
func TestSnapshotOrder(t *testing.T) {
	profiles, err := config.Builtin()
	if err != nil {
		t.Fatal(err)
	}
	const alike = 4
	router := output.NewRouter(func() ([]output.Port, error) {
		return []output.Port{
			{ID: "20:0", Name: "Virtual Raw MIDI 2-0: VirMIDI 2-0"}, {ID: "21:0", Name: "Virtual Raw MIDI 2-1: VirMIDI 2-1"},
			{ID: "22:0", Name: "Virtual Raw MIDI 2-2: VirMIDI 2-2"}, {ID: "23:0", Name: "Virtual Raw MIDI 2-3: VirMIDI 2-3"},
		}, nil
	}, output.MatchPorts(nil), nil)
	manager := instrument.NewManager(instrument.Options{Profiles: profiles, OpenEndpoint: func(name string) (output.Endpoint, error) {
		return router.Add(name[len(instrument.EndpointPrefix):], patientEndpoint{}), nil
	}})
	router.FollowRaw(manager.RawWishes, nil)
	router.SetRawMode(output.RawAutomatic)

	ctx, cancel := context.WithCancel(context.Background())
	devices, done := make(chan input.Device), make(chan struct{})
	go func() { defer close(done); manager.Run(ctx, devices) }()
	for range alike {
		// The same model over Bluetooth: the place is the adapter's.
		devices <- stillDevice{control.DeviceInfo{Name: "Keyboard", Type: control.DeviceKeyboard, Location: "aa:bb:cc:dd:ee:ff"}, make(chan control.Event), new(sync.Once)}
	}
	defer func() { cancel(); <-done }()

	ports := func() (out []string) {
		for _, in := range snapshot(manager, router).Instruments {
			if in.RawMIDI != "" {
				out = append(out, in.RawMIDI)
			}
		}
		return out
	}
	for end := time.Now().Add(20 * time.Second); len(ports()) < alike; time.Sleep(50 * time.Millisecond) {
		if time.Now().After(end) {
			t.Fatalf("the devices have the ports %q", ports())
		}
		router.Sync()
	}
	first := ports()
	for range 200 {
		if got := ports(); !slices.Equal(got, first) {
			t.Fatalf("the cards show the ports %q, before that %q", got, first)
		}
	}
}
