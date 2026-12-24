package main

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/gethiox/HIDI/internal/config"
	"github.com/gethiox/HIDI/internal/settings"
)

func TestRun(t *testing.T) {
	tests := []struct {
		name       string
		args       []string
		wantCode   int
		wantStdout string
		wantStderr string
	}{
		{"version", []string{"version"}, 0, "hidi ", ""},
		{"help", []string{"help"}, 0, "Usage:", ""},
		{"unknown command", []string{"bogus"}, 2, "", `unknown command "bogus"`},
		{"run help", []string{"run", "-h"}, 0, "", "-v, --verbose"},
		{"help with two dashes", []string{"--help"}, 0, "Usage:", ""},
		{"version with two dashes", []string{"--version"}, 0, "hidi ", ""},
		{"an unknown option of the application", []string{"--bogus"}, 2, "", "unknown flag: --bogus"},
		{"a long option with one dash", []string{"run", "-no-grab"}, 2, "", "two dashes: --no-grab"},
		{"headless is not an option of run", []string{"run", "--headless"}, 2, "", "unknown flag: --headless"},
		{"an option with its value attached", []string{"run", "--toggle=KEY_NOPE"}, 2, "", "unknown control"},
		{"run with an unknown option", []string{"run", "--bogus"}, 2, "", "--bogus"},
		{"run with an argument", []string{"run", "extra"}, 2, "", `unexpected argument "extra"`},
		{"devices with an argument", []string{"devices", "extra"}, 2, "", `unexpected argument "extra"`},
		{"profiles with an argument", []string{"profiles", "extra"}, 2, "", `unexpected argument "extra"`},
		{"built-in profiles only", []string{"profiles", "--config", ""}, 0, `"Default keyboard"`, ""},
		{"export without a directory", []string{"profiles", "--config", "", "--export"}, 2, "", "-export requires a directory"},
		{"ports with an argument", []string{"ports", "extra"}, 2, "", `unexpected argument "extra"`},
		{"empty connect", []string{"run", "--connect", " "}, 2, "", "must not be empty"},
		{"the window reads no profiles of its own", []string{"gui", "--profiles", "x"}, 2, "", "unknown flag: --profiles"},
		{"status with an argument", []string{"status", "extra"}, 2, "", `unexpected argument "extra"`},
		{"doctor with an argument", []string{"doctor", "extra"}, 2, "", `unexpected argument "extra"`},
		{"bad toggle key", []string{"run", "--toggle", "KEY_NOPE"}, 2, "", "unknown control"},
		{"toggle with an axis", []string{"run", "--toggle", "ABS_X"}, 2, "", "not a key"},
		{"on and off", []string{"run", "--on", "--off"}, 2, "", "cannot be combined"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var stdout, stderr bytes.Buffer
			if code := run(context.Background(), tt.args, &stdout, &stderr); code != tt.wantCode {
				t.Errorf("exit code = %d, want %d", code, tt.wantCode)
			}
			if !strings.Contains(stdout.String(), tt.wantStdout) || (tt.wantStdout == "" && stdout.Len() != 0) {
				t.Errorf("stdout = %q, want it to contain %q", stdout.String(), tt.wantStdout)
			}
			if !strings.Contains(stderr.String(), tt.wantStderr) || (tt.wantStderr == "" && stderr.Len() != 0) {
				t.Errorf("stderr = %q, want it to contain %q", stderr.String(), tt.wantStderr)
			}
		})
	}
}

func TestParseToggle(t *testing.T) {
	keys, err := parseToggle("KEY_CAPSLOCK")
	if err != nil || len(keys) != 1 {
		t.Fatalf("parseToggle of one key = %v, %v", keys, err)
	}
	if got := formatToggle(keys); got != "KEY_CAPSLOCK" {
		t.Errorf("formatToggle = %q", got)
	}
	// No keys: the toggle is left to the profiles.
	if keys, err := parseToggle(""); err != nil || len(keys) != 0 {
		t.Errorf("parseToggle of nothing = %v, %v", keys, err)
	}
	if keys, err := parseToggle(" key_a + KEY_B "); err != nil || len(keys) != 2 {
		t.Errorf("parseToggle with spaces and lower case = %v, %v", keys, err)
	}
	if keys, err := parseToggle("  "); err != nil || keys != nil {
		t.Errorf("parseToggle of blank = %v, %v; want no keys", keys, err)
	}
	if _, err := parseToggle("KEY_A+KEY_A"); err == nil {
		t.Error("parseToggle accepted a repeated key")
	}
}

