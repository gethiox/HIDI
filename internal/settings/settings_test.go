package settings

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/gethiox/HIDI/internal/control"
	"github.com/gethiox/HIDI/internal/light"
)

func TestDefaultRoundTrip(t *testing.T) {
	got, err := Parse(Default().Text())
	if err != nil {
		t.Fatalf("the default file does not parse: %v", err)
	}
	want := Default()
	if !slices.Equal(got.Input.Toggle, want.Input.Toggle) || got.Input.GrabKeyboards != want.Input.GrabKeyboards ||
		got.Input.GrabGamepads || got.Input.StartOn || !got.Input.ToggleTap ||
		len(got.Output.Connect) != 0 || got.Window != want.Window || !got.Window.ShowAtStart {
		t.Errorf("the default file reads as %+v", got)
	}
	if want.Window.BackgroundFPS != 60 || got.Window.BackgroundFPS != 60 {
		t.Errorf("the frame limit while unfocused: %d, read back %d", want.Window.BackgroundFPS, got.Window.BackgroundFPS)
	}
	// No toggle of the settings' own: each profile has its.
	if len(want.Input.Toggle) != 0 || len(got.Input.Toggle) != 0 || !got.Input.ToggleTap {
		t.Errorf("the default toggle: %v, read back %+v", want.Input.Toggle, got.Input)
	}

	changed := Default()
	changed.Input.Toggle = []control.Code{control.Key(1)}
	changed.Input.GrabGamepads = true
	changed.Input.StartOn = false
	changed.Output.Connect = []string{"USB MIDI", `odd "name"`}
	changed.Window = Window{ShowAtStart: true, FPS: 120, BackgroundFPS: 30, Scale: 150}
	got, err = Parse(changed.Text())
	if err != nil {
		t.Fatalf("changed settings do not parse: %v", err)
	}
	if !slices.Equal(got.Input.Toggle, changed.Input.Toggle) || !got.Input.GrabGamepads || got.Input.StartOn ||
		!slices.Equal(got.Output.Connect, changed.Output.Connect) || got.Window != changed.Window {
		t.Errorf("changed settings read as %+v", got)
	}
}

func TestParse(t *testing.T) {
	// What is left out keeps its default.
	s, err := Parse([]byte("schema = 1\n[input]\ngrab_gamepads = true\n"))
	if err != nil || !s.Input.GrabGamepads || !s.Input.GrabKeyboards || len(s.Input.Toggle) != 0 {
		t.Errorf("partial file: %+v, %v", s, err)
	}
	// No toggle of the settings' own is how HIDI comes, with keyboards
	// kept from typing and HIDI off at the start: the profiles have the
	// toggle, and a keyboard without one is left alone.
	s, err = Parse([]byte("schema = 1\n[input]\ntoggle = []\n"))
	if err != nil || len(s.Input.Toggle) != 0 || !s.Input.GrabKeyboards || s.Input.StartOn {
		t.Errorf("no toggle: %+v, %v", s.Input, err)
	}
	// A combination of keys for every device. What is said about a
	// toggle of one key stays as it is and does not apply.
	s, err = Parse([]byte("schema = 1\n[input]\ntoggle = [\"KEY_LEFTCTRL\", \"KEY_F1\"]\n"))
	if err != nil || len(s.Input.Toggle) != 2 || !s.Input.ToggleTap {
		t.Errorf("a combination: %+v, %v", s.Input, err)
	}

	for _, tt := range []struct{ name, text, want string }{
		{"no schema", "[input]\n", "schema"},
		{"future schema", "schema = 9\n", "schema 9"},
		{"negative schema", "schema = -1\n", "schema -1"},
		{"unknown setting", "schema = 1\n[input]\ngrab = true\n", `unknown setting "input.grab"`},
		{"unknown table", "schema = 1\n[colours]\nx = 1\n", "unknown setting"},
		{"bad key", "schema = 1\n[input]\ntoggle = [\"KEY_NOPE\"]\n", `unknown key "KEY_NOPE"`},
		{"axis as key", "schema = 1\n[input]\ntoggle = [\"ABS_X\"]\n", "unknown key"},
		{"negative", "schema = 1\n[window]\nfps = -1\n", "cannot be negative"},
		{"not TOML", "schema = \n", "toml"},
	} {
		s, err := Parse([]byte(tt.text))
		if err == nil || !strings.Contains(err.Error(), tt.want) {
			t.Errorf("%s: error %v, want one about %q", tt.name, err, tt.want)
		}
		if !s.Input.GrabKeyboards || len(s.Input.Toggle) != 0 || !s.Input.ToggleTap {
			t.Errorf("%s: a file with mistakes did not give the defaults: %+v", tt.name, s)
		}
	}
}

