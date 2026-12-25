package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io/fs"
	"log/slog"
	"maps"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/pelletier/go-toml/v2"

	"github.com/gethiox/HIDI/internal/config"
	"github.com/gethiox/HIDI/internal/control"
	"github.com/gethiox/HIDI/internal/engine"
	"github.com/gethiox/HIDI/internal/instrument"
	"github.com/gethiox/HIDI/internal/midi"
	"github.com/gethiox/HIDI/internal/output"
	"github.com/gethiox/HIDI/internal/settings"
	"github.com/gethiox/HIDI/internal/ui/gui"
)

// The files released versions of HIDI left behind, in a directory for each
// version: the settings with every value changed, the factory profiles of
// that version, profiles of the user's that use all there was, HIDI's
// notes, and in "played" what each control of those profiles sent. They
// are never edited: they are what users have.
//
// Before a release, put a profile that uses what is new into
// testdata/releases/VERSION/profiles/user, beside those of the version
// before, and have this version write the rest:
//
//	HIDI_WRITE_RELEASE=VERSION go test -run TestWriteRelease ./cmd/hidi
const releases = "testdata/releases"

// A user's files of any release are read as that release read them: every
// setting and choice is kept, no file of theirs is changed, and their
// profiles play the same.
func TestUpgrade(t *testing.T) {
	versions, err := os.ReadDir(releases)
	if err != nil || len(versions) == 0 {
		t.Fatalf("no releases to upgrade from: %v", err)
	}
	log := slog.New(slog.DiscardHandler)
	for _, version := range versions {
		t.Run(version.Name(), func(t *testing.T) {
			from := filepath.Join(releases, version.Name())
			root, state := usualPlace(t)
			for _, dir := range [][2]string{{"state", state}, {"profiles", filepath.Join(root, "profiles")}} {
				if err := os.CopyFS(dir[1], os.DirFS(filepath.Join(from, dir[0]))); err != nil {
					t.Fatal(err)
				}
			}
			before := read(t, filepath.Join(from, "settings.toml"))
			if err := os.WriteFile(filepath.Join(root, "settings.toml"), before, 0o644); err != nil {
				t.Fatal(err)
			}

			pl := findPlace(root, "", true)
			if len(pl.problems) > 0 || !pl.managed {
				t.Fatalf("problems at the first start: %q", pl.problems)
			}
			if pl.paths.State != state {
				t.Fatalf("the notes are looked for in %s, not in %s", pl.paths.State, state)
			}
			if after := read(t, pl.paths.Settings); !bytes.Equal(before, after) {
				t.Errorf("the start changed the settings file")
			}
			kept(t, "settings.toml", tomlValues(t, before), tomlValues(t, pl.settings.Text()))

			builtin, err := config.BuiltinFiles()
			if err != nil {
				t.Fatal(err)
			}
			for name, want := range builtin {
				if !bytes.Equal(read(t, filepath.Join(pl.paths.Factory, name)), want) {
					t.Errorf("the factory profile %s is not the one of this version", name)
				}
			}
			user := filepath.Join(from, "profiles", "user")
			files, err := os.ReadDir(user)
			if err != nil {
				t.Fatal(err)
			}
			for _, file := range files {
				if !bytes.Equal(read(t, filepath.Join(user, file.Name())), read(t, filepath.Join(pl.paths.User, file.Name()))) {
					t.Errorf("the start changed the user's profile %s", file.Name())
				}
			}

			profiles, problems, err := pl.load()
			if err != nil || len(problems) > 0 {
				t.Fatalf("problems with the profiles: %v, %v", problems, err)
			}
			if len(profiles) != len(builtin)+len(files) {
				t.Errorf("%d profiles are in use, not the %d of HIDI's and the user's %d", len(profiles), len(builtin), len(files))
			}
			for _, file := range files {
				p, err := config.Parse(read(t, filepath.Join(pl.paths.User, file.Name())))
				if err != nil {
					t.Errorf("%s: %v", file.Name(), err)
					continue
				}
				want := strings.Split(string(read(t, playedFile(from, file.Name()))), "\n")
				got := strings.Split(played(t, p), "\n")
				if len(got) != len(want) {
					t.Errorf("%s: %d lines played, %d in that version", file.Name(), len(got), len(want))
				}
				wrong := 0
				for i := range min(len(got), len(want)) {
					if got[i] != want[i] && wrong < 5 {
						t.Errorf("%s plays otherwise:\n%s\nnot, as that version did:\n%s", file.Name(), got[i], want[i])
						wrong++
					}
				}
			}

			note := func(name string) string { return filepath.Join(state, name) }
			kept(t, "devices.json", jsonValues(t, read(t, note("devices.json"))), jsonValues(t, encodePrefs(loadPrefs(note("devices.json"), log))))

			window := gui.LoadState(note("window.json"))
			again := filepath.Join(t.TempDir(), "window.json")
			if err := window.Save(again); err != nil {
				t.Fatal(err)
			}
			kept(t, "window.json", jsonValues(t, read(t, note("window.json"))), jsonValues(t, read(t, again)))

			ports := loadRawPorts(note("rawmidi.json"), log)
			var places map[string]int
			if json.Unmarshal(read(t, note("rawmidi.json")), &places) == nil {
				// Until 2.1.0: the names of the devices, and places from 0.
				if len(ports) != len(places) {
					t.Errorf("rawmidi.json: read %v of %v", ports, places)
				}
				for _, p := range ports {
					if place, ok := places[p.Name]; !ok || p.Port != place+1 {
						t.Errorf("rawmidi.json: read %v of %v", p, places)
					}
				}
			} else {
				saveRawPorts(again, ports, log)
				kept(t, "rawmidi.json", jsonValues(t, read(t, note("rawmidi.json"))), jsonValues(t, read(t, again)))
			}
		})
	}
}

