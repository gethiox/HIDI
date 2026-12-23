package gui

import (
	"fmt"
	"slices"
	"strconv"

	"github.com/gethiox/HIDI/internal/config"
	"github.com/gethiox/HIDI/internal/engine"
	"github.com/gethiox/HIDI/internal/ipc"
)

// Knobs returns the knobs of the profile, in its order.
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
			u.Role = d.RoleAt(layout, u.At)
			out = append(out, u)
		}
	}
	for _, l := range d.Profile.Engine.Layouts {
		add(l.Name, l.Bindings)
	}
	add("", d.Profile.Engine.Global)
	return out
}

// CanPlace reports whether a touchpad can place a knob where the finger
// is: it has two values, and neither is endless.
func CanPlace(k engine.Knob) bool { return k.XY && !k.AnyEndless() }

// fit makes what a control does with a knob one the knob allows: a knob
// of one value steps and turns up and down only; a knob with an endless
// value is not set; a value to set it to is one of the knob's.
func (k KnobKey) fit(knob engine.Knob) KnobKey {
	k.Name, k.XY = knob.Name, knob.XY
	switch {
	case knob.AnyEndless() && k.Role == engine.KnobSet:
		k.Role = engine.KnobGrip
	case !knob.XY && (k.Role == engine.KnobStep || k.Role == engine.KnobTurn) && (k.Direction == engine.DirectionLeft || k.Direction == engine.DirectionRight):
		k.Direction = engine.DirectionUp
	}
	if k.Role != engine.KnobGrip {
		k.Toggle = false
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
		if r.Kind != RoleKnob || r.Knob.Name != k.Name || knob.AllEndless() {
			*r = Role{Kind: RoleKnob, Shape: r.Shape, Section: r.Section}
		}
		r.Knob = k
	})
}

// partNamed reports whether a binding of another part of the device than
// the main one names a knob: the page shows none of those, and they are
// changed in the file.
func (d *ProfileDoc) partNamed(name string) bool {
	named := func(bindings []engine.Binding) bool {
		return slices.ContainsFunc(bindings, func(b engine.Binding) bool {
			a, ok := b.Action.(engine.KnobAction)
			return ok && a.Knob == name && b.Source.Part != ""
		})
	}
	for _, l := range d.Profile.Engine.Layouts {
		if named(l.Bindings) {
			return true
		}
	}
	return named(d.Profile.Engine.Global)
}

// errPartNamed says why a knob that partNamed reports is changed by hand.
func errPartNamed(name string) error {
	return fmt.Errorf("a control of another part of the device moves knob %q: %w", name, config.ErrNotEditable)
}

// usesSection is the section a control bound to a knob is written in.
func usesSection(u KnobUse) config.Section {
	if u.Layout == "" {
		return config.Global
	}
	return config.Bindings(u.Layout)
}

// PutKnob changes a knob of the profile, which is there by its name. The
// controls bound to it are fitted to it in the same change: a value they
// set stays where it was on the knob's travel, a way to step or turn
// the knob no longer has becomes one it has, and the keys of a knob whose
// every value is endless lose how they let go and glide, which it has none
// of. A knob that is no longer one a touchpad can place, of two values
// neither of them endless, is moved by the pointer as a mouse moves it.
func (d *ProfileDoc) PutKnob(k engine.Knob) error {
	if !CanPlace(k) {
		k.PointerInput = engine.PointerRelative
	}
	old, ok := d.knob(k.Name)
	if !ok {
		return fmt.Errorf("there is no knob %q", k.Name)
	}
	if d.partNamed(k.Name) {
		return errPartNamed(k.Name)
	}
	type refit struct {
		section    config.Section
		key, value string
	}
	var redo []refit
	for _, u := range d.KnobUses(k.Name) {
		role := u.Role
		was, err := role.value(u.At)
		if err != nil {
			return err
		}
		key := role.Knob
		for i := range 2 {
			from := i
			if !old.XY {
				from = 0 // one number sets both values
			}
			if p, err := config.KnobPlace(*old.Axis(from), key.Set[from]); err == nil {
				key.Set[i] = config.KnobValue(*k.Axis(i), p)
			}
		}
		role.Knob = key.fit(k)
		if k.AllEndless() {
			role.More = ""
		}
		now, err := role.value(u.At)
		if err != nil {
			return err
		}
		if now != was {
			redo = append(redo, refit{usesSection(u), u.At.Key(), now})
		}
	}
	return d.change(func(text []byte) ([]byte, error) {
		// The controls that change do nothing for a moment, in their
		// places: between the old knob and the new, what they do fits
		// neither.
		out := text
		var err error
		for _, r := range redo {
			if out, err = config.Set(out, r.section, r.key, strconv.Quote(engine.NothingName)); err != nil {
				return nil, err
			}
		}
		if out, err = config.PutKnob(out, k); err != nil {
			return nil, err
		}
		for _, r := range redo {
			if out, err = config.Set(out, r.section, r.key, r.value); err != nil {
				return nil, err
			}
		}
		return out, nil
	})
}

