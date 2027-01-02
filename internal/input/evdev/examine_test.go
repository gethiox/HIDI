//go:build linux

package evdev

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/gethiox/HIDI/internal/control"
	"github.com/gethiox/HIDI/internal/input"
)

// A node that cannot be opened is described by what the kernel tells of it
// elsewhere.
func TestExamineUnopened(t *testing.T) {
	dir, sys := t.TempDir(), t.TempDir()
	for file, text := range map[string]string{
		filepath.Join(dir, "event7"):                            "", // no device at all
		filepath.Join(dir, "mouse0"):                            "", // no event node
		filepath.Join(sys, "event7", "device", "name"):          "Some Keyboard\n",
		filepath.Join(sys, "event7", "device", "id", "bustype"): "0005\n",
		filepath.Join(sys, "event7", "device", "id", "vendor"):  "054c\n",
		filepath.Join(sys, "event7", "device", "id", "product"): "09cc\n",
		filepath.Join(sys, "event7", "device", "id", "version"): "8111\n",
	} {
		if err := os.MkdirAll(filepath.Dir(file), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(file, []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	got, err := examine(dir, t.TempDir(), sys)
	if err != nil || len(got) != 1 {
		t.Fatalf("%d devices, %v", len(got), err)
	}
	if d := got[0]; d.Err == nil || d.Name != "Some Keyboard" || d.Connection != "Bluetooth" ||
		d.Hardware != (control.HardwareID{Bus: 5, Vendor: 0x054c, Product: 0x09cc, Version: 0x8111}) || d.Interfaces[0].Node != "event7" {
		t.Errorf("described as %+v", d)
	}
	if _, err := examine(filepath.Join(dir, "none"), "", sys); err == nil {
		t.Error("no error without the directory")
	}
}

// Every real device the tests know gets a reason for what it is taken for.
func TestJudgeSaysWhy(t *testing.T) {
	for _, file := range []string{"sdl.txt", "libinput.txt"} {
		for _, d := range readRealDevices(t, file) {
			if typ, why := judge(d.info); why == "" {
				t.Errorf("%s is %v without a reason", d.name, typ)
			}
		}
	}
}

func TestUdevKinds(t *testing.T) {
	const data = "I:123\nE:ID_INPUT=1\nE:ID_INPUT_JOYSTICK=\nE:ID_SERIAL=secret\nE:ID_PATH=pci-0000\n"
	if got := udevKinds(data); got != "ID_INPUT=1, ID_INPUT_JOYSTICK=" {
		t.Errorf("%q", got)
	}
	if got := udevKinds(""); got != "no data" {
		t.Errorf("%q", got)
	}
}

// Devices are described as HIDI would take them, also while HIDI holds one.
func TestExamine(t *testing.T) {
	keys := make([]uint16, 100)
	for i := range keys {
		keys[i] = uint16(i + 1)
	}
	keyboard := createVirtualDevice(t, virtualSpec{name: "Examined Keyboard", phys: "examined-1/input0", keys: keys})
	createVirtualDevice(t, virtualSpec{name: "Examined Pad", phys: "examined-2/input0", bus: busUSB,
		keys: []uint16{0x130, 0x131}, axes: map[uint16]axisRange{0: {0, 255}, 1: {-10, 10}}})
	createVirtualDevice(t, virtualSpec{name: "Examined Mouse", phys: "examined-3/input0", keys: []uint16{btnLeft}, rels: []uint16{relX, relY}})
	createVirtualDevice(t, virtualSpec{name: "Examined Passing", phys: PassPhys, keys: keys})
	held, err := Open(keyboard.path)
	if err != nil {
		t.Fatal(err)
	}
	defer held.Close()
	if err := held.Grab(); err != nil {
		t.Fatal(err)
	}

	devices, err := Examine()
	if err != nil {
		t.Fatal(err)
	}
	find := func(name string) input.Examined {
		t.Helper()
		i := slices.IndexFunc(devices, func(d input.Examined) bool { return d.Name == name })
		if i < 0 {
			t.Fatalf("%s is not among %+v", name, devices)
		}
		return devices[i]
	}
	if d := find("Examined Keyboard"); d.Type != control.DeviceKeyboard || d.Why != "keyboard keys: 100" || d.Connection != "virtual" || len(d.Interfaces[0].Keys) != 100 || d.Skipped || d.Err != nil {
		t.Errorf("the keyboard: %+v", d)
	}
	pad := find("Examined Pad")
	want := []input.ExaminedAxis{
		{Code: control.Axis(0), Ranged: true, Max: 255, Placed: true},
		{Code: control.Axis(1), Ranged: true, Min: -10, Max: 10, Placed: true},
	}
	if pad.Type != control.DeviceGamepad || pad.Connection != "USB" || !slices.Equal(pad.Interfaces[0].Axes, want) {
		t.Errorf("the pad: %+v", pad)
	}
	if d := find("Examined Mouse"); d.Type != control.DeviceMouse || len(d.Interfaces[0].Relative) != 2 || !strings.Contains(d.Why, "moves the pointer") {
		t.Errorf("the mouse: %+v", d)
	}
	if d := find("Examined Passing"); !d.Skipped || !strings.Contains(d.Why, "made by HIDI") {
		t.Errorf("HIDI's own: %+v", d)
	}
}
