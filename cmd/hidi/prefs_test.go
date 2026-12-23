package main

import (
	"log/slog"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/gethiox/HIDI/internal/instrument"
	"github.com/gethiox/HIDI/internal/output"
)

// What is chosen for single devices is kept in a file and read back as
// it was; a file that is broken or missing leaves every device as HIDI
// comes.
func TestPrefsFile(t *testing.T) {
	log := slog.New(slog.DiscardHandler)
	path := filepath.Join(t.TempDir(), "state", "devices.json")
	if got := loadPrefs(path, log); len(got) != 0 {
		t.Errorf("no file: %v", got)
	}
	prefs := map[string]instrument.Prefs{
		instrument.DeviceKey("Keychron K2", "keyboard", "usb-1/input0"): {Off: true},
		instrument.DeviceKey("Pad \"odd\"\tname", "gamepad", ""):        {Off: true},
	}
	w := &prefsWriter{path: path, log: log}
	w.save(map[string]instrument.Prefs{})
	w.save(prefs)
	w.wait()
	if got := loadPrefs(path, log); !maps.Equal(got, prefs) {
		t.Errorf("read back: %v, want %v", got, prefs)
	}
	if err := os.WriteFile(path, []byte("not json"), 0o644); err != nil {
		t.Fatal(err)
	}
	if got := loadPrefs(path, log); len(got) != 0 {
		t.Errorf("a broken file: %v", got)
	}
	var none *prefsWriter
	none.save(prefs) // no file to keep them in
	(&prefsWriter{}).save(prefs)
}

// Which raw MIDI port each device had is kept in a file and read back; no
// file is nothing remembered, and a broken one is forgotten.
func TestRawPortsFile(t *testing.T) {
	path := filepath.Join(t.TempDir(), "rawmidi.json")
	if got := loadRawPorts(path, slog.New(slog.DiscardHandler)); got != nil {
		t.Errorf("without a file: %v", got)
	}
	want := []output.RawMemory{
		{RawDevice: output.RawDevice{Name: "HP, Inc HyperX Alloy Elite 2", Type: "keyboard", Location: "usb-1/input0"}, Port: 2},
		{RawDevice: output.RawDevice{Name: "rp2350 gamepad", Type: "gamepad"}, Port: 6, Lent: true},
	}
	saveRawPorts(path, []output.RawMemory{want[1], want[0]}, slog.New(slog.DiscardHandler))
	if got := loadRawPorts(path, slog.New(slog.DiscardHandler)); !slices.Equal(got, want) {
		t.Errorf("read back %v, want %v", got, want)
	}
	os.WriteFile(path, []byte("{"), 0o600)
	if got := loadRawPorts(path, slog.New(slog.DiscardHandler)); got != nil {
		t.Errorf("a broken file: %v", got)
	}
	// As HIDI 2.1.0 wrote it: names, and places counted from 0.
	os.WriteFile(path, []byte(`{"rp2350 gamepad": 6, "HyperX": 0}`), 0o600)
	want = []output.RawMemory{{RawDevice: output.RawDevice{Name: "HyperX"}, Port: 1}, {RawDevice: output.RawDevice{Name: "rp2350 gamepad"}, Port: 7}}
	if got := loadRawPorts(path, slog.New(slog.DiscardHandler)); !slices.Equal(got, want) {
		t.Errorf("the file of 2.1.0: %v, want %v", got, want)
	}
}
