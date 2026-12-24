package settings

import (
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
)

// Every number may be at its limits and not beyond them, and a setting
// that is not as HIDI comes is read as it is written.
func TestLimits(t *testing.T) {
	for _, tt := range []struct {
		table, key string
		low, high  int
		get        func(Settings) int
	}{
		{"input", "learn_threshold", 1, MaxLearnThreshold, func(s Settings) int { return s.Input.LearnThreshold }},
		{"input", "hysteresis", 0, 100, func(s Settings) int { return s.Input.Hysteresis }},
		{"input", "velocity_step", 1, 127, func(s Settings) int { return s.Input.VelocityStep }},
		{"vknobs", "step_size", 1, MaxKnobStep, func(s Settings) int { return s.Knobs.StepSize }},
		{"vknobs", "turn_time", MinKnobTime, MaxKnobTime, func(s Settings) int { return s.Knobs.TurnTime }},
		{"vknobs", "pointer_travel", MinTravel, MaxTravel, func(s Settings) int { return s.Knobs.PointerTravel }},
		{"window", "scale", MinScale, MaxScale, func(s Settings) int { return s.Window.Scale }},
		{"window", "fps", 0, 1 << 20, func(s Settings) int { return s.Window.FPS }},
		{"window", "background_fps", 0, 1 << 20, func(s Settings) int { return s.Window.BackgroundFPS }},
	} {
		parse := func(v int) (Settings, error) {
			return Parse(fmt.Appendf(nil, "schema = 1\n[%s]\n%s = %d\n", tt.table, tt.key, v))
		}
		for _, v := range []int{tt.low, tt.high} {
			if s, err := parse(v); err != nil || tt.get(s) != v {
				t.Errorf("%s = %d: read as %d, %v", tt.key, v, tt.get(s), err)
			}
		}
		for _, v := range []int{tt.low - 1, tt.high + 1} {
			if tt.table == "window" && tt.key != "scale" && v > 0 {
				continue // has no upper limit
			}
			if _, err := parse(v); err == nil || !strings.Contains(err.Error(), tt.key) {
				t.Errorf("%s = %d: %v", tt.key, v, err)
			}
		}
	}
}

// Every switch there is, turned over from how HIDI comes, is written and
// read again: one that was forgotten where the file is read, or written,
// is found here.
func TestEverySwitch(t *testing.T) {
	n := 0
	var each func(v reflect.Value, name string, try func(reflect.Value, string))
	each = func(v reflect.Value, name string, try func(reflect.Value, string)) {
		for i := range v.NumField() {
			f, at := v.Field(i), name+"."+v.Type().Field(i).Name
			switch f.Kind() {
			case reflect.Struct:
				each(f, at, try)
			case reflect.Bool:
				try(f, at)
			}
		}
	}
	s, err := Parse(Default().Text())
	if err != nil {
		t.Fatal(err)
	}
	each(reflect.ValueOf(&s).Elem(), "Settings", func(f reflect.Value, name string) {
		n++
		f.SetBool(!f.Bool())
		got, err := Parse(s.Text())
		if err != nil || !reflect.DeepEqual(got, s) {
			t.Errorf("%s turned over: %v\nread    %+v\nwritten %+v", name, err, got, s)
		}
		f.SetBool(!f.Bool())
	})
	if n < 10 {
		t.Errorf("only %d switches were found", n)
	}
}

// Of several mistakes each is told, and what stands behind one is looked at.
func TestSeveralMistakes(t *testing.T) {
	_, err := Parse([]byte("schema = 1\n[input]\ntoggle = [\"KEY_NOPE\", \"KEY_NEVER\"]\n[lights.colours]\naaa = \"#ffffff\"\nnote = \"red\"\nzzz = \"#ffffff\"\n"))
	for _, want := range []string{"KEY_NOPE", "KEY_NEVER", "lights.colours.aaa", "lights.colours.zzz"} {
		if err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("no word of %s: %v", want, err)
		}
	}
	for text, want := range map[string]bool{"#0a0B0c": true, "0a0b0c1": false, "#0a0b0": false, "#0a0b0c0": false, "#0a0b0g": false, "": false} {
		if c, err := ParseColour(text); (err == nil) != want || want && FormatColour(c) != strings.ToLower(text) {
			t.Errorf("ParseColour(%q) = %v, %v", text, c, err)
		}
	}
	for address, want := range map[string]bool{"localhost:65535": true, "localhost:1": true, "localhost:65536": false, "localhost:0": false, ":6742": false, "localhost": false} {
		if _, err := Parse(fmt.Appendf(nil, "schema = 1\n[lights]\naddress = %q\n", address)); (err == nil) != want {
			t.Errorf("address %s: %v", address, err)
		}
	}
}

// Of the directory of factory profiles only profiles HIDI no longer has go,
// and that is told; settings that were removed stay away.
func TestPrepareTidiesFactoryProfiles(t *testing.T) {
	p := PathsIn(filepath.Join(t.TempDir(), "HIDI"))
	if _, err := Prepare(p, shipped); err != nil {
		t.Fatal(err)
	}
	old := filepath.Join(p.Factory, "old.toml")
	os.WriteFile(old, []byte("schema = 1\n"), 0o444)
	os.WriteFile(filepath.Join(p.Factory, "notes.txt"), nil, 0o644)
	os.Mkdir(filepath.Join(p.Factory, "dir.toml"), 0o755)
	os.Remove(p.Settings)
	report, err := Prepare(p, shipped)
	if err != nil || !slices.Equal(report.Removed, []string{old}) || len(report.Written)+len(report.Updated) != 0 {
		t.Errorf("tidied: %+v, %v", report, err)
	}
	if _, err := os.Stat(old); err == nil {
		t.Error("a profile HIDI does not have any more is still there")
	}
	for _, name := range []string{"notes.txt", "dir.toml", "keyboard.toml", "gamepad.toml"} {
		if _, err := os.Stat(filepath.Join(p.Factory, name)); err != nil {
			t.Error(err)
		}
	}
	if _, err := os.Stat(p.Settings); err == nil {
		t.Error("the settings that were removed are back")
	}
	if left, _ := filepath.Glob(filepath.Join(p.Factory, ".tmp-*")); len(left) != 0 {
		t.Errorf("left behind: %v", left)
	}
}
