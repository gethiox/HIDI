package main

import (
	"bytes"
	"errors"
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/gethiox/HIDI/internal/control"
	"github.com/gethiox/HIDI/internal/input"
	"github.com/gethiox/HIDI/internal/ipc"
	"github.com/gethiox/HIDI/internal/light/openrgb"
	"github.com/gethiox/HIDI/internal/report"
	"github.com/gethiox/HIDI/internal/settings"
)

// examined are devices as a backend finds them.
var examined = []input.Examined{
	{Name: "Keys", Type: control.DeviceKeyboard},
	{Name: "Pad", Type: control.DeviceGamepad},
	{Name: "Blocked Pad", Type: control.DeviceGamepad},
	{Name: "Pointer", Type: control.DeviceMouse},
	{Name: "Closed", Type: control.DeviceKeyboard, Err: errors.New("no")},
	{Name: "Left out", Type: control.DeviceGamepad, Skipped: true},
}

func profilesOf(r report.Report) (out []string) {
	for _, d := range r.Devices {
		out = append(out, d.Profile)
	}
	return out
}

// Without a HIDI that runs, a report goes by the files.
func TestReportFromFiles(t *testing.T) {
	root := t.TempDir()
	pl := findPlace(root, "", true)
	pl.settings.Devices.List = []string{"Blocked Pad"}
	r := makeReport(t.Context(), pl, ipc.NewClient(filepath.Join(root, "none.sock")), examined)
	want := "Default keyboard (factory)|Default gamepad (factory)|Default gamepad (factory)|||"
	if got := strings.Join(profilesOf(r), "|"); got != want || r.Running != "no" || r.SettingsNote != "" {
		t.Errorf("profiles %s, running %q, note %q", got, r.Running, r.SettingsNote)
	}
	for i, d := range r.Devices {
		if d.Blocked != (i == 2) {
			t.Errorf("%s: blocked is %v", d.Name, d.Blocked)
		}
	}
}

// Of a HIDI that runs, a report has what is in use, saved or not.
func TestReportOfRunning(t *testing.T) {
	root := t.TempDir()
	pl := findPlace(root, "", true)
	keyboard, err := os.ReadFile(filepath.Join(pl.paths.Factory, "keyboard.toml"))
	if err != nil {
		t.Fatal(err)
	}
	used := settings.Default()
	used.Input.VelocityStep = 7
	socket := filepath.Join(t.TempDir(), "control.sock")
	server, err := ipc.Listen(socket)
	if err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(pl.paths.User, "mine.toml")
	if err := os.WriteFile(file, append([]byte("# as saved\n"), keyboard...), 0o644); err != nil {
		t.Fatal(err)
	}
	serve(t, server, ipc.Host{
		Snapshot: func() ipc.Snapshot {
			return ipc.Snapshot{Version: "hidi other", Active: true, Instruments: []ipc.Instrument{{Name: "Pad", Type: "gamepad", Off: true}, {Name: "Keys", Type: "gamepad", Off: true}}}
		},
		Settings: func() string { return string(used.Text()) },
		Unsaved:  func() []ipc.UnsavedProfile { return []ipc.UnsavedProfile{{File: file, Text: string(keyboard)}} },
	})
	r := makeReport(t.Context(), pl, ipc.NewClient(socket), examined)
	if r.Running != "yes, turned on, version hidi other" || r.Settings.Input.VelocityStep != 7 || r.SettingsNote == "" {
		t.Errorf("running %q, settings %+v, note %q", r.Running, r.Settings.Input, r.SettingsNote)
	}
	if got := r.Devices[0]; !strings.HasSuffix(got.Profile, "(custom), with unsaved changes") || got.Off {
		t.Errorf("the keyboard: %+v", got)
	}
	if !r.Devices[1].Off || r.Devices[2].Off {
		t.Errorf("turned off: %v, %v", r.Devices[1].Off, r.Devices[2].Off)
	}
}

