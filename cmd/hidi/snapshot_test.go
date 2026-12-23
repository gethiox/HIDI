package main

import (
	"context"
	"encoding/json"
	"fmt"
	"math/rand"
	"slices"
	"sync"
	"testing"
	"testing/synctest"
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

// controlledDevice is a stillDevice that tells what it has.
type controlledDevice struct {
	stillDevice
	has []control.Input
}

func (d controlledDevice) Controls() []control.Input { return d.has }

// TestSnapshotStable: while nothing happens the snapshots are the same to
// the last letter, whatever is connected and held: devices of one model, of
// one place, and those that nothing tells apart. Whatever is listed in
// another order each time flickers in the window.
func TestSnapshotStable(t *testing.T) {
	profiles, err := config.Builtin()
	if err != nil {
		t.Fatal(err)
	}
	for seed := range int64(120) {
		synctest.Test(t, func(t *testing.T) {
			rnd := rand.New(rand.NewSource(seed))
			router := output.NewRouter(func() ([]output.Port, error) {
				return []output.Port{{ID: "20:0", Name: "Synth"}, {ID: "21:0", Name: "Sampler"}}, nil
			}, output.MatchPorts([]string{"s"}), nil)
			manager := instrument.NewManager(instrument.Options{
				Profiles: profiles,
				ByModel:  func(control.DeviceType) bool { return seed%3 == 0 },
				OpenEndpoint: func(name string) (output.Endpoint, error) {
					return router.Add(name[len(instrument.EndpointPrefix):], patientEndpoint{}), nil
				},
			})
			ctx, cancel := context.WithCancel(t.Context())
			devices, done := make(chan input.Device), make(chan struct{})
			go func() { defer close(done); manager.Run(ctx, devices) }()
			for range 1 + rnd.Intn(9) {
				d := controlledDevice{stillDevice: stillDevice{control.DeviceInfo{
					Name: []string{"A", "B"}[rnd.Intn(2)], Type: control.DeviceKeyboard, Location: []string{"x", "y"}[rnd.Intn(2)],
				}, make(chan control.Event, 64), new(sync.Once)}}
				for n := uint16(1); n < 120; n++ {
					d.has = append(d.has, control.Input{Code: control.Key(n)})
				}
				if rnd.Intn(3) == 0 {
					d.info.Type, d.has = control.DeviceGamepad, nil
					for n := uint16(0x130); n < 0x13c; n++ {
						d.has = append(d.has, control.Input{Code: control.Key(n)})
					}
					for n := range uint16(6) {
						d.has = append(d.has, control.Input{Code: control.Axis(n)})
					}
				}
				devices <- d
				for range rnd.Intn(8) {
					d.events <- control.Event{Code: d.has[rnd.Intn(len(d.has))].Code, Value: 1, Time: time.Now()}
				}
			}
			// Between two moments at which something counts.
			time.Sleep(5*time.Second + 33*time.Millisecond)
			look := func() string {
				text, err := json.Marshal(withDevices(snapshot(manager, router), manager, &seenDevices{}))
				if err != nil {
					t.Fatal(err)
				}
				return string(text)
			}
			first := look()
			for range 40 {
				got := look()
				if got == first {
					continue
				}
				at := 0
				for at < min(len(got), len(first)) && got[at] == first[at] {
					at++
				}
				near := func(s string) string { return s[max(0, at-60):min(len(s), at+60)] }
				t.Errorf("seed %d: two snapshots of the same:\n%s\n%s", seed, near(first), near(got))
				break
			}
			keys := map[string]bool{}
			for _, in := range snapshot(manager, router).Instruments {
				key := fmt.Sprint(in.Name, in.Type, in.Location, in.Twin)
				if in.MIDIName == "" || keys[key] || keys[in.MIDIName] {
					t.Errorf("seed %d: %s (%s) cannot be told from another", seed, in.Name, in.MIDIName)
				}
				keys[key], keys[in.MIDIName] = true, true
			}
			cancel()
			<-done
		})
	}
}