// usualPlace makes HIDI's usual directories, for its files and its notes,
// for the time of a test.
func usualPlace(t *testing.T) (root, state string) {
	t.Helper()
	home := t.TempDir()
	config, state := filepath.Join(home, "config"), filepath.Join(home, "state")
	if runtime.GOOS == "windows" {
		t.Setenv("AppData", config)
		t.Setenv("LocalAppData", state)
	} else {
		t.Setenv("XDG_CONFIG_HOME", config)
		t.Setenv("XDG_STATE_HOME", state)
	}
	root, state = filepath.Join(config, settings.DirName), filepath.Join(state, settings.DirName)
	for _, dir := range []string{root, state} {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	return root, state
}

func read(t *testing.T, file string) []byte {
	t.Helper()
	data, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	return data
}

func playedFile(release, profile string) string {
	return filepath.Join(release, "played", strings.TrimSuffix(profile, ".toml")+".txt")
}

// kept says which values of the file of a release have another value now,
// or none.
func kept(t *testing.T, file string, before, after map[string]string) {
	t.Helper()
	if len(before) == 0 {
		t.Errorf("%s: nothing in it", file)
	}
	for _, name := range slices.Sorted(maps.Keys(before)) {
		if after[name] != before[name] {
			t.Errorf("%s: %s is %q now and was %q", file, name, after[name], before[name])
		}
	}
}

func tomlValues(t *testing.T, data []byte) map[string]string {
	t.Helper()
	var v any
	if err := toml.Unmarshal(data, &v); err != nil {
		t.Fatal(err)
	}
	out := map[string]string{}
	values("", v, out)
	return out
}

func jsonValues(t *testing.T, data []byte) map[string]string {
	t.Helper()
	var v any
	if err := json.Unmarshal(data, &v); err != nil {
		t.Fatalf("%v in %s", err, data)
	}
	out := map[string]string{}
	values("", v, out)
	return out
}

// values lists every single value in v by the way to it.
func values(at string, v any, out map[string]string) {
	switch v := v.(type) {
	case map[string]any:
		for name, value := range v {
			values(at+"."+name, value, out)
		}
	case []any:
		for i, value := range v {
			values(fmt.Sprintf("%s[%d]", at, i), value, out)
		}
	default:
		out[at] = fmt.Sprint(v)
	}
}

// played moves every control of a profile once, in every layout, and lists
// what that sent: a line for a control, with the messages for each of its
// positions. What takes time, as a glide does, is given it, and of what is
// sent meanwhile only the last counts: how a value gets there may change.
func played(t *testing.T, p *config.Profile) string {
	t.Helper()
	made := p.For(playedControls())
	var text strings.Builder
	line := func(where string, b engine.Binding, turned bool) {
		eng, err := engine.New(made)
		if err != nil {
			t.Fatal(err)
		}
		now := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
		var out []midi.Message
		move := func(code control.Code, part string, value float64) {
			now = now.Add(time.Second)
			before := eng.State()
			out = eng.Handle(control.Event{Code: code, Part: part, Value: value, Time: now}, out[:0])
			list(&text, out)
			if s := eng.State(); s.Octave != before.Octave || s.Transpose != before.Transpose || s.Channel != before.Channel || s.Velocity != before.Velocity || s.Layout != before.Layout || s.Learning != before.Learning {
				fmt.Fprintf(&text, " (octave %d transpose %d channel %d velocity %d layout %q)", s.Octave, s.Transpose, s.Channel+1, s.Velocity, s.Layout)
			}
		}
		settle := func() {
			ticking, ok := any(eng).(interface {
				Tick(time.Time, []midi.Message) []midi.Message
			})
			if !ok {
				return // a version without anything that takes time
			}
			last := map[[3]uint8]midi.Message{}
			var order [][3]uint8
			for range 300 {
				now = now.Add(40 * time.Millisecond)
				for _, m := range ticking.Tick(now, nil) {
					at := [3]uint8{uint8(m.Kind), m.Channel, m.Index}
					if _, ok := last[at]; !ok {
						order = append(order, at)
					}
					last[at] = m
				}
			}
			for _, at := range order {
				fmt.Fprintf(&text, " ..%s", message(last[at]))
			}
		}
		fmt.Fprintf(&text, "%s", where)
		for _, m := range b.Source.Modifiers {
			fmt.Fprintf(&text, " %s+", m)
		}
		fmt.Fprintf(&text, " %s%s%s:", b.Source.Part, b.Source.Code, [...]string{"", "+", "-"}[b.Source.Range])
		if turned {
			text.WriteString(" (with the pointer)")
		}
		for _, m := range b.Source.Modifiers {
			move(m, b.Source.Part, 1)
		}
		positions := []float64{1, 0, 1, 0}
		if b.Source.Code.Kind == control.KindAxis {
			positions = []float64{0.5, 0.6, 0.8, 1, 0.5, 0.3, 0, 0.5, 0}
		}
		for i, value := range positions {
			fmt.Fprintf(&text, " |%g", value)
			move(b.Source.Code, b.Source.Part, value)
			if pointer, ok := any(eng).(interface {
				Turn(time.Time, float64, float64, []midi.Message) []midi.Message
			}); ok && turned && i == 0 {
				list(&text, pointer.Turn(now, 100, -200, nil))
			}
			settle()
		}
		text.WriteString("\n")
	}
	for _, b := range made.Global {
		line("[global]", b, false)
	}
	for _, layout := range made.Layouts {
		made.Defaults.Layout = layout.Name
		for _, b := range layout.Bindings {
			line(fmt.Sprintf("[%s]", layout.Name), b, false)
			if b.Source.Code.Kind != control.KindAxis {
				line(fmt.Sprintf("[%s]", layout.Name), b, true)
			}
		}
	}
	// A line with the pointer that says what the one without did says
	// nothing: only a key that grips a knob does something with it.
	var lines []string
	for l := range strings.Lines(text.String()) {
		l = strings.TrimRight(l, "\n")
		if plain := strings.Replace(l, " (with the pointer)", "", 1); plain != l && lines[len(lines)-1] == plain {
			continue
		}
		lines = append(lines, l)
	}
	return strings.Join(lines, "\n") + "\n"
}

// list writes messages, one that is repeated once and how often.
func list(text *strings.Builder, messages []midi.Message) {
	for i := 0; i < len(messages); {
		n := 1
		for i+n < len(messages) && message(messages[i+n]) == message(messages[i]) {
			n++
		}
		fmt.Fprintf(text, " %s", message(messages[i]))
		if n > 1 {
			fmt.Fprintf(text, " x%d", n)
		}
		i += n
	}
}

// message writes a message in this test's own words, which no change of
// HIDI's changes, with the values as MIDI 1.0 has them.
func message(m midi.Message) string {
	at := fmt.Sprintf("channel %d", m.Channel+1)
	switch m.Kind {
	case midi.KindNoteOn:
		return fmt.Sprintf("[on %d/%d %s]", m.Index, m.Value>>25, at)
	case midi.KindNoteOff:
		return fmt.Sprintf("[off %d %s]", m.Index, at)
	case midi.KindControlChange:
		return fmt.Sprintf("[cc%d=%d %s]", m.Index, m.Value>>25, at)
	case midi.KindProgramChange:
		return fmt.Sprintf("[program %d %s]", m.Index, at)
	case midi.KindPitchBend:
		return fmt.Sprintf("[bend %d %s]", int(m.Value>>18)-8192, at)
	}
	return fmt.Sprintf("[kind %d %d/%d %s]", m.Kind, m.Index, m.Value>>25, at)
}

// playedControls is what the device has that the profiles are played on,
// for those that have a rule for the controls they do not name.
func playedControls() []control.Input {
	var out []control.Input
	for n := range uint16(15) {
		out = append(out, control.Input{Code: control.Key(0x130 + n)})
	}
	for n := range uint16(6) {
		out = append(out, control.Input{Code: control.Axis(n)})
	}
	for n := range uint16(2) {
		out = append(out, control.Input{Code: control.Axis(0x10 + n), Hat: true})
	}
	return out
}

// TestWriteRelease writes the files of a release as this version does; see
// [releases].
func TestWriteRelease(t *testing.T) {
	version := os.Getenv("HIDI_WRITE_RELEASE")
	if version == "" {
		t.Skip("HIDI_WRITE_RELEASE names no version to write the files of")
	}
	to, err := filepath.Abs(filepath.Join(releases, version))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(to, "settings.toml")); err == nil {
		t.Fatalf("the files of %s are there; they are not to change", version)
	}
	root, state := usualPlace(t)
	pl := findPlace(root, "", true)
	if len(pl.problems) > 0 {
		t.Fatal(pl.problems)
	}
	s := pl.settings
	otherwise(t, "", reflect.ValueOf(&s).Elem())
	if wrong := s.Check(); len(wrong) > 0 {
		t.Fatalf("the settings with every value changed: %q", wrong)
	}
	if err := settings.Save(pl.paths.Settings, s); err != nil {
		t.Fatal(err)
	}
	writeNotes(t, state)

	for from, dir := range map[string]string{pl.paths.Factory: filepath.Join("profiles", "factory"), state: "state"} {
		if err := os.CopyFS(filepath.Join(to, dir), os.DirFS(from)); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(to, "settings.toml"), read(t, pl.paths.Settings), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(to, "played"), 0o755); err != nil {
		t.Fatal(err)
	}
	user := filepath.Join(to, "profiles", "user")
	files, err := os.ReadDir(user)
	if err != nil || len(files) == 0 {
		t.Fatalf("no profiles of the user's: %v", err)
	}
	for _, file := range files {
		p, err := config.Parse(read(t, filepath.Join(user, file.Name())))
		if err != nil {
			t.Fatalf("%s: %v", file.Name(), err)
		}
		if err := os.WriteFile(playedFile(to, file.Name()), []byte(played(t, p)), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	filepath.WalkDir(to, func(path string, d fs.DirEntry, err error) error {
		if err == nil && !d.IsDir() {
			os.Chmod(path, 0o644) // factory profiles are read-only
		}
		return err
	})
}

// otherwise gives every setting another value than HIDI comes with.
func otherwise(t *testing.T, at string, v reflect.Value) {
	t.Helper()
	texts := map[string]string{
		".Devices.Mode":        settings.Whitelist,
		".Lights.Address":      "192.0.2.1:6743",
		".Output.RawMIDIPorts": "manual",
	}
	lists := map[string]any{
		".Input.Toggle":          []control.Code{control.Key(88), control.Key(29)}, // F12, left Ctrl
		".Devices.List":          []string{"Keychron K2", "A \"quoted\" pad"},
		".Devices.ByModel":       []string{"gamepad"},
		".Output.Connect":        []string{"FLUID Synth"},
		".Output.NetworkConnect": []string{"studio.local", "192.0.2.5:5010"},
	}
	switch v.Kind() {
	case reflect.Struct:
		for i := range v.NumField() {
			otherwise(t, at+"."+v.Type().Field(i).Name, v.Field(i))
		}
	case reflect.Bool:
		v.SetBool(!v.Bool())
	case reflect.Int:
		v.SetInt(v.Int() + 5)
	case reflect.Uint8: // of a colour
		v.SetUint(v.Uint() ^ 0x15)
	case reflect.String:
		if texts[at] == "" {
			t.Fatalf("%s: no other value is known for it here", at)
		}
		v.SetString(texts[at])
	case reflect.Slice:
		if lists[at] == nil {
			t.Fatalf("%s: no other value is known for it here", at)
		}
		v.Set(reflect.ValueOf(lists[at]))
	default:
		t.Fatalf("%s: a kind of setting this test does not know", at)
	}
}

// writeNotes writes what HIDI notes for itself, with every choice there is.
func writeNotes(t *testing.T, state string) {
	t.Helper()
	log := slog.New(slog.DiscardHandler)
	w := &prefsWriter{path: filepath.Join(state, "devices.json"), log: log}
	w.save(map[string]instrument.Prefs{
		instrument.DeviceKey("Keychron K2", "keyboard", "usb-0000:00:14.0-1/input0"): {Off: true, Lights: instrument.LightsSimulated, RawPort: 3},
		instrument.DeviceKey("Pad \"odd\"", "gamepad", ""):                           {Lights: instrument.LightsOff, RawPort: output.RawNone},
	})
	w.wait()
	saveRawPorts(filepath.Join(state, "rawmidi.json"), []output.RawMemory{
		{RawDevice: output.RawDevice{Name: "Keychron K2", Type: "keyboard", Location: "usb-0000:00:14.0-1/input0"}, Port: 3},
		{RawDevice: output.RawDevice{Name: "Pad \"odd\"", Type: "gamepad"}, Port: 1, Lent: true},
	}, log)
	if err := (gui.State{
		ShowInput: []string{"a"}, ShowOutput: []string{"a", "b"}, HeldAsOneSeen: true,
		Position: &gui.Point{X: 40, Y: -30}, Size: &gui.Size{W: 1200, H: 800}, Maximized: true, NoPressChoice: true,
	}).Save(filepath.Join(state, "window.json")); err != nil {
		t.Fatal(err)
	}
}
