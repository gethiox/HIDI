package config

import (
	"cmp"
	"fmt"
	"math"
	"slices"
	"time"

	"github.com/gethiox/HIDI/internal/engine"
)

// knobs reads the [vknobs] table: one table for each knob, by its name.
//
//	[vknobs.cutoff]
//	name = "Filter cutoff"
//	cc = 74
//	starts_at = 64
//	on_release = "returns"
//	glide = "150ms"
//
//	[vknobs.pad]
//	x = { cc = 74, output = "endless" }
//	y = { cc = 71, starts_at = 64, on_release = "returns" }
//	pointer_input = "absolute"
//
// The names are those of the profile page of the window. on_release,
// glide, output and encoding belong to each value; written for an XY knob
// as a whole they are those of both, unless a value says otherwise.
// pointer_input belongs to the knob: "relative", the default, has the
// pointer turn it by how far it moves, and "absolute" has a touchpad
// place an XY knob where the finger is. name is what the user calls the
// knob: the name of its table is what keys go by, and stays.
//
// The knobs come in the order of order, which is how the file has them
// ([knobNames]); those not in it, by their names behind the others. The
// order is for the window to show them in, and nothing else goes by it.
func (r *reader) knobs(t *table, order []string) []engine.Knob {
	names := make([]string, 0, len(t.values))
	for name := range t.values {
		names = append(names, name)
	}
	at := map[string]int{}
	for i, name := range order {
		at[name] = i - len(order) // below 0, which those not in it have
	}
	slices.SortFunc(names, func(a, b string) int { return cmp.Or(cmp.Compare(at[a], at[b]), cmp.Compare(a, b)) })
	var out []engine.Knob
	for _, name := range names {
		k, ok := r.knob(t.sub(name), name)
		if ok {
			out = append(out, k)
		}
	}
	return out
}

// sendKeys are how a value of a knob moves and lets go, which an XY knob
// may say for both its values at once.
var sendKeys = []string{"on_release", "glide", "output", "encoding"}

func (r *reader) knob(t *table, name string) (engine.Knob, bool) {
	before := len(r.errs)
	k := engine.Knob{Name: name, Label: t.str("name", "")}
	if t.values == nil {
		return k, false // reported by sub
	}
	if t.has("x") || t.has("y") {
		k.XY = true
		x, y := t.sub("x"), t.sub("y")
		if !t.has("x") || !t.has("y") {
			r.failf(t.where, "an XY knob has both x and y")
		}
		both := r.knobSend(t, knobSend{})
		k.X = r.knobAxis(x)
		k.Y = r.knobAxis(y)
		xs, ys := r.knobSend(x, both), r.knobSend(y, both)
		xs.put(&k.X)
		ys.put(&k.Y)
		if (t.has("on_release") || t.has("glide")) && xs.endless() && ys.endless() {
			r.failf(t.where, "on_release and glide are for a value that is not endless")
		}
		x.done(knobAxisKeys...)
		y.done(knobAxisKeys...)
		t.done(append([]string{"name", "x", "y", "pointer_input"}, sendKeys...)...)
	} else {
		k.X = r.knobAxis(t)
		r.knobSend(t, knobSend{}).put(&k.X)
		t.done(append([]string{"name", "pointer_input"}, knobAxisKeys...)...)
	}
	if t.has("pointer_input") {
		mode, err := engine.ParsePointerInput(t.str("pointer_input", ""))
		if err != nil {
			r.failf(t.where, "%v", err)
		}
		k.PointerInput = mode
	}
	return k, len(r.errs) == before
}

// knobAxisKeys are the settings of one value of a knob.
var knobAxisKeys = []string{"cc", "pitch_bend", "channel", "channel_offset", "starts_at", "centered", "on_release", "glide", "output", "encoding"}

// knobSend is how a value of a knob moves and lets go.
type knobSend struct {
	release  engine.Release
	glide    time.Duration
	encoding engine.Encoding
}