func TestLoad(t *testing.T) {
	dir := t.TempDir()
	if s, err := Load(filepath.Join(dir, "none.toml")); err != nil || s.Input.StartOn || !s.Window.ShowAtStart {
		t.Errorf("a missing file: %+v, %v", s, err)
	}
	file := filepath.Join(dir, "settings.toml")
	os.WriteFile(file, []byte("schema = 1\n[window]\nfps = 120\n"), 0o644)
	if s, err := Load(file); err != nil || s.Window.FPS != 120 {
		t.Errorf("Load: %+v, %v", s, err)
	}
}

var shipped = map[string][]byte{
	"keyboard.toml": []byte("schema = 1\nname = \"Keyboard\"\n"),
	"gamepad.toml":  []byte("schema = 1\nname = \"Gamepad\"\n"),
}

func read(t *testing.T, path string) string {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

func TestPrepareFirstStart(t *testing.T) {
	p := PathsIn(filepath.Join(t.TempDir(), "sub", DirName))
	report, err := Prepare(p, shipped)
	if err != nil {
		t.Fatalf("Prepare: %v", err)
	}
	if !report.Managed || !report.Created || len(report.Written) != 3 || len(report.Updated) != 0 {
		t.Errorf("report: %+v", report)
	}
	if read(t, filepath.Join(p.Factory, "keyboard.toml")) != string(shipped["keyboard.toml"]) {
		t.Error("the factory profile was not written as it is")
	}
	if _, err := Load(p.Settings); err != nil {
		t.Errorf("the written settings do not load: %v", err)
	}
	// The user's directory is there, and empty.
	if entries, err := os.ReadDir(p.User); err != nil || len(entries) != 0 {
		t.Errorf("the user's profiles: %v, %v", entries, err)
	}
	// A second start finds everything in place.
	report, err = Prepare(p, shipped)
	if err != nil || !report.Managed || report.Created || len(report.Written)+len(report.Updated)+len(report.Removed) != 0 {
		t.Errorf("second start: %+v, %v", report, err)
	}
	if entries, _ := os.ReadDir(p.Factory); len(entries) != 2 {
		t.Errorf("%d files among the factory profiles", len(entries))
	}
}

// The factory profiles are HIDI's: always as this HIDI has them, whoever
// changed them. The user's profiles and the settings are never touched.
func TestPrepareLater(t *testing.T) {
	p := PathsIn(filepath.Join(t.TempDir(), DirName))
	if _, err := Prepare(p, shipped); err != nil {
		t.Fatal(err)
	}
	keyboard, gamepad := filepath.Join(p.Factory, "keyboard.toml"), filepath.Join(p.Factory, "gamepad.toml")
	mine := filepath.Join(p.User, "keyboard.toml")

	// The user changes a factory profile, which is marked read-only,
	// removes another, keeps a profile of their own under the name of a
	// factory one, and changes the settings.
	os.Chmod(keyboard, 0o644)
	os.WriteFile(keyboard, []byte("schema = 1\nname = \"Changed in place\"\n"), 0o644)
	os.Chmod(gamepad, 0o644)
	os.Remove(gamepad)
	os.WriteFile(mine, []byte("schema = 1\nname = \"Mine\"\n"), 0o644)
	os.WriteFile(p.Settings, []byte("schema = 1\n[window]\nfps = 99\n"), 0o644)

	// A later HIDI comes with a changed profile, a new one, and without
	// one it had.
	later := map[string][]byte{
		"keyboard.toml": []byte("schema = 1\nname = \"Keyboard, better\"\n"),
		"wheel.toml":    []byte("schema = 1\nname = \"Wheel\"\n"),
	}
	report, err := Prepare(p, later)
	if err != nil || !report.Managed {
		t.Fatalf("Prepare: %+v, %v", report, err)
	}
	if !strings.Contains(read(t, keyboard), "Keyboard, better") {
		t.Error("a factory profile was not brought up to date")
	}
	if _, err := os.Stat(gamepad); err == nil {
		t.Error("a factory profile HIDI no longer has is there")
	}
	if !strings.Contains(read(t, mine), `"Mine"`) {
		t.Error("the user's own profile was touched")
	}
	if !strings.Contains(read(t, p.Settings), "fps = 99") {
		t.Error("the settings were overwritten")
	}
	if len(report.Updated) != 1 || filepath.Base(report.Updated[0]) != "keyboard.toml" ||
		len(report.Written) != 1 || filepath.Base(report.Written[0]) != "wheel.toml" {
		t.Errorf("report: %+v", report)
	}

	// A factory profile HIDI drops goes; the same start twice changes
	// nothing more.
	if _, err := Prepare(p, shipped); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(p.Factory, "wheel.toml")); err == nil {
		t.Error("a dropped factory profile stayed")
	}
	report, err = Prepare(p, shipped)
	if err != nil || len(report.Written)+len(report.Updated)+len(report.Removed) != 0 {
		t.Errorf("a start with nothing to do: %+v, %v", report, err)
	}
	// Removed settings stay removed.
	os.Remove(p.Settings)
	if _, err := Prepare(p, shipped); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(p.Settings); err == nil {
		t.Error("settings the user removed came back")
	}
}