// LabelKnob gives a knob a name of the user's, or none: the name that the
// profile's keys go by stays.
func (d *ProfileDoc) LabelKnob(name, label string) error {
	return d.change(func(text []byte) ([]byte, error) { return config.LabelKnob(text, name, label) })
}

// MoveKnob moves a knob by some places among the knobs of the profile,
// which only show in another order then: every key goes by the name of its
// knob, and what a knob sends does not depend on the order.
func (d *ProfileDoc) MoveKnob(name string, by int) error {
	at := slices.IndexFunc(d.Knobs(), func(k engine.Knob) bool { return k.Name == name })
	if at < 0 {
		return fmt.Errorf("there is no knob %q", name)
	}
	return d.change(func(text []byte) ([]byte, error) { return config.MoveKnob(text, name, at+by) })
}

// NewKnob adds a virtual knob to the profile and returns its name:
// "vknob1" or the first number free, on the first controller no control
// sends and no knob has, from the modulation wheel on.
func (d *ProfileDoc) NewKnob() (string, error) {
	name := ""
	for n := 1; ; n++ {
		name = "vknob" + strconv.Itoa(n)
		if _, taken := d.knob(name); !taken {
			break
		}
	}
	k := engine.Knob{Name: name, X: engine.KnobAxis{Controller: d.FreeController(false)}}
	return name, d.change(func(text []byte) ([]byte, error) { return config.PutKnob(text, k) })
}

// FreeController returns the first controller, from the modulation wheel
// on, that no knob sends, nor any control unless shared says that it may
// be shared with controls, and that is not one of the controllers a
// channel takes for its modes.
// Two controls may well send one controller; a control that sends a
// knob's would move it behind the knob's back.
func (d *ProfileDoc) FreeController(shared bool) uint8 {
	used := d.usedControllers(!shared)
	for c := firstController; c <= 127; c++ {
		if !used[uint8(c)] && !config.ReservedController(uint8(c)) {
			return uint8(c)
		}
	}
	return firstController // where every one is taken
}

// usedControllers returns the controllers the profile sends: by a knob,
// and by a binding in any layout if controls says so.
func (d *ProfileDoc) usedControllers(controls bool) map[uint8]bool {
	used := map[uint8]bool{}
	for _, k := range d.Profile.Engine.Knobs {
		for i, a := range []engine.KnobAxis{k.X, k.Y} {
			if !a.PitchBend && (i == 0 || k.XY) {
				used[a.Controller] = true
			}
		}
	}
	if !controls {
		return used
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
	if d.partNamed(name) {
		return errPartNamed(name)
	}
	uses := d.KnobUses(name)
	return d.change(func(text []byte) ([]byte, error) {
		out := text
		var err error
		for _, u := range uses {
			if out, err = config.Remove(out, usesSection(u), u.At.Key()); err != nil {
				return nil, err
			}
		}
		return config.RemoveKnob(out, name)
	})
}

// firstController is the controller a control is given by the first click
// and a new knob, where it is free: the modulation wheel, which is what one
// most often wants to try.
const firstController = 1

// KnobNow returns what a knob of the profile sends now, as a device that
// plays with the profile in the file at path says: a controller for each
// of its values, X first, and live says that they come from the device.
// A value the device does not have yet, as the page has just given the
// knob, is not known until it does. Without a device, they stand where the
// knob starts. A running HIDI plays with the profile as the page shows it,
// saved or not. An endless value sends its turns and stands nowhere: it is
// never known.
func KnobNow(k engine.Knob, device *ipc.Instrument, path string) (now []ipc.Controller, live bool) {
	live = device != nil && device.ProfileFile == path
	axes := 1
	if k.XY {
		axes = 2
	}
	for i := range axes {
		a := k.Axis(i)
		// Where it starts, as the device also says of a knob that has
		// sent nothing.
		c := ipc.Controller{Bend: a.PitchBend, Number: int(a.Controller), Value: config.KnobValue(*a, a.Rest), Knob: k.Name, Y: i == 1}
		if live {
			if j := slices.IndexFunc(device.Controllers, func(d ipc.Controller) bool { return d.Knob == k.Name && d.Y == (i == 1) }); j >= 0 {
				c = device.Controllers[j]
			}
		}
		now = append(now, c)
	}
	return now, live
}