func (s knobSend) put(a *engine.KnobAxis) {
	a.Release, a.Glide, a.Encoding = s.release, s.glide, s.encoding
}

func (s knobSend) endless() bool { return s.encoding != engine.EncodingNone }

// knobSend reads how a value moves and lets go, where t says it, and
// otherwise as of says.
func (r *reader) knobSend(t *table, of knobSend) knobSend {
	s := of
	if t.values == nil {
		return s
	}
	if t.has("on_release") {
		s.release = r.release(t)
	}
	if t.has("glide") {
		s.glide = r.glide(t)
	}
	if t.has("output") {
		switch output := t.str("output", ""); output {
		case "absolute":
			s.encoding = engine.EncodingNone
		case "endless":
			s.encoding = engine.EncodingOffset
		default:
			r.failf(t.where, "output: unknown output %q; use absolute or endless", output)
		}
	}
	if t.has("encoding") {
		if s.encoding == engine.EncodingNone {
			r.failf(t.where, "encoding is for output = \"endless\"")
			return s
		}
		enc, err := engine.ParseEncoding(t.str("encoding", ""))
		if err != nil {
			r.failf(t.where, "%v", err)
		}
		s.encoding = enc
	}
	// How the knob as a whole lets go and glides is not for an endless
	// value, which has no place to rest at and turns without a glide,
	// unless it says so itself.
	if s.endless() {
		if !t.has("on_release") {
			s.release = engine.ReleaseUnset
		}
		if !t.has("glide") {
			s.glide = 0
		}
	}
	return s
}

// knobAxis reads what one value of a knob sends, and where it starts.
func (r *reader) knobAxis(t *table) engine.KnobAxis {
	var a engine.KnobAxis
	if t.values == nil {
		return a
	}
	a.Channel, a.ChannelOffset = t.channel(), uint8(t.integer("channel_offset", 0, 0, 15))
	switch {
	case t.has("cc") == t.has("pitch_bend"):
		r.failf(t.where, "a knob sends either cc or pitch_bend")
	case t.has("pitch_bend"):
		if !t.boolean("pitch_bend", true) {
			r.failf(t.where, "pitch_bend must be true")
		}
		if t.has("starts_at") || t.boolean("centered", false) {
			r.failf(t.where, "a pitch bend starts and rests in the middle, which is no bend")
		}
		a.PitchBend, a.Rest = true, 0.5
		return a
	}
	a.Controller = uint8(t.integer("cc", 0, 0, 127))
	if t.boolean("centered", false) {
		if t.has("starts_at") {
			r.failf(t.where, "a centered knob starts in the middle; set starts_at or centered, not both")
		}
		a.Rest = 0.5
		return a
	}
	a.Rest = float64(t.integer("starts_at", 0, 0, 127)) / 127
	return a
}

// release reads how a knob, or a key of one, lets go: on_release.
func (r *reader) release(t *table) engine.Release {
	switch release := t.str("on_release", ""); release {
	case "":
		return engine.ReleaseUnset
	case "stays":
		return engine.ReleaseStay
	case "returns":
		return engine.ReleaseReturn
	default:
		r.failf(t.where, "on_release: unknown %q; use stays or returns", release)
	}
	return engine.ReleaseUnset
}

// glide reads a glide, such as "150ms" or "1.5s".
func (r *reader) glide(t *table) time.Duration {
	text := t.str("glide", "")
	if text == "" {
		return 0
	}
	d, err := time.ParseDuration(text)
	if err != nil || d < 0 || d > engine.MaxGlide {
		r.failf(t.where, "glide %q is not a time from 0 to %v, such as \"150ms\"", text, engine.MaxGlide)
		return 0
	}
	return d
}