func TestPrepareLeavesOtherDirectoriesAlone(t *testing.T) {
	for name, make := range map[string]func(root string){
		"a file of another program": func(root string) { os.WriteFile(filepath.Join(root, "config.ini"), []byte("x"), 0o644) },
		"a file in profiles": func(root string) {
			os.MkdirAll(filepath.Join(root, "profiles"), 0o755)
			os.WriteFile(filepath.Join(root, "profiles", "notes.txt"), []byte("x"), 0o644)
		},
		"an unknown directory in profiles": func(root string) {
			os.MkdirAll(filepath.Join(root, "profiles", "old"), 0o755)
		},
	} {
		p := PathsIn(filepath.Join(t.TempDir(), DirName))
		os.MkdirAll(p.Root, 0o755)
		make(p.Root)
		report, err := Prepare(p, shipped)
		if err != nil || report.Managed || report.Unrecognised == "" {
			t.Errorf("%s: %+v, %v", name, report, err)
		}
		if _, err := os.Stat(p.Factory); err == nil {
			t.Errorf("%s: HIDI wrote into a directory that is not its own", name)
		}
		if Managed(p) {
			t.Errorf("%s: taken for HIDI's directory", name)
		}
	}
}

// A directory with settings and profiles of HIDI 2 and no record, as
// someone copied it or a tool filled it before the first start, is taken
// over.
func TestPrepareTakesOverADirectoryWithoutRecord(t *testing.T) {
	p := PathsIn(filepath.Join(t.TempDir(), DirName))
	os.MkdirAll(p.User, 0o755)
	os.WriteFile(filepath.Join(p.User, "mine.toml"), []byte("schema = 1\nname = \"Mine\"\n"), 0o644)
	os.WriteFile(p.Settings, []byte("schema = 1\n[window]\nfps = 50\n"), 0o644)
	if !Managed(p) {
		t.Fatal("not taken for HIDI's directory before the first start")
	}
	report, err := Prepare(p, shipped)
	if err != nil || !report.Managed || report.Created {
		t.Fatalf("Prepare: %+v, %v", report, err)
	}
	// Without a record every profile there is the user's.
	if !strings.Contains(read(t, filepath.Join(p.User, "mine.toml")), "Mine") || !strings.Contains(read(t, p.Settings), "fps = 50") {
		t.Error("what was there was not kept")
	}
	if _, err := os.Stat(filepath.Join(p.Factory, "keyboard.toml")); err != nil {
		t.Errorf("the factory profiles were not written: %v", err)
	}
}

func TestPaths(t *testing.T) {
	root, err := DefaultRoot()
	if err != nil {
		t.Skipf("no configuration directory here: %v", err)
	}
	if filepath.Base(root) != "HIDI" {
		t.Errorf("DefaultRoot = %q", root)
	}
	p := PathsIn(root)
	if filepath.Dir(p.Settings) != root || filepath.Dir(p.Profiles) != root || filepath.Base(p.Profiles) != "profiles" {
		t.Errorf("paths: %+v", p)
	}
}

func TestWatch(t *testing.T) {
	file := filepath.Join(t.TempDir(), "settings.toml")
	os.WriteFile(file, Default().Text(), 0o644)
	type result struct {
		s   Settings
		err error
	}
	got := make(chan result, 8)
	go Watch(t.Context(), file, 10*time.Millisecond, func(s Settings, err error) { got <- result{s, err} })

	next := func(what string) result {
		t.Helper()
		select {
		case r := <-got:
			return r
		case <-time.After(5 * time.Second):
			t.Fatalf("no report of %s", what)
			return result{}
		}
	}
	time.Sleep(50 * time.Millisecond)
	select {
	case r := <-got:
		t.Fatalf("a report without a change: %+v", r)
	default:
	}

	changed := Default()
	changed.Input.GrabGamepads = true
	if err := Save(file, changed); err != nil {
		t.Fatal(err)
	}
	if r := next("a change"); r.err != nil || !r.s.Input.GrabGamepads {
		t.Errorf("after a change: %+v", r)
	}
	os.WriteFile(file, []byte("schema = 1\n[input]\nvolume = 1\n"), 0o644)
	if r := next("a mistake"); r.err == nil {
		t.Errorf("a file with a mistake was reported as fine: %+v", r.s)
	}
	os.Remove(file)
	if r := next("the removal"); r.err != nil || !r.s.Input.GrabKeyboards {
		t.Errorf("after the removal: %+v", r)
	}
}

