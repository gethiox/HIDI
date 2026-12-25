//go:build linux

package e2e

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/gethiox/HIDI/internal/output/alsaseq"
)

// TestMIDI2 has the settings turn MIDI 2.0 on and off while HIDI runs. The
// MIDI device changes with them, and a program that knows only MIDI 1.0 hears
// both.
func TestMIDI2(t *testing.T) {
	binary := binaryOf(t)
	const name = "Fine Keyboard"
	kbd := newKeyboard(t, name, 0x0e40)
	root := filepath.Join(t.TempDir(), "HIDI")
	if err := os.MkdirAll(root, 0o755); err != nil {
		t.Fatal(err)
	}
	set := func(value string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(root, "settings.toml"), []byte("schema = 1\n[output]\nmidi_2 = "+value+"\n"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	set("false")

	ctx, cancel := context.WithTimeout(t.Context(), time.Minute)
	defer cancel()
	var log syncBuffer
	hidi := exec.CommandContext(ctx, binary, "run", "-v", "--on", "--no-color", "--config", root, "--socket", filepath.Join(t.TempDir(), "s"))
	hidi.Stdout, hidi.Stderr = &log, &log
	hidi.Cancel = func() error { return hidi.Process.Signal(os.Interrupt) }
	hidi.WaitDelay = 10 * time.Second
	if err := hidi.Start(); err != nil {
		t.Fatal(err)
	}
	defer func() {
		cancel()
		hidi.Wait()
		if t.Failed() {
			t.Logf("the log of hidi run:\n%s", log.String())
		}
	}()

	for _, round := range []struct{ value, kind string }{{"false", "Legacy"}, {"true", "UMP MIDI2"}, {"false", "Legacy"}} {
		set(round.value)
		// "Client 128 : "HIDI Fine Keyboard" [User UMP MIDI2]"
		eventually(t, "the MIDI device, "+round.kind, func() bool {
			clients, err := os.ReadFile("/proc/asound/seq/clients")
			if err != nil {
				t.Fatal(err)
			}
			return strings.Contains(string(clients), "\"HIDI "+name+"\" [User "+round.kind+"]")
		})
		in, err := alsaseq.OpenInput("HIDI e2e receiver")
		if err != nil {
			t.Fatal(err)
		}
		source, _ := findSource(t, "HIDI "+name)
		if _, err := in.Connect(source); err != nil {
			t.Fatal(err)
		}
		time.Sleep(200 * time.Millisecond) // for the instrument to be on again
		var got []string
		for _, down := range []bool{true, false} {
			if err := kbd.Key(keyZ, down); err != nil {
				t.Fatal(err)
			}
		}
		for len(got) < 2 {
			msgs, err := in.Read(nil)
			if err != nil {
				t.Fatal(err)
			}
			for _, m := range msgs {
				got = append(got, m.String())
			}
		}
		if text := strings.Join(got, ", "); text != "NoteOn ch=1 note=C0 velocity=64, NoteOff ch=1 note=C0 velocity=0" {
			t.Errorf("%s: received %s", round.kind, text)
		}
		in.Close()
	}
	if strings.Contains(log.String(), "MIDI 2.0 unavailable") {
		t.Error("HIDI says that there is no MIDI 2.0")
	}
}
