//go:build linux

package e2e

import (
	"context"
	"fmt"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/gethiox/HIDI/internal/input/evdev/uinput"
	"github.com/gethiox/HIDI/internal/ipc"
	"github.com/gethiox/HIDI/internal/output"
	"github.com/gethiox/HIDI/internal/output/alsaseq"
)

// TestRawPortsAcrossRestarts starts HIDI over and over with the same
// keyboards, more of them than there are raw MIDI ports, connected in
// another order every time: each has the port it had. Then a port is
// chosen, and what is played comes out of the raw MIDI device.
func TestRawPortsAcrossRestarts(t *testing.T) {
	binary := os.Getenv("HIDI_E2E_BINARY")
	if binary == "" {
		t.Skip("HIDI_E2E_BINARY is not set")
	}
	destinations, err := alsaseq.Ports()
	if err != nil {
		t.Fatal(err)
	}
	ports := 0
	for _, p := range destinations {
		if output.IsRawBridge(p) {
			ports++
		}
	}
	if ports < 2 {
		if os.Getenv("HIDI_REQUIRE_VIRMIDI") != "" {
			t.Fatalf("%d raw MIDI ports; the test needs two", ports)
		}
		t.Skipf("%d raw MIDI ports; load snd-virmidi", ports)
	}

	keys := make([]uint16, 120)
	for i := range keys {
		keys[i] = uint16(i) + 1
	}
	names := make([]string, ports+2)
	for i := range names {
		names[i] = fmt.Sprintf("Raw Keyboard %c", 'A'+i)
	}
	boards := map[string]*uinput.Device{}
	unplug := func() {
		for name, d := range boards {
			d.Close()
			delete(boards, name)
		}
	}
	defer unplug()
	plug := func(name string) {
		d, err := uinput.Create(uinput.Spec{Name: name, Phys: "hidi-" + strings.ReplaceAll(name, " ", "-") + "/input0",
			Vendor: 0x1234, Product: 0x0e2f, Version: 1, Keys: keys})
		if err != nil {
			t.Fatalf("creating the keyboard: %v", err)
		}
		boards[name] = d
	}

	home := t.TempDir()
	socket := filepath.Join(home, "control.sock")
	client := ipc.NewClient(socket)
	start := func() (stop func()) {
		var log syncBuffer
		hidi := exec.Command(binary, "run", "-v", "--on", "--no-color", "--raw-midi", "--socket", socket)
		hidi.Env = append(os.Environ(), "HOME="+home, "XDG_CONFIG_HOME="+filepath.Join(home, "config"), "XDG_STATE_HOME="+filepath.Join(home, "state"))
		hidi.Stdout, hidi.Stderr = &log, &log
		if err := hidi.Start(); err != nil {
			t.Fatalf("starting %s: %v", binary, err)
		}
		stopped := false
		stop = func() {
			if stopped {
				return
			}
			stopped = true
			hidi.Process.Signal(syscall.SIGINT)
			late := time.AfterFunc(20*time.Second, func() { hidi.Process.Kill() })
			hidi.Wait()
			late.Stop()
			if t.Failed() {
				t.Logf("the log of hidi run:\n%s", log.String())
			}
		}
		t.Cleanup(stop)
		eventually(t, "HIDI to answer", func() bool { _, err := client.Status(context.Background()); return err == nil })
		return stop
	}
	// The machine's own keyboard is an instrument too.
	instruments := func() map[string]ipc.Instrument {
		s, err := client.Status(context.Background())
		if err != nil {
			t.Fatal(err)
		}
		out := map[string]ipc.Instrument{}
		for _, in := range s.Instruments {
			out[in.Name] = in
		}
		return out
	}
	// settled waits for all keyboards and until every port was given out
	// for a while, and returns which one each has.
	settled := func() string {
		has := func() (string, int) {
			var out []string
			given := 0
			all := instruments()
			for _, name := range slices.Sorted(maps.Keys(all)) {
				raw := all[name].RawMIDI
				if raw != "" {
					given++
				}
				out = append(out, fmt.Sprintf("%s=%q", name, raw))
			}
			return strings.Join(out, " "), given
		}
		eventually(t, "every keyboard and every port", func() bool {
			_, given := has()
			all := instruments()
			for _, name := range names {
				if _, there := all[name]; !there {
					return false
				}
			}
			return given == ports
		})
		last, _ := has()
		for since := time.Now(); time.Since(since) < 3*time.Second; time.Sleep(100 * time.Millisecond) {
			if now, _ := has(); now != last {
				last, since = now, time.Now()
			}
		}
		return last
	}

	first := ""
	for run := range 5 {
		stop := start()
		for i := range names {
			// Another one first every time, and back to front every other.
			at := (run + i) % len(names)
			if run%2 == 1 {
				at = len(names) - 1 - at
			}
			plug(names[at])
			time.Sleep(150 * time.Millisecond)
		}
		got := settled()
		t.Logf("start %d: %s", run, got)
		if first == "" {
			first = got
		} else if got != first {
			t.Errorf("start %d: %s, the first time %s", run, got, first)
		}
		stop()
		unplug()
	}
	if t.Failed() {
		return
	}

	// The last keyboard, which has none, is given the first port by hand.
	name := names[len(names)-1]
	stop := start()
	for _, n := range names {
		plug(n)
	}
	settled()
	in := instruments()[name]
	if err := client.SetRawPort(context.Background(), in.ID, 1); err != nil {
		t.Fatal(err)
	}
	chosen := settled()
	raw := instruments()[name].RawMIDI
	if raw == "" {
		t.Fatalf("%s has no port after one was chosen: %s", name, chosen)
	}
	for _, other := range instruments() {
		if other.Name != name && other.RawMIDI == raw {
			t.Errorf("%s still has %s too", other.Name, raw)
		}
	}
	var card, device int
	if _, err := fmt.Sscanf(raw, "Virtual Raw MIDI %d-%d", &card, &device); err != nil {
		t.Fatalf("the port is called %q: %v", raw, err)
	}
	reader, err := os.Open(fmt.Sprintf("/dev/snd/midiC%dD%d", card, device))
	if err != nil {
		t.Fatal(err)
	}
	defer reader.Close()
	read := make(chan []byte, 1)
	go func() {
		buf := make([]byte, 16)
		n, _ := reader.Read(buf)
		read <- buf[:n]
	}()
	if err := boards[name].Key(keyZ, true); err != nil {
		t.Fatal(err)
	}
	select {
	case got := <-read:
		if len(got) < 3 || got[0] != 0x90 || got[2] != 64 {
			t.Errorf("read % x from the raw device, want a note", got)
		}
	case <-time.After(10 * time.Second):
		t.Error("nothing came out of the raw MIDI device")
	}
	boards[name].Key(keyZ, false)
	stop()
	unplug()

	// The choice is kept.
	stop = start()
	for i := len(names) - 1; i >= 0; i-- {
		plug(names[i])
	}
	if got := settled(); got != chosen {
		t.Errorf("after the choice and a restart: %s, want %s", got, chosen)
	}
	stop()
}