func TestLightsSettings(t *testing.T) {
	s, err := Parse([]byte("schema = 1\n[lights]\nopenrgb = true\n"))
	if err != nil || !s.Lights.OpenRGB || s.Lights.Endpoint() != DefaultOpenRGBAddress || s.Lights.Address != "" {
		t.Errorf("lights turned on: %+v, %v", s.Lights, err)
	}
	s, err = Parse([]byte("schema = 1\n[lights]\naddress = \"192.168.1.20:6742\"\n"))
	if err != nil || s.Lights.OpenRGB || s.Lights.Address != "192.168.1.20:6742" {
		t.Errorf("another address: %+v, %v", s.Lights, err)
	}
	if _, err := Parse([]byte("schema = 1\n[lights]\naddress = \"nowhere\"\n")); err == nil || !strings.Contains(err.Error(), "lights.address") {
		t.Errorf("an address without a port: %v", err)
	}
	changed := Default()
	changed.Lights = Lights{OpenRGB: true, Address: "[::1]:7000"}
	if got, err := Parse(changed.Text()); err != nil || got.Lights != changed.Lights {
		t.Errorf("written and read back: %+v, %v", got.Lights, err)
	}
}

func TestToggleTapSettings(t *testing.T) {
	s, err := Parse([]byte("schema = 1\n[input]\ntoggle = [\"KEY_CAPSLOCK\"]\ntoggle_tap = false\n"))
	if err != nil || s.Input.ToggleTap {
		t.Fatalf("parsed %+v, %v", s.Input, err)
	}
	again, err := Parse(s.Text())
	if err != nil || again.Input.ToggleTap || len(again.Input.Toggle) != 1 {
		t.Errorf("written and read again: %+v, %v", again.Input, err)
	}
	// A tap is for a toggle of one key. With three it says nothing,
	// and is no mistake: the toggle may be one key by another profile.
	if _, err := Parse([]byte("schema = 1\n[input]\ntoggle = [\"KEY_A\", \"KEY_B\", \"KEY_C\"]\ntoggle_tap = true\n")); err != nil {
		t.Errorf("a tap with three keys: %v", err)
	}
}

// Whatever a MIDI port is called, the settings that name it can be read
// again.
func TestOddNamesRoundTrip(t *testing.T) {
	s := Default()
	s.Output.Connect = []string{"bell\a", `quote " and \ slash`, "tab\there", "ünïcödé ♯", "bad\xffutf8", "del\x7f"}
	got, err := Parse(s.Text())
	if err != nil {
		t.Fatalf("the settings written cannot be read: %v\n%s", err, s.Text())
	}
	want := slices.Clone(s.Output.Connect)
	want[4] = "bad�utf8" // what is no text cannot be kept as it is
	if !slices.Equal(got.Output.Connect, want) {
		t.Errorf("read back %q, want %q", got.Output.Connect, want)
	}
}

