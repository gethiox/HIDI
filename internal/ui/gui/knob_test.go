package gui

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/gethiox/HIDI/internal/control"
	"github.com/gethiox/HIDI/internal/engine"
)

// A controller or a pitch bend changed in the window keeps the options the
// window does not show: a latch, a value of its own and a glide; a key of
// a knob is shown and changed in the file only.
func TestProfileDocKeepsWhatItDoesNotShow(t *testing.T) {
	path := filepath.Join(t.TempDir(), "knobs.toml")
	if err := os.WriteFile(path, []byte(`schema = 1
name = "Knobs"

[knobs.cutoff]
cc = 74

[[layout]]
name = "Default"

[layout.bindings]
KEY_SPACE = { cc = 64, latch = true, value = 100, glide = "150ms" }
KEY_B = { pitch_bend = true, glide = "1s" }
KEY_C = { knob = "cutoff", turn = "up" }
`), 0o600); err != nil {
		t.Fatal(err)
	}
	doc, err := OpenProfile(path)
	if err != nil {
		t.Fatal(err)
	}
	layout := doc.Layouts()[0]
	space, b, c := control.Key(57), control.Key(48), control.Key(46)
	if err := doc.SetController(layout, space, 65, Shape{}); err != nil {
		t.Fatal(err)
	}
	if err := doc.SetBend(layout, b, Shape{}); err != nil {
		t.Fatal(err)
	}
	if r := doc.Role(layout, c); r.Kind != RoleOther || r.Text != "knob cutoff" {
		t.Errorf("the knob's key: %+v", r)
	}
	if err := doc.SetController(layout, c, 1, Shape{}); err != nil {
		t.Fatalf("a knob's key cannot become a controller: %v", err)
	}
	if err := doc.Save(); err != nil {
		t.Fatal(err)
	}
	again, err := OpenProfile(path)
	if err != nil {
		t.Fatal(err)
	}
	got := map[control.Code]engine.Action{}
	for _, bd := range again.Profile.Engine.Layouts[0].Bindings {
		got[bd.Source.Code] = bd.Action
	}
	if want := (engine.ControlChange{Controller: 65, Latch: true, Value: 100, Glide: 150 * time.Millisecond}); got[space] != want {
		t.Errorf("KEY_SPACE = %+v, want %+v", got[space], want)
	}
	if want := (engine.PitchBend{Glide: time.Second}); got[b] != want {
		t.Errorf("KEY_B = %+v, want %+v", got[b], want)
	}
	if want := (engine.ControlChange{Controller: 1}); got[c] != want {
		t.Errorf("KEY_C = %+v, want %+v", got[c], want)
	}
}