// The command saves each report in a file of its own, in the directory of
// HIDI's notes, and says where.
func TestReportCommand(t *testing.T) {
	root := t.TempDir()
	dir := settings.PathsIn(root).Reports()
	for n := 1; n <= 2; n++ {
		var stdout, stderr bytes.Buffer
		if code := run(t.Context(), []string{"report", "--config", root, "--socket", filepath.Join(root, "none.sock")}, &stdout, &stderr); code != 0 {
			t.Fatalf("exit code %d: %s", code, stderr.String())
		}
		first, rest, _ := strings.Cut(stdout.String(), "\n")
		file := strings.TrimPrefix(first, "Saved at: ")
		text, err := os.ReadFile(file)
		if err != nil || filepath.Dir(file) != dir || rest != report.Notice+"\n" || !strings.Contains(string(text), report.Notice) {
			t.Fatalf("%v; the command wrote\n%s", err, stdout.String())
		}
		if files, _ := os.ReadDir(dir); len(files) != n {
			t.Errorf("%d files after %d reports", len(files), n)
		}
	}
	// A file where the directory is to be.
	if err := errors.Join(os.RemoveAll(dir), os.WriteFile(dir, nil, 0o644)); err != nil {
		t.Fatal(err)
	}
	var stdout, stderr bytes.Buffer
	if code := run(t.Context(), []string{"report", "--config", root, "--socket", filepath.Join(root, "none.sock")}, &stdout, &stderr); code != 1 || stdout.Len() > 0 || !strings.Contains(stderr.String(), "hidi report: ") {
		t.Errorf("exit code %d, %q, %q", code, stdout.String(), stderr.String())
	}
}

// Each device of OpenRGB comes with the keyboards it is, by model and, for
// two of a model, by where they are connected.
func TestTieLights(t *testing.T) {
	model := control.HardwareID{Vendor: 0x05ac, Product: 0x024f}
	devices := []input.Examined{
		{Name: "Keys", Type: control.DeviceKeyboard, Hardware: model},
		{Name: "Other", Type: control.DeviceKeyboard, Hardware: control.HardwareID{Vendor: 1, Product: 2}},
		{Name: "Pointer", Type: control.DeviceMouse, Hardware: model},
		{Name: "Passing", Type: control.DeviceKeyboard, Hardware: model, Skipped: true},
	}
	out := &report.OpenRGB{}
	tieLights(out, []openrgb.Answer{
		{Controller: openrgb.Controller{Type: openrgb.TypeKeyboard, Name: "Lit", Location: "HID: vid_05ac&pid_024f"}},
		{Controller: openrgb.Controller{Type: 6, Name: "Not a keyboard", Location: "HID: vid_0001&pid_0002"}},
		{Controller: openrgb.Controller{Type: 1, Name: "Memory", Location: "I2C: 0x50"}},
		{Err: openrgb.ErrNoAnswer},
	}, devices)
	if len(out.Lights) != 4 || strings.Join(out.Lights[0].Keyboards, "|") != "Keys" || out.Lights[2].Hardware != nil {
		t.Errorf("the lights are %+v", out.Lights)
	}
	if len(out.Unlit) != 1 || out.Unlit[0].Name != "Other" {
		t.Errorf("without lights: %+v", out.Unlit)
	}
}

// The command asks the server the settings name, if they turn OpenRGB on. A
// server that does not answer is in the report, and does not keep it from
// being made.
func TestReportOpenRGB(t *testing.T) {
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Skipf("no network here: %v", err)
	}
	address := l.Addr().String()
	l.Close()
	for _, on := range []bool{false, true} {
		pl := findPlace(t.TempDir(), "", true)
		pl.settings.Lights.OpenRGB, pl.settings.Lights.Address = on, address
		file, err := saveReport(t.Context(), pl, ipc.NewClient(filepath.Join(t.TempDir(), "none.sock")))
		if err != nil {
			t.Fatal(err)
		}
		text, _ := os.ReadFile(file)
		if got := strings.Contains(string(text), "Failed to ask the server: "); got != on {
			t.Errorf("OpenRGB %v: the report is\n%s", on, text)
		}
	}
}
