package gui

import (
	"fmt"
	"slices"
	"strconv"

	"github.com/gethiox/HIDI/internal/config"
	"github.com/gethiox/HIDI/internal/engine"
)

// Knobs returns the knobs of the profile, in the order of their names.
func (d *ProfileDoc) Knobs() []engine.Knob { return d.Profile.Engine.Knobs }

// knob returns the knob of a name.
func (d *ProfileDoc) knob(name string) (engine.Knob, bool) {
	i := slices.IndexFunc(d.Profile.Engine.Knobs, func(k engine.Knob) bool { return k.Name == name })
	if i < 0 {
		return engine.Knob{}, false
	}
	return d.Profile.Engine.Knobs[i], true
}

// KnobUse is a control bound to a knob, in a layout or, with Layout empty,
// in [global].
type KnobUse struct {
	Layout string
	At     Spot
	Role   Role
}

// KnobUses returns the controls bound to a knob, layout by layout, in the
// order the file has them.
func (d *ProfileDoc) KnobUses(name string) []KnobUse {
	var out []KnobUse
	add := func(layout string, bindings []engine.Binding) {
		for _, b := range bindings {
			a, ok := b.Action.(engine.KnobAction)
			if !ok || a.Knob != name || b.Source.Part != "" {
				continue
			}
			u := KnobUse{Layout: layout, At: Spot{Code: b.Source.Code, Half: b.Source.Range, With: withOf(b.Source.Modifiers)}}
			u.Role.take(a, d.Profile.Engine.Knobs)
			out = append(out, u)
		}
	}
	for _, l := range d.Profile.Engine.Layouts {
		add(l.Name, l.Bindings)
	}
	add("", d.Profile.Engine.Global)
	return out
}

// fit makes what a control does with a knob one the knob allows: an XY
// knob does not swell and a knob of one value turns up and down only; an
// endless knob is neither set nor swelled; a value to set it to is one of
// the knob's.
func (k KnobKey) fit(knob engine.Knob) KnobKey {
	k.Name, k.XY = knob.Name, knob.XY
	switch {
	case knob.Encoding != engine.EncodingNone && (k.Role == engine.KnobSet || k.Role == engine.KnobSwell):
		k.Role = engine.KnobGrip
	case knob.XY && k.Role == engine.KnobSwell:
		k.Role = engine.KnobGrip
	case !knob.XY && k.Role == engine.KnobTurn && (k.Direction == engine.DirectionLeft || k.Direction == engine.DirectionRight):
		k.Direction = engine.DirectionUp
	}
	axes := []engine.KnobAxis{knob.X, knob.Y}
	for i, a := range axes {
		if _, err := config.KnobPlace(a, k.Set[i]); err != nil || i == 1 && !knob.XY {
			k.Set[i] = config.KnobValue(a, a.Rest)
		}
	}
	if !knob.XY {
		k.Set[1] = 0
	}
	return k
}

// SetKnobAt makes a spot move a knob as k says, fitted to what the knob
// allows. A control that moved another knob, or nothing, starts afresh:
// what it said of how it lets go and how it glides was for the other.
func (d *ProfileDoc) SetKnobAt(layout string, at Spot, k KnobKey) error {
	knob, ok := d.knob(k.Name)
	if !ok {
		return fmt.Errorf("there is no knob %q", k.Name)
	}
	k = k.fit(knob)
	return d.PutAt(layout, at, func(r *Role) {
		if r.Kind != RoleKnob || r.Knob.Name != k.Name || knob.Encoding != engine.EncodingNone {
			*r = Role{Kind: RoleKnob, Shape: r.Shape, Section: r.Section}
		}
		r.Knob = k
	})
}

// PutKnob changes a knob of the profile, which is there by its name.
func (d *ProfileDoc) PutKnob(k engine.Knob) error {
	if _, ok := d.knob(k.Name); !ok {
		return fmt.Errorf("there is no knob %q", k.Name)
	}
	return d.change(func(text []byte) ([]byte, error) { return config.PutKnob(text, k) })
}

// NewKnob adds a knob to the profile and returns its name: "knob1" or the
// first number free, on the first controller no control sends and no knob
// has, from the modulation wheel on.
func (d *ProfileDoc) NewKnob() (string, error) {
	name := ""
	for n := 1; ; n++ {
		name = "knob" + strconv.Itoa(n)
		if _, taken := d.knob(name); !taken {
			break
		}
	}
	used := d.usedControllers()
	controller := uint8(firstController) // where every one is taken
	for c := firstController; c <= 127; c++ {
		if !used[uint8(c)] && !config.ReservedController(uint8(c)) {
			controller = uint8(c)
			break
		}
	}
	k := engine.Knob{Name: name, X: engine.KnobAxis{Controller: controller}}
	return name, d.change(func(text []byte) ([]byte, error) { return config.PutKnob(text, k) })
}

// usedControllers returns the controllers the profile sends: by a binding
// in any layout or by a knob.
func (d *ProfileDoc) usedControllers() map[uint8]bool {
	used := map[uint8]bool{}
	for _, k := range d.Profile.Engine.Knobs {
		for i, a := range []engine.KnobAxis{k.X, k.Y} {
			if !a.PitchBend && (i == 0 || k.XY) {
				used[a.Controller] = true
			}
		}
	}
	add := func(bindings []engine.Binding) {
		for _, b := range bindings {
			if cc, ok := b.Action.(engine.ControlChange); ok {
				used[cc.Controller] = true
			}
		}
	}
	for _, l := range d.Profile.Engine.Layouts {
		add(l.Bindings)
	}
	add(d.Profile.Engine.Global)
	return used
}

// RemoveKnob takes a knob out of the profile, and the lines that bind
// controls to it: those controls do nothing, or what the profile's rule
// gives them.
func (d *ProfileDoc) RemoveKnob(name string) error {
	if _, ok := d.knob(name); !ok {
		return nil
	}
	uses := d.KnobUses(name)
	return d.change(func(text []byte) ([]byte, error) {
		out := text
		var err error
		for _, u := range uses {
			section := config.Bindings(u.Layout)
			if u.Layout == "" {
				section = config.Global
			}
			if out, err = config.Remove(out, section, u.At.Key()); err != nil {
				return nil, err
			}
		}
		return config.RemoveKnob(out, name)
	})
}

// firstController is the controller a control is given by the first click,
// and a new knob where it is free: the modulation wheel, which is what one
// most often wants to try.
const firstController = 1