func TestProfilesCommand(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "profiles")
	hidi := func(args ...string) (code int, stdout, stderr string) {
		var out, errOut bytes.Buffer
		code = run(context.Background(), append([]string{"profiles", "--config", "", "--profiles", dir}, args...), &out, &errOut)
		return code, out.String(), errOut.String()
	}

	// A directory that does not exist yet is not an error.
	code, stdout, stderr := hidi()
	if code != 0 || stderr != "" || !strings.Contains(stdout, dir) || !strings.Contains(stdout, "built-in/keyboard.toml") {
		t.Fatalf("listing without a directory: code %d, stdout %q, stderr %q", code, stdout, stderr)
	}

	code, stdout, stderr = hidi("--export")
	keyboard := filepath.Join(dir, "keyboard.toml")
	if code != 0 || stderr != "" || !strings.Contains(stdout, "written  "+keyboard) {
		t.Fatalf("export: code %d, stdout %q, stderr %q", code, stdout, stderr)
	}
	if code, stdout, _ = hidi("--export"); code != 0 || !strings.Contains(stdout, "kept     "+keyboard) {
		t.Errorf("second export: code %d, stdout %q", code, stdout)
	}

	// The user's files are listed before the built-in ones they override.
	code, stdout, _ = hidi()
	mine, builtin := strings.Index(stdout, keyboard), strings.Index(stdout, "built-in/keyboard.toml")
	if code != 0 || mine < 0 || builtin < mine {
		t.Errorf("listing: code %d, stdout %q", code, stdout)
	}

	// A broken file is reported with everything wrong in it, fails the
	// command, and leaves the other profiles listed.
	broken := filepath.Join(dir, "broken.toml")
	if err := os.WriteFile(broken, []byte("schema = 1\nvolume = 3\n[[layout]]\nname = \"x\"\n[layout.bindings]\nKEY_A = \"H9\"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	code, stdout, stderr = hidi()
	if code != 1 || !strings.Contains(stdout, keyboard) {
		t.Errorf("listing with a broken file: code %d, stdout %q", code, stdout)
	}
	for _, want := range []string{broken, "volume", "H9"} {
		if !strings.Contains(stderr, want) {
			t.Errorf("stderr %q does not mention %q", stderr, want)
		}
	}
}

func TestListFlag(t *testing.T) {
	var l listFlag
	if err := l.Set(" USB MIDI "); err != nil {
		t.Fatal(err)
	}
	if err := l.Set("128:0"); err != nil {
		t.Fatal(err)
	}
	if len(l) != 2 || l[0] != "USB MIDI" || l.String() != "USB MIDI, 128:0" {
		t.Errorf("listFlag = %q", l)
	}
}

// HIDI's own directory: not in use until "hidi run" fills it, and then the
// files in it are all the profiles there are.
func TestConfigDirectory(t *testing.T) {
	root := filepath.Join(t.TempDir(), "HIDI")
	hidi := func(args ...string) (code int, stdout, stderr string) {
		var out, errOut bytes.Buffer
		code = run(context.Background(), append(args, "--config", root), &out, &errOut)
		return code, out.String(), errOut.String()
	}

	code, stdout, stderr := hidi("config")
	if code != 0 || stderr != "" || !strings.Contains(stdout, root) || !strings.Contains(stdout, "not initialised yet") {
		t.Fatalf("config before the first start: code %d, stdout %q, stderr %q", code, stdout, stderr)
	}
	if _, err := os.Stat(root); err == nil {
		t.Fatal("looking at the directory created it")
	}
	if code, stdout, _ = hidi("profiles"); code != 0 || !strings.Contains(stdout, "built-in/keyboard.toml") {
		t.Errorf("profiles before the first start: code %d, stdout %q", code, stdout)
	}

	// What "hidi run" does first.
	pl := findPlace(root, "", true)
	if !pl.managed || len(pl.problems) != 0 || len(pl.notes) != 1 || !strings.Contains(pl.notes[0], "first start") {
		t.Fatalf("first start: %+v", pl)
	}
	profiles, problems, err := pl.load()
	if err != nil || len(problems) != 0 || len(profiles) == 0 {
		t.Fatalf("loading after the first start: %d profiles, %v, %v", len(profiles), problems, err)
	}
	for _, p := range profiles {
		if p.IsBuiltin() {
			t.Errorf("%q is read from inside HIDI, not from its file", p.Name)
		}
	}

	code, stdout, _ = hidi("config")
	if code != 0 || !strings.Contains(stdout, "is active") {
		t.Errorf("config afterwards: code %d, stdout %q", code, stdout)
	}
	keyboard := filepath.Join(root, "profiles", "factory", "keyboard.toml")
	if code, stdout, _ = hidi("profiles"); code != 0 || !strings.Contains(stdout, keyboard) || strings.Contains(stdout, "built-in/") {
		t.Errorf("profiles afterwards: code %d, stdout %q", code, stdout)
	}
	// A profile of the user's own for the same devices is listed before
	// the factory one, as the one that is used; turned off it is not
	// listed at all.
	text, _ := os.ReadFile(keyboard)
	mine := filepath.Join(root, "profiles", "user", "keyboard.toml")
	os.WriteFile(mine, bytes.Replace(text, []byte(`name = "Default keyboard"`), []byte(`name = "My keyboard"`), 1), 0o644)
	_, stdout, _ = hidi("profiles")
	if at, factory := strings.Index(stdout, mine), strings.Index(stdout, keyboard); at < 0 || factory < 0 || at > factory || !strings.Contains(stdout, " user ") {
		t.Errorf("with a profile of the user's: %q", stdout)
	}
	off, err := config.SetEnabled(bytes.Replace(text, []byte(`name = "Default keyboard"`), []byte(`name = "My keyboard"`), 1), false)
	if err != nil {
		t.Fatal(err)
	}
	os.WriteFile(mine, off, 0o644)
	if _, stdout, _ = hidi("profiles"); strings.Contains(stdout, "My keyboard") || !strings.Contains(stdout, keyboard) {
		t.Errorf("with the user's profile turned off: %q", stdout)
	}
	// A factory profile that was changed or removed is as HIDI has it
	// again at the next start, which says so.
	os.Chmod(keyboard, 0o644)
	os.WriteFile(keyboard, []byte("schema = 1\n"), 0o644)
	pl = findPlace(root, "", true)
	if now, _ := os.ReadFile(keyboard); !bytes.Equal(now, text) || len(pl.notes) != 1 || !strings.Contains(pl.notes[0], "factory profile updated") {
		t.Errorf("a changed factory profile: notes %v", pl.notes)
	}

	// Mistakes in the settings are told, and the defaults used.
	os.WriteFile(filepath.Join(root, "settings.toml"), []byte("schema = 1\n[input]\nvolume = 3\n"), 0o644)
	pl = findPlace(root, "", true)
	if len(pl.problems) != 1 || !strings.Contains(pl.problems[0], "input.volume") || !pl.settings.Input.GrabKeyboards {
		t.Errorf("settings with a mistake: %+v", pl)
	}

	// A directory of something else is left alone.
	other := filepath.Join(t.TempDir(), "HIDI")
	os.MkdirAll(filepath.Join(other, "factory"), 0o755)
	pl = findPlace(other, "", true)
	if pl.managed || len(pl.problems) != 1 || !strings.Contains(pl.problems[0], "not a HIDI 2 directory") {
		t.Errorf("a directory of something else: %+v", pl)
	}
	if entries, _ := os.ReadDir(other); len(entries) != 1 {
		t.Error("a directory of something else was written to")
	}
}

func TestStartsHIDI(t *testing.T) {
	for _, c := range []struct {
		args []string
		want bool
	}{
		{nil, true},
		{[]string{"run"}, true},
		{[]string{"--headless"}, true},
		{[]string{"-v"}, true},
		{[]string{"--window", "--no-grab"}, true},
		{[]string{"status"}, false},
		{[]string{"--help"}, false},
		{[]string{"-h"}, false},
		{[]string{"--version"}, false},
		{[]string{"bogus"}, false},
	} {
		if got := startsHIDI(c.args); got != c.want {
			t.Errorf("startsHIDI(%q) = %v, want %v", c.args, got, c.want)
		}
	}
}

// HIDI starts turned off unless the settings say otherwise; --on starts
// it turned on for once, and --off says what the default says.
func TestStartOnAndOff(t *testing.T) {
	for _, tt := range []struct {
		args    []string
		wantOff bool
	}{
		{[]string{"--config", ""}, true},
		{[]string{"--config", "", "--on"}, false},
		{[]string{"--config", "", "--off"}, true},
		{[]string{"--config", "", "--on", "--off=false"}, false},
	} {
		var stderr bytes.Buffer
		o, code, ok := parseRunOptions(tt.args, &stderr, false)
		if !ok || code != 0 {
			t.Errorf("%v: code %d, %s", tt.args, code, stderr.String())
			continue
		}
		if o.startOff != tt.wantOff {
			t.Errorf("%v: starts off = %v, want %v", tt.args, o.startOff, tt.wantOff)
		}
	}
}

// Where the factory profiles cannot be written, as on a full disk, HIDI
// plays with those inside it, and with the user's as ever.
func TestDirectoryThatCannotBeWritten(t *testing.T) {
	builtin, err := config.Builtin()
	if err != nil {
		t.Fatal(err)
	}
	const mine = "schema = 1\nname = \"Mine\"\n[match]\ntype = \"keyboard\"\n[[layout]]\nname = \"Main\"\n"
	for name, spoil := range map[string]func(factory string) error{
		// A directory where a file is to be, or the other way round, stops
		// any user, root too, on every system.
		"the directory": func(factory string) error {
			os.RemoveAll(factory)
			return os.WriteFile(factory, nil, 0o644)
		},
		"one profile": func(factory string) error {
			os.Chmod(filepath.Join(factory, "keyboard.toml"), 0o644)
			os.Remove(filepath.Join(factory, "keyboard.toml"))
			return os.Mkdir(filepath.Join(factory, "keyboard.toml"), 0o755)
		},
	} {
		t.Run(name, func(t *testing.T) {
			root := filepath.Join(t.TempDir(), "HIDI")
			findPlace(root, "", true)
			paths := settings.PathsIn(root)
			os.WriteFile(filepath.Join(paths.User, "mine.toml"), []byte(mine), 0o644)
			os.WriteFile(paths.Settings, []byte("schema = 1\n[window]\nfps = 77\n"), 0o644)
			if err := spoil(paths.Factory); err != nil {
				t.Fatal(err)
			}
			pl := findPlace(root, "", true)
			if len(pl.problems) != 1 || !strings.Contains(pl.problems[0], "using built-in factory profiles") {
				t.Errorf("problems: %q", pl.problems)
			}
			if len(pl.notes) != 0 {
				t.Errorf("notes: %q", pl.notes)
			}
			if pl.settings.Window.FPS != 77 {
				t.Error("the user's settings are not used")
			}
			profiles, problems, err := pl.load()
			if err != nil || len(problems) != 0 || len(profiles) != len(builtin)+1 || profiles[len(builtin)].Name != "Mine" {
				t.Errorf("%d profiles, %v, %v; want the %d of HIDI and one of the user's", len(profiles), problems, err, len(builtin))
			}
		})
	}
}