// A directory that is HIDI's, without the record of what HIDI wrote there,
// gets the record, so that it counts as in use before the next start has
// made it ready.
func TestPrepareWritesAMissingRecord(t *testing.T) {
	p := PathsIn(filepath.Join(t.TempDir(), "HIDI"))
	profiles := map[string][]byte{"keyboard.toml": []byte("schema = 1\n")}
	if _, err := Prepare(p, profiles); err != nil {
		t.Fatal(err)
	}
	if !Managed(p) {
		t.Fatal("not in use after the first start")
	}
	if err := os.Remove(p.record()); err != nil {
		t.Fatal(err)
	}
	// And something a write left behind when HIDI was ended in it. It is
	// removed once no HIDI can be writing it any more.
	old, recent := filepath.Join(p.User, ".tmp-1"), filepath.Join(p.Root, ".tmp-123")
	for _, file := range []string{old, recent} {
		if err := os.WriteFile(file, nil, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	yesterday := time.Now().Add(-24 * time.Hour)
	if err := os.Chtimes(old, yesterday, yesterday); err != nil {
		t.Fatal(err)
	}
	report, err := Prepare(p, profiles)
	if err != nil || !report.Managed || report.Unrecognised != "" {
		t.Fatalf("Prepare without the record: %+v, %v", report, err)
	}
	if !Managed(p) {
		t.Error("the record was not written again")
	}
	if _, err := os.Stat(old); !errors.Is(err, fs.ErrNotExist) {
		t.Error("an old unfinished file is still there: ", err)
	}
	if _, err := os.Stat(recent); err != nil {
		t.Error("a file that may be being written is gone: ", err)
	}
}

func TestDevicesAndColoursSettings(t *testing.T) {
	s := Default()
	if s.Devices.Mode != Blacklist || !s.Devices.Allowed("Any Keyboard") {
		t.Errorf("by default every device should play: %+v", s.Devices)
	}
	if s.Lights.Colours != light.DefaultColours() {
		t.Errorf("default colours: %+v", s.Lights.Colours)
	}

	s.Devices = Devices{Mode: Whitelist, List: []string{"My \"best\" Keyboard", "Pad"}}
	s.Lights.Colours.Passthrough = light.RGB{R: 0x12, G: 0xab, B: 0xff}
	s.Lights.Colours.Command = light.RGB{B: 0x80}
	got, err := Parse(s.Text())
	if err != nil {
		t.Fatalf("what was written is not read back: %v", err)
	}
	if got.Devices.Mode != Whitelist || !slices.Equal(got.Devices.List, s.Devices.List) ||
		got.Lights.Colours != s.Lights.Colours {
		t.Errorf("read back: %+v %+v", got.Devices, got.Lights.Colours)
	}
	if got.Devices.Allowed("Other") || !got.Devices.Allowed("Pad") {
		t.Error("a whitelist allows exactly the listed devices")
	}
	got.Devices.Mode = Blacklist
	if !got.Devices.Allowed("Other") || got.Devices.Allowed("Pad") {
		t.Error("a blacklist allows exactly the devices that are not listed")
	}

	// One colour set, the others keep their defaults.
	one, err := Parse([]byte("schema = 1\n[lights.colours]\nwhite = \"#010203\"\n"))
	want := light.DefaultColours()
	want.White = light.RGB{R: 1, G: 2, B: 3}
	if err != nil || one.Lights.Colours != want {
		t.Errorf("one colour set: %+v, %v", one.Lights.Colours, err)
	}
	for text, mention := range map[string]string{
		"schema = 1\n[devices]\nmode = \"some\"\n":              "devices.mode",
		"schema = 1\n[lights.colours]\nwhite = \"green\"\n":     "#rrggbb",
		"schema = 1\n[lights.colours]\nwhite = \"#12345g\"\n":   "#rrggbb",
		"schema = 1\n[lights.colours]\nsparkle = \"#000000\"\n": "lights.colours.sparkle",
	} {
		if _, err := Parse([]byte(text)); err == nil || !strings.Contains(err.Error(), mention) {
			t.Errorf("%q: error = %v, want it to mention %q", text, err, mention)
		}
	}
}

func TestLearnThreshold(t *testing.T) {
	s := Default()
	if s.Input.LearnThreshold != 50 {
		t.Errorf("the default is %d", s.Input.LearnThreshold)
	}
	s.Input.LearnThreshold = 35
	if got, err := Parse(s.Text()); err != nil || got.Input.LearnThreshold != 35 {
		t.Errorf("written and read back: %d, %v", got.Input.LearnThreshold, err)
	}
	for _, bad := range []string{"0", "76", "101", "-5"} {
		if _, err := Parse([]byte("schema = 1\n[input]\nlearn_threshold = " + bad + "\n")); err == nil || !strings.Contains(err.Error(), "learn_threshold") {
			t.Errorf("learn_threshold = %s: %v", bad, err)
		}
	}
}

func TestCheckUpdates(t *testing.T) {
	s, err := Parse([]byte("schema = 1\n"))
	if err != nil || s.Window.CheckUpdates {
		t.Fatalf("looking for updates is on without being asked for: %v, %v", s.Window.CheckUpdates, err)
	}
	s.Window.CheckUpdates = true
	path := filepath.Join(t.TempDir(), "settings.toml")
	if err := Save(path, s); err != nil {
		t.Fatal(err)
	}
	back, err := Load(path)
	if err != nil || !back.Window.CheckUpdates {
		t.Errorf("after saving and loading: %v, %v", back.Window.CheckUpdates, err)
	}
}

func TestScale(t *testing.T) {
	// How the window was left is no setting: log_height is unknown.
	if _, err := Parse([]byte("schema = 1\n[window]\nlog_height = 200\n")); err == nil || !strings.Contains(err.Error(), "unknown setting") {
		t.Errorf("log_height: %v", err)
	}
	s, err := Parse([]byte("schema = 1\n[window]\nscale = 125\n"))
	if err != nil || s.Window.Scale != 125 {
		t.Fatalf("scale: %+v, %v", s.Window, err)
	}
	path := filepath.Join(t.TempDir(), "settings.toml")
	if err := Save(path, s); err != nil {
		t.Fatal(err)
	}
	if text := read(t, path); strings.Contains(text, "log_height") || !strings.Contains(text, "scale = 125") {
		t.Errorf("written again:\n%s", text)
	}
	for _, bad := range []string{"scale = 20", "scale = 900"} {
		if _, err := Parse([]byte("schema = 1\n[window]\n" + bad + "\n")); err == nil {
			t.Errorf("%s is accepted", bad)
		}
	}
}

func TestOpenRGBAddress(t *testing.T) {
	s := Default()
	if s.Lights.Address != "" || s.Lights.Endpoint() != DefaultOpenRGBAddress || len(s.Check()) != 0 {
		t.Fatalf("no address: %q, %q, %v", s.Lights.Address, s.Lights.Endpoint(), s.Check())
	}
	for address, good := range map[string]bool{
		"10.0.0.5:6742": true, "localhost:1": true, "[::1]:6742": true,
		"10.0.0.5": false, "10.0.0.5:6742x": false, ":6742": false, "host:0": false, "host:70000": false,
	} {
		s.Lights.Address = address
		if ok := len(s.Check()) == 0; ok != good {
			t.Errorf("%q: accepted %v", address, ok)
		}
	}
}

// What HIDI notes for itself is not among what the user sets: a directory
// that is not the usual one keeps it in a directory of its own inside.
func TestStateIsKeptApart(t *testing.T) {
	p := PathsIn(filepath.Join(t.TempDir(), "HIDI"))
	if p.State != filepath.Join(p.Root, ".state") || p.Window() != filepath.Join(p.State, "window.json") {
		t.Fatalf("the state of a directory named by hand: %q, %q", p.State, p.Window())
	}
	if (Paths{}).Window() != "" {
		t.Error("no directory, and still a file for the window")
	}
	profiles := map[string][]byte{"keyboard.toml": []byte("schema = 1\n")}

	text := Default().Text()
	report, err := Prepare(p, profiles)
	if err != nil || !report.Managed || report.Unrecognised != "" {
		t.Fatalf("Prepare: %+v, %v", report, err)
	}
	data, err := os.ReadFile(p.record())
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(data), fingerprint(text)) {
		t.Errorf("the record:\n%s", data)
	}
	// The settings were written once, the record says: removed, they
	// stay removed.
	os.Remove(p.Settings)
	if _, err := Prepare(p, profiles); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(p.Settings); !errors.Is(err, fs.ErrNotExist) {
		t.Error("settings the user removed were written again")
	}
	// Nothing but the settings and the profiles is among what the user
	// sets, apart from the state of this directory itself.
	entries, _ := os.ReadDir(p.Root)
	for _, e := range entries {
		if n := e.Name(); n != "profiles" && n != ".state" {
			t.Errorf("%q is in the directory of the settings", n)
		}
	}

	// The usual directory keeps its state in the system's place for it.
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("XDG_CONFIG_HOME", "")
	t.Setenv("XDG_STATE_HOME", "")
	t.Setenv("AppData", filepath.Join(home, "Roaming"))
	t.Setenv("LocalAppData", filepath.Join(home, "Local"))
	root, err := DefaultRoot()
	if err != nil {
		t.Fatal(err)
	}
	usual := PathsIn(root)
	if strings.HasPrefix(usual.State, usual.Root) || !strings.HasPrefix(usual.State, home) || filepath.Base(usual.State) != DirName {
		t.Errorf("the usual directory %q keeps its state in %q", usual.Root, usual.State)
	}
	if runtime.GOOS != "windows" {
		if want := filepath.Join(home, ".local", "state", DirName); usual.State != want {
			t.Errorf("state in %q, want %q", usual.State, want)
		}
		t.Setenv("XDG_STATE_HOME", filepath.Join(home, "elsewhere"))
		if got := PathsIn(root).State; got != filepath.Join(home, "elsewhere", DirName) {
			t.Errorf("with XDG_STATE_HOME set, state in %q", got)
		}
	}
}

func TestPlayingSettings(t *testing.T) {
	d := Default()
	if d.Input.Hysteresis != 2 || !d.Output.ResetPitchBend || d.Output.ResetControllers {
		t.Errorf("as HIDI comes: hysteresis %d, reset pitch bend %v, controllers %v", d.Input.Hysteresis, d.Output.ResetPitchBend, d.Output.ResetControllers)
	}
	d.Input.Hysteresis, d.Output.ResetPitchBend, d.Output.ResetControllers = 100, false, true
	got, err := Parse(d.Text())
	if err != nil || got.Input.Hysteresis != 100 || got.Output.ResetPitchBend || !got.Output.ResetControllers {
		t.Errorf("written and read again: %+v, %+v, %v", got.Input, got.Output, err)
	}
	if got, err := Parse([]byte("schema = 1\n[input]\nhysteresis = 0\n")); err != nil || got.Input.Hysteresis != 0 || !got.Output.ResetPitchBend {
		t.Errorf("no hysteresis: %+v, %v", got.Input, err)
	}
	for _, bad := range []string{"-1", "101"} {
		if _, err := Parse([]byte("schema = 1\n[input]\nhysteresis = " + bad + "\n")); err == nil || !strings.Contains(err.Error(), "hysteresis") {
			t.Errorf("hysteresis = %s: %v", bad, err)
		}
	}
	// The step of the velocity commands.
	if d := Default(); d.Input.VelocityStep != 16 {
		t.Errorf("velocity step as HIDI comes: %d", d.Input.VelocityStep)
	}
	d.Input.VelocityStep = 5
	if got, err := Parse(d.Text()); err != nil || got.Input.VelocityStep != 5 {
		t.Errorf("velocity step written and read again: %+v, %v", got.Input, err)
	}
	for _, bad := range []string{"0", "128"} {
		if _, err := Parse([]byte("schema = 1\n[input]\nvelocity_step = " + bad + "\n")); err == nil || !strings.Contains(err.Error(), "velocity_step") {
			t.Errorf("velocity_step = %s: %v", bad, err)
		}
	}
	// The right button gives the pointer back, unless told otherwise.
	if d := Default(); !d.Knobs.RightButtonReleases {
		t.Error("the right button releases nothing as HIDI comes")
	}
	d.Knobs.RightButtonReleases = false
	if got, err := Parse(d.Text()); err != nil || got.Knobs.RightButtonReleases {
		t.Errorf("right_button_releases written and read again: %+v, %v", got.Knobs, err)
	}
	if got, err := Parse([]byte("schema = 1\n[vknobs]\nlock_pointer = false\n")); err != nil || !got.Knobs.RightButtonReleases {
		t.Errorf("right_button_releases left out: %+v, %v", got.Knobs, err)
	}
}

// HIDI's usual directories that hold what HIDI 2 does not make there, of
// HIDI 1, another program or anything else, are moved aside whole, and
// HIDI begins anew. A directory of HIDI 2's own stays as it is.
func TestPrepareMovesOtherUsualDirectoriesAside(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("XDG_CONFIG_HOME", "")
	t.Setenv("XDG_STATE_HOME", "")
	t.Setenv("AppData", filepath.Join(home, "Roaming"))
	t.Setenv("LocalAppData", filepath.Join(home, "Local"))
	root, err := DefaultRoot()
	if err != nil {
		t.Fatal(err)
	}
	p := PathsIn(root)
	os.MkdirAll(p.Root, 0o755)
	os.WriteFile(filepath.Join(p.Root, "hidi.toml"), []byte("of another program"), 0o644)
	os.MkdirAll(p.State, 0o755)
	os.WriteFile(filepath.Join(p.State, "cache.db"), []byte("of another program"), 0o644)

	report, err := Prepare(p, shipped)
	if err != nil || !report.Managed || !report.Created || len(report.MovedAside) != 2 {
		t.Fatalf("Prepare: %+v, %v", report, err)
	}
	for _, aside := range report.MovedAside {
		if aside.To != aside.From+"-old" || aside.Why == "" {
			t.Errorf("moved aside: %+v", aside)
		}
	}
	if read(t, filepath.Join(p.Root+"-old", "hidi.toml")) != "of another program" || read(t, filepath.Join(p.State+"-old", "cache.db")) != "of another program" {
		t.Error("what was there is not where it was moved")
	}
	if _, err := os.Stat(p.Settings); err != nil {
		t.Errorf("HIDI did not begin anew: %v", err)
	}
	// From now on the directories are HIDI's: a start moves nothing,
	// also after the user changed what is in them.
	os.WriteFile(filepath.Join(p.User, "mine.toml"), []byte("schema = 1\n"), 0o644)
	os.WriteFile(p.Settings, []byte("not toml ["), 0o644)
	report, err = Prepare(p, shipped)
	if err != nil || len(report.MovedAside) != 0 || report.Created {
		t.Errorf("a later start: %+v, %v", report, err)
	}
}

// The kinds of device remembered by model are keyboards and game
// controllers, written and read again; another word is a mistake.
func TestByModel(t *testing.T) {
	d := Default()
	if len(d.Devices.ByModel) != 0 {
		t.Errorf("as HIDI comes: %v", d.Devices.ByModel)
	}
	d.Devices.ByModel = []string{"keyboard", "gamepad"}
	if got, err := Parse(d.Text()); err != nil || !slices.Equal(got.Devices.ByModel, d.Devices.ByModel) {
		t.Errorf("written and read again: %v, %v", got.Devices.ByModel, err)
	}
	if _, err := Parse([]byte("schema = 1\n[devices]\nby_model = [\"mouse\"]\n")); err == nil || !strings.Contains(err.Error(), "by_model") {
		t.Errorf("a mouse: %v", err)
	}
}

// Who gives out the raw MIDI ports: HIDI, unless the file says otherwise,
// also in a file written before there was a choice.
func TestRawMIDIPorts(t *testing.T) {
	old, err := Parse([]byte("schema = 1\n[output]\nraw_midi = true\n"))
	if err != nil || !old.Output.RawMIDI || old.Output.RawMIDIPorts != RawAutomatic {
		t.Errorf("a file without it: %+v, %v", old.Output, err)
	}
	old.Output.RawMIDIPorts = RawManual
	if got, err := Parse(old.Text()); err != nil || got.Output.RawMIDIPorts != RawManual {
		t.Errorf("written and read again: %+v, %v", got.Output, err)
	}
	if _, err := Parse([]byte("schema = 1\n[output]\nraw_midi_ports = \"random\"\n")); err == nil {
		t.Error("anything is taken")
	}
}

func TestNetwork(t *testing.T) {
	s, err := Parse([]byte("schema = 1\n"))
	if err != nil || !s.Output.LocalMIDI || s.Output.NetworkMIDI || len(s.Output.NetworkConnect) > 0 || s.Output.BluetoothMIDI || s.Output.MIDI2 || s.Output.SerialMIDI || s.Output.SerialMIDI2 || s.Output.SerialPort != DefaultSerialPort || s.Output.SerialBaud != 0 {
		t.Fatalf("%+v, %v", s.Output, err)
	}
	s, err = Parse([]byte("schema = 1\n[output]\nlocal_midi = false\nmidi_2 = true\nnetwork_midi = true\nnetwork_connect = [\"studio.local\", \"10.0.0.5:5010\"]\nbluetooth_midi = true\n"))
	if err != nil || s.Output.LocalMIDI || !s.Output.NetworkMIDI || len(s.Output.NetworkConnect) != 2 || !s.Output.BluetoothMIDI || !s.Output.MIDI2 {
		t.Fatalf("%+v, %v", s.Output, err)
	}
	if back, err := Parse(s.Text()); err != nil || string(back.Text()) != string(s.Text()) {
		t.Errorf("written and read: %+v, %v", back.Output, err)
	}
	_, err = Parse([]byte("schema = 1\n[output]\nnetwork_connect = [\"mac:midi\"]\n"))
	if err == nil || !strings.Contains(err.Error(), "output.network_connect: invalid port in address \"mac:midi\"") {
		t.Errorf("a bad address: %v", err)
	}
}

func TestSerial(t *testing.T) {
	s, err := Parse([]byte("schema = 1\n[output]\nserial_midi = true\nserial_port = \"/dev/ttyACM0\"\nserial_baud = 115200\nserial_midi_2 = true\n"))
	if err != nil || !s.Output.SerialMIDI || s.Output.SerialPort != "/dev/ttyACM0" || s.Output.SerialBaud != 115200 || !s.Output.SerialMIDI2 {
		t.Fatalf("%+v, %v", s.Output, err)
	}
	if back, err := Parse(s.Text()); err != nil || string(back.Text()) != string(s.Text()) {
		t.Errorf("written and read: %+v, %v", back.Output, err)
	}
	for bad, want := range map[string]string{
		"serial_baud = 300":         "output.serial_baud must be 0 (automatic) or between 9600 and 4000000, not 300",
		"serial_port = \"ttyACM0\"": "output.serial_port: invalid port \"ttyACM0\"",
	} {
		if _, err := Parse([]byte("schema = 1\n[output]\n" + bad + "\n")); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%s: %v", bad, err)
		}
	}
}
