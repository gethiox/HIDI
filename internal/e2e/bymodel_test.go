//go:build linux

package e2e

import (
	"context"
	"fmt"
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
)

// TestDevicesByModel runs HIDI with two keyboards of one model and two game
// controllers of one, with every choice of the kinds that are remembered by
// their model. What is chosen for one device counts for both of its model,
// in any port and after a restart, or for its port alone; and for no device
// of the other kind, though all four have one name.
func TestDevicesByModel(t *testing.T) {
	binary := os.Getenv("HIDI_E2E_BINARY")
	if binary == "" {
		t.Skip("HIDI_E2E_BINARY is not set")
	}
	const name = "Twin Device"
	letters := make([]uint16, 120)
	for i := range letters {
		letters[i] = uint16(i) + 1
	}
	devices := map[string]*uinput.Device{} // by the port they are in
	defer func() {
		for _, d := range devices {
			d.Close()
		}
	}()
	plug := func(kind, port string) {
		t.Helper()
		spec := uinput.Spec{Name: name, Phys: port + "/input0", Vendor: 0x1234, Product: 0x0e30, Version: 1, Keys: letters}
		if kind == "gamepad" {
			spec.Product, spec.Keys = 0x0e31, []uint16{0x130, 0x131, 0x133, 0x134}
			spec.Axes = map[uint16]uinput.Range{0: {Min: -100, Max: 100}, 1: {Min: -100, Max: 100}}
		}
		d, err := uinput.Create(spec)
		if err != nil {
			t.Fatalf("creating a %s: %v", kind, err)
		}
		devices[port] = d
	}
	unplug := func(port string) {
		devices[port].Close()
		delete(devices, port)
	}

	home := t.TempDir()
	socket := filepath.Join(home, "control.sock")
	client := ipc.NewClient(socket)
	ctx := context.Background()
	var log syncBuffer
	defer func() {
		if t.Failed() {
			t.Logf("the log of hidi run:\n%s", log.String())
		}
	}()
	start := func() (stop func()) {
		hidi := exec.Command(binary, "run", "-v", "--on", "--no-color", "--socket", socket)
		hidi.Env = append(os.Environ(), "HOME="+home, "XDG_CONFIG_HOME="+filepath.Join(home, "config"), "XDG_STATE_HOME="+filepath.Join(home, "state"))
		hidi.Stdout, hidi.Stderr = &log, &log
		if err := hidi.Start(); err != nil {
			t.Fatalf("starting %s: %v", binary, err)
		}
		stopped := false
		stop = func() {
			if !stopped {
				stopped = true
				hidi.Process.Signal(syscall.SIGINT)
				late := time.AfterFunc(20*time.Second, func() { hidi.Process.Kill() })
				hidi.Wait()
				late.Stop()
			}
		}
		t.Cleanup(stop)
		eventually(t, "HIDI to answer", func() bool { _, err := client.Status(ctx); return err == nil })
		return stop
	}
	// state is the devices as "kind port on", in order.
	twins := func() (list []ipc.Instrument) {
		s, err := client.Status(ctx)
		if err != nil {
			t.Fatal(err)
		}
		for _, in := range s.Instruments {
			if in.Name == name {
				list = append(list, in)
			}
		}
		return list
	}
	state := func() string {
		var out []string
		for _, in := range twins() {
			on := "on"
			if in.Off {
				on = "off"
			}
			out = append(out, in.Type+" "+in.Location+" "+on)
		}
		slices.Sort(out)
		return strings.Join(out, ", ")
	}
	want := func(when, expected string) {
		t.Helper()
		last := ""
		for deadline := time.Now().Add(15 * time.Second); time.Now().Before(deadline); time.Sleep(50 * time.Millisecond) {
			if last = state(); last == expected {
				return
			}
		}
		t.Errorf("%s: %s\nwant %s", when, last, expected)
	}
	toggle := func(port string) {
		t.Helper()
		for _, in := range twins() {
			if in.Location == port {
				if _, err := client.ToggleDevice(ctx, in.ID); err != nil {
					t.Fatal(err)
				}
				return
			}
		}
		t.Fatalf("no device in %s", port)
	}
	byModel := func(kinds string) {
		t.Helper()
		text, err := client.Settings(ctx)
		if err != nil {
			t.Fatal(err)
		}
		lines := strings.Split(text, "\n")
		at := slices.IndexFunc(lines, func(l string) bool { return strings.HasPrefix(l, "by_model = ") })
		if at < 0 {
			t.Fatalf("no by_model in the settings:\n%s", text)
		}
		lines[at] = "by_model = [" + kinds + "]"
		if err := client.TrySettings(ctx, strings.Join(lines, "\n")); err != nil {
			t.Fatal(err)
		}
	}

	stop := start()
	for i := range 2 {
		plug("keyboard", fmt.Sprintf("kb%d", i+1))
		plug("gamepad", fmt.Sprintf("pad%d", i+1))
	}
	want("at first", "gamepad pad1 on, gamepad pad2 on, keyboard kb1 on, keyboard kb2 on")

	byModel(`"keyboard", "gamepad"`)
	toggle("kb1")
	want("a keyboard off by model", "gamepad pad1 on, gamepad pad2 on, keyboard kb1 off, keyboard kb2 off")
	toggle("pad2")
	want("a game controller off by model", "gamepad pad1 off, gamepad pad2 off, keyboard kb1 off, keyboard kb2 off")
	toggle("kb2")
	want("the keyboards on by the other one", "gamepad pad1 off, gamepad pad2 off, keyboard kb1 on, keyboard kb2 on")
	unplug("pad1")
	plug("gamepad", "pad3")
	want("a game controller in another port", "gamepad pad2 off, gamepad pad3 off, keyboard kb1 on, keyboard kb2 on")

	byModel(`"keyboard"`)
	want("game controllers by port", "gamepad pad2 on, gamepad pad3 on, keyboard kb1 on, keyboard kb2 on")
	toggle("pad3")
	toggle("kb1")
	want("one of each off, keyboards by model", "gamepad pad2 on, gamepad pad3 off, keyboard kb1 off, keyboard kb2 off")
	byModel(`"gamepad"`)
	want("game controllers by model", "gamepad pad2 off, gamepad pad3 off, keyboard kb1 on, keyboard kb2 on")
	byModel(``)
	want("all by port", "gamepad pad2 on, gamepad pad3 off, keyboard kb1 on, keyboard kb2 on")

	// Both by model from the start, with the settings saved.
	byModel(`"keyboard", "gamepad"`)
	want("both by model again", "gamepad pad2 off, gamepad pad3 off, keyboard kb1 off, keyboard kb2 off")
	text, err := client.Settings(ctx)
	if err != nil {
		t.Fatal(err)
	}
	stop()
	if err := os.WriteFile(filepath.Join(home, "config", "HIDI", "settings.toml"), []byte(text), 0o644); err != nil {
		t.Fatal(err)
	}
	unplug("kb1")
	plug("keyboard", "kb3")
	stop = start()
	want("after a restart", "gamepad pad2 off, gamepad pad3 off, keyboard kb2 off, keyboard kb3 off")
	toggle("kb3")
	want("on again after a restart", "gamepad pad2 off, gamepad pad3 off, keyboard kb2 on, keyboard kb3 on")

	// A note of either keyboard plays, and the two are told apart.
	names := map[string]bool{}
	for _, in := range twins() {
		names[in.MIDIName] = true
	}
	if len(names) != 4 {
		t.Errorf("the MIDI devices are %v, want four", names)
	}
	stop()
}