// knobAction reads a binding of a knob:
//
//	{ vknob = "cutoff" }                 the pointer turns it while held
//	{ vknob = "cutoff", grip = "toggle" } the pointer turns it from one press to the next
//	{ vknob = "cutoff", step = "up" }    a step each press
//	{ vknob = "cutoff", turn = "up" }    on while held, at an even speed
//	{ vknob = "cutoff", set = 0 }        to a value when pressed
//
// with on_release and glide for the key alone. The knobs are read before the
// bindings: set is 0 to 127 for a controller and -8192 to 8191 for a
// pitch bend, one number for every value of the knob or [x, y] for an XY
// knob.
func (r *reader) knobAction(at string, t *table) engine.KnobAction {
	a := engine.KnobAction{Knob: t.str("vknob", "")}
	roles := 0
	for _, key := range []string{"step", "turn", "set"} {
		if t.has(key) {
			roles++
		}
	}
	if roles > 1 {
		r.failf(at, "a knob's key either steps, turns or sets it")
	}
	direction := func(key string) {
		d, err := engine.ParseDirection(t.str(key, ""))
		if err != nil {
			r.failf(at, "%s: %v", key, err)
		}
		a.Direction = d
	}
	switch {
	case t.has("step"):
		a.Role = engine.KnobStep
		direction("step")
	case t.has("turn"):
		a.Role = engine.KnobTurn
		direction("turn")
	case t.has("set"):
		a.Role = engine.KnobSet
		a.Set = r.knobSet(at, a.Knob, t.values["set"])
	}
	if t.has("grip") {
		switch grip := t.str("grip", ""); {
		case roles > 0:
			r.failf(at, "grip is for a key that hands the knob to the pointer, not one that steps, turns or sets it")
		case grip == "toggle":
			a.Toggle = true
		case grip != "while_held":
			r.failf(at, "grip: unknown grip %q; use while_held or toggle", grip)
		}
	}
	a.Release = r.release(t)
	if t.has("glide") {
		a.Glide, a.OwnGlide = r.glide(t), true
	}
	return a
}

// knobSet reads where a key sets a knob, as places from 0 to 1.
func (r *reader) knobSet(at, name string, raw any) (set [2]float64) {
	k := r.knobDefs[name]
	if k == nil {
		return set // the engine says there is no such knob
	}
	values := []any{raw, raw}
	if list, isList := raw.([]any); isList {
		if !k.XY || len(list) != 2 {
			r.failf(at, "set is one number, or [x, y] for an XY knob")
			return set
		}
		values = list
	}
	axes := []*engine.KnobAxis{&k.X}
	if k.XY {
		axes = append(axes, &k.Y)
	}
	for i := range axes {
		v, ok := values[i].(int64)
		if !ok {
			r.failf(at, "set must be a whole number, not %s", describe(values[i]))
			return set
		}
		p, err := place(axes[i], v)
		if err != nil {
			r.failf(at, "set: %v", err)
			return set
		}
		set[i] = p
	}
	return set
}

// place turns a value as a profile writes it into a place from 0 to 1.
func place(a *engine.KnobAxis, v int64) (float64, error) {
	if a.PitchBend {
		switch {
		case v < -8192 || v > 8191:
			return 0, fmt.Errorf("%d is outside -8192 to 8191, the range of a pitch bend", v)
		case v < 0:
			return 0.5 + float64(v)/8192/2, nil
		}
		return 0.5 + float64(v)/8191/2, nil
	}
	if v < 0 || v > 127 {
		return 0, fmt.Errorf("%d is outside 0 to 127", v)
	}
	return float64(v) / 127, nil
}

// KnobValue turns a place from 0 to 1 into the value a profile writes for
// it: 0 to 127 for a controller, -8192 to 8191 for a pitch bend.
func KnobValue(a engine.KnobAxis, p float64) int {
	if a.PitchBend {
		if p < 0.5 {
			return int(math.Round((p - 0.5) * 2 * 8192))
		}
		return int(math.Round((p - 0.5) * 2 * 8191))
	}
	return int(math.Round(p * 127))
}

// KnobPlace turns a value as a profile writes it into a place from 0 to 1,
// or says why it is no value of the knob.
func KnobPlace(a engine.KnobAxis, v int) (float64, error) { return place(&a, int64(v)) }
