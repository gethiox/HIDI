//go:build (linux || windows) && (amd64 || arm64) && !cgo && !headless

package gui

import (
	"fmt"
	"math"
	"strings"
	"time"

	rl "github.com/gen2brain/raylib-go/raylib"

	"github.com/gethiox/HIDI/internal/config"
	"github.com/gethiox/HIDI/internal/control"
	"github.com/gethiox/HIDI/internal/engine"
	"github.com/gethiox/HIDI/internal/ipc"
)

// knobDoes says what a control does with a knob, after the control's
// name: "grips virtual knob cutoff: the pointer turns it while held".
func knobDoes(k KnobKey) string {
	switch k.Role {
	case engine.KnobStep:
		return fmt.Sprintf("steps virtual knob %s %s: one step a press", k.Name, k.Direction)
	case engine.KnobTurn:
		return fmt.Sprintf("turns virtual knob %s %s while held", k.Name, k.Direction)
	case engine.KnobSet:
		if k.XY {
			return fmt.Sprintf("sets virtual knob %s to %d, %d", k.Name, k.Set[0], k.Set[1])
		}
		return fmt.Sprintf("sets virtual knob %s to %d", k.Name, k.Set[0])
	}
	if k.Toggle {
		return fmt.Sprintf("grips virtual knob %s: the pointer turns it from one press to the next", k.Name)
	}
	return fmt.Sprintf("grips virtual knob %s: the pointer turns it while held", k.Name)
}

// newKnobLabel is the button that adds a knob to the profile.
const newKnobLabel = "New virtual knob"

// controlType names the row of what a control does with its knob.
const controlType = "control type"

// chosenIndent is where the rows of the chosen control begin, right of
// their names, the longest of which is controlType.
func (w *window) chosenIndent() float32 {
	return max(70, width(w.sans, controlType, sizeText)+12)
}

// editKnobKey draws the rows that bind the chosen control to a knob: the
// knobs of the profile and a new one, and for a control bound to one what
// it does with it. What the knob does not allow is greyed out, and a value
// to set it to is shown also while the control does not set it.
func (w *window) editKnobKey(e *editor, at Spot, role Role, x, y, inner float32) float32 {
	indent := w.chosenIndent()
	w.text(w.sans, "vknob", x, y+3, sizeText, col(colFaint))
	row := newFlow(x+indent, x+inner, y, chipH+6, 6)
	knobs := e.doc.Knobs()
	for _, k := range knobs {
		cx, cy := row.put(w.chipWidth(k.Name))
		if w.capChip(k.Name, role.Kind == RoleKnob && role.Knob.Name == k.Name, w.caps().knob, cx, cy) {
			// Another knob is moved the same way, as far as it can be.
			key := KnobKey{Name: k.Name}
			if role.Kind == RoleKnob {
				key = role.Knob
				key.Name = k.Name
			}
			e.try(e.doc.SetKnobAt(e.layout, at, key))
		}
	}
	cx, cy := row.put(w.buttonWidth(newKnobLabel))
	if hit, _ := w.button(newKnobLabel, cx, cy-2); hit {
		name, err := e.doc.NewKnob()
		if err == nil {
			err = e.doc.SetKnobAt(e.layout, at, KnobKey{Name: name})
		}
		e.try(err)
	}
	y = row.y + chipH + 14
	if role.Kind != RoleKnob {
		return y
	}
	knob, ok := e.doc.knob(role.Knob.Name)
	if !ok {
		return y
	}
	// What the control does with it.
	w.text(w.sans, controlType, x, y+3, sizeText, col(colFaint))
	row = newFlow(x+indent, x+inner, y, chipH+6, 6)
	type choice struct {
		label string
		key   KnobKey
		can   bool
	}
	k := role.Knob
	choices := []choice{{"with the pointer", KnobKey{Name: k.Name, Role: engine.KnobGrip}, true}}
	ways := []engine.Direction{engine.DirectionUp, engine.DirectionDown}
	if knob.XY {
		ways = append(ways, engine.DirectionLeft, engine.DirectionRight)
	}
	for _, d := range ways {
		choices = append(choices, choice{"step " + steps[d], KnobKey{Name: k.Name, Role: engine.KnobStep, Direction: d}, true})
	}
	for _, d := range ways {
		choices = append(choices, choice{"turn " + arrows[d], KnobKey{Name: k.Name, Role: engine.KnobTurn, Direction: d}, true})
	}
	// Set where the knob has it, last: an endless value has no value to
	// be set to.
	rests := [2]int{config.KnobValue(knob.X, knob.X.Rest), config.KnobValue(knob.Y, knob.Y.Rest)}
	set := k
	set.Role = engine.KnobSet
	if k.Role != engine.KnobSet {
		set.Set = rests
	}
	choices = append(choices, choice{"set", set, !anyEndless(knob)})
	for n, c := range choices {
		moves := k.Role == engine.KnobStep || k.Role == engine.KnobTurn
		on := k.Role == c.key.Role && (!moves || k.Direction == c.key.Direction)
		cx, cy := row.put(w.chipWidth(c.label))
		done := w.grey(!c.can)
		if w.chip(c.label, on, cx, cy) && !on {
			e.try(e.doc.SetKnobAt(e.layout, at, c.key))
		}
		done(rl.NewRectangle(cx, cy, w.chipWidth(c.label), chipH))
		if n > 0 {
			continue
		}
		// How the pointer grips it: while the control is held, or from
		// one press to the next; shown while the control does
		// something else as well, greyed out.
		gripping := k.Role == engine.KnobGrip
		for _, g := range []struct {
			label  string
			toggle bool
		}{{"while held", false}, {"toggle", true}} {
			cx, cy := row.put(w.chipWidth(g.label))
			done := w.grey(!gripping)
			if w.subChip(g.label, gripping && k.Toggle == g.toggle, cx, cy) && gripping && k.Toggle != g.toggle {
				next := k
				next.Toggle = g.toggle
				e.try(e.doc.SetKnobAt(e.layout, at, next))
			}
			done(rl.NewRectangle(cx, cy, w.chipWidth(g.label), chipH))
		}
	}
	// Where a setting control puts it, as a profile writes it; shown
	// while the control does something else as well, greyed out.
	setting := k.Role == engine.KnobSet
	axes := []engine.KnobAxis{knob.X}
	if knob.XY {
		axes = append(axes, knob.Y)
	}
	for i, a := range axes {
		spec := numberSpec{lo: 0, hi: 127, whole: true}
		if a.PitchBend {
			spec = numberSpec{lo: -8192, hi: 8191, whole: true}
		}
		label := "to"
		if knob.XY {
			label = []string{"x", "y"}[i]
		}
		value := rests[i]
		if setting {
			value = k.Set[i]
		}
		need := w.stepperWidth(label, "")
		cx, cy := row.put(need + 8)
		done := w.grey(!setting)
		delta, typed, ok, end := w.stepper(fmt.Sprintf("knob set %d %s %s", i, e.layout, at.Key()), label, float64(value), spec, cx+8, cy-2)
		done(rl.NewRectangle(cx+8, cy-3, end-cx-8, 26))
		next := k
		switch {
		case !setting:
		case ok:
			next.Set[i] = int(typed)
		case delta != 0:
			step := 1
			if a.PitchBend {
				step = 512
			}
			next.Set[i] = min(max(k.Set[i]+delta*step, int(spec.lo)), int(spec.hi))
		}
		if next != k {
			e.try(e.doc.SetKnobAt(e.layout, at, next))
		}
	}
	y = row.y + chipH + 10
	line := "The virtual knob's own settings, and every control it is controlled by, are under Virtual Knobs below."
	w.text(w.sans, fit(w.sans, line, sizeText-1, inner), x, y, sizeText-1, col(colFaint))
	return y + 24
}

// encodings are the ways an endless value sends its turns, as the page
// offers them.
var encodings = []engine.Encoding{engine.EncodingOffset, engine.EncodingTwos, engine.EncodingSigned}

// editKnobs draws the knobs of the profile: what each value sends and
// where it starts, whether it is endless, how it lets go and glides, and
// the controls that move the knob, lit while held.
func (w *window) editKnobs(e *editor, device *ipc.Instrument, x, y, inner float32) float32 {
	knobs := e.doc.Knobs()
	y += 8
	rl.DrawRectangleRec(rl.NewRectangle(x, y, inner, 1), col(colPanelEdge))
	y += 12
	const head = "Virtual Knobs"
	w.text(w.bold, head, x, y, sizeName, col(colText))
	about := "HIDI keeps them: keys step, turn and set them, the pointer turns one while a key grips it."
	if len(knobs) == 0 {
		about = "None yet. A virtual knob is a controller or the pitch bend HIDI keeps: keys step, turn and set it, the pointer turns it while a key grips it."
	}
	ax := x + width(w.bold, head, sizeName) + 14
	if hit, _ := w.button(newKnobLabel, x+inner-w.buttonWidth(newKnobLabel), y-2); hit {
		_, err := e.doc.NewKnob()
		e.try(err)
	}
	w.text(w.sans, fit(w.sans, about, sizeText, x+inner-w.buttonWidth(newKnobLabel)-14-ax), ax, y+3, sizeText, col(colFaint))
	y += 34
	for _, k := range knobs {
		y = w.editKnob(e, k, device, x, y, inner)
	}
	return y
}

// Where the parts of a knob's rows stand: the names of the rows, and what
// they hold.
const (
	knobLabelX = 12
	knobRowX   = 112
	knobRowH   = 32
)

// editKnob draws one knob of the profile.
func (w *window) editKnob(e *editor, k engine.Knob, device *ipc.Instrument, x, y, inner float32) float32 {
	put := func(next engine.Knob) { e.try(e.doc.PutKnob(next)) }
	// Its name, how many values it has, and taking it out.
	rl.DrawRectangleRec(rl.NewRectangle(x, y+2, 4, 20), col(colKnob))
	w.text(w.bold, k.Name, x+knobLabelX, y+1, sizeName, col(colText))
	remove := "Remove"
	row := newFlow(x+knobLabelX+max(width(w.bold, k.Name, sizeName)+14, 90), x+inner-w.buttonWidth(remove)-12, y, chipH+6, 6)
	for _, kind := range []struct {
		label string
		xy    bool
	}{{"single value", false}, {"XY", true}} {
		cx, cy := row.put(w.chipWidth(kind.label))
		if w.chip(kind.label, k.XY == kind.xy, cx, cy) && k.XY != kind.xy {
			next := k
			next.XY = kind.xy
			if kind.xy {
				// The Y on the controller after the X's, or the
				// first one where X bends the pitch; it moves
				// and lets go as X does, as far as it can.
				next.Y = k.X
				next.Y.ChannelOffset = 0
				next.Y.Controller = nextController(k.X.Controller)
				if k.X.PitchBend {
					next.Y = engine.KnobAxis{Controller: e.doc.FreeController(false), Release: k.X.Release, Glide: k.X.Glide}
				}
			}
			put(next)
		}
	}
	// How the pointer moves it while a control grips it: relative, by
	// how far it moves, or absolute, where the finger is on a touchpad,
	// for a knob of two values that are not endless. A touchpad that
	// tells where the finger is is needed for that: without one nothing
	// moves the knob.
	can := CanPlace(k)
	const pointerType = "pointer input type"
	lx, ly := row.put(width(w.sans, pointerType, sizeText) + 10)
	w.text(w.sans, pointerType, lx+10, ly+3, sizeText, col(colFaint))
	for _, m := range []struct {
		label string
		mode  engine.PointerInput
	}{{"relative", engine.PointerRelative}, {"absolute", engine.PointerAbsolute}} {
		cx, cy := row.put(w.chipWidth(m.label))
		r := rl.NewRectangle(cx, cy, w.chipWidth(m.label), chipH)
		w.hint(r, touchHints[m.mode])
		done := w.grey(!can && m.mode == engine.PointerAbsolute)
		if w.subChip(m.label, k.PointerInput == m.mode, cx, cy) && k.PointerInput != m.mode && (can || m.mode == engine.PointerRelative) {
			next := k
			next.PointerInput = m.mode
			put(next)
		}
		done(r)
	}
	if k.PointerInput == engine.PointerAbsolute && !w.touchpad {
		const missing = "no supported devices detected"
		room := row.right - row.x
		if room < 120 {
			row.put(room + 1) // on a line of its own
			room = row.right - row.x
		}
		wx, wy := row.put(room)
		text := fit(w.sans, missing, sizeText-1, room)
		w.text(w.sans, text, wx, wy+4, sizeText-1, col(colInvalid))
	}
	if hit, _ := w.button(remove, x+inner-w.buttonWidth(remove), y-2); hit {
		e.try(e.doc.RemoveKnob(k.Name))
	}
	y = row.y + chipH + 12

	// What each value sends and where it starts, and how it moves and
	// lets go: two rows each. A knob of one value has the room of the
	// second all the same, so that nothing below moves as it changes.
	names := []string{"sends"}
	if k.XY {
		names = []string{"x sends", "y sends"}
	}
	for i := range 2 {
		if i < len(names) {
			w.text(w.sans, names[i], x+knobLabelX, y+5, sizeText, col(colFaint))
			w.editSend(e, k, i, x+knobRowX, y, put)
		}
		y += 2*knobRowH + 6
	}

	// Where it stands now, as the device that plays with the profile
	// says; the line is there for every knob, so that nothing below it
	// moves as a device comes and goes.
	w.text(w.sans, "now", x+knobLabelX, y+3, sizeText, col(colFaint))
	now, live := KnobNow(k, device, e.doc.Path)
	valueW := width(w.mono, "+100%", axisSize)
	labelW := float32(0)
	if k.XY {
		labelW = width(w.mono, "x", axisSize) + 8
	}
	// One bar for each value, side by side, as wide as half the room at
	// most; an endless value stands nowhere.
	cell := min((inner-knobRowX-20)/2, 320)
	for i, c := range now {
		cx := x + knobRowX + float32(i)*(cell+20)
		if k.XY {
			w.text(w.mono, []string{"x", "y"}[i], cx, y+3, axisSize, col(colKnob))
		}
		if axisOf(&k, i).Encoding != engine.EncodingNone {
			about := "endless: sends how far it turns"
			w.text(w.sans, fit(w.sans, about, sizeText-1, cell-labelW), cx+labelW, y+3, sizeText-1, col(colFaint))
			continue
		}
		// The white line is where the value starts and rests, as the
		// page has it now; the bar and the number are what was sent.
		start := axisOf(&k, i).Rest
		if axisOf(&k, i).PitchBend {
			start = 0.5
		}
		w.drawLevelMark(c, start, cx+labelW, y, cell-labelW-8-valueW, valueW, colKnob)
	}
	if !live {
		about := "where it starts: no device plays with this profile"
		ax := x + knobRowX + 2*(cell+20)
		w.text(w.sans, fit(w.sans, about, sizeText-1, x+inner-ax), ax, y+3, sizeText-1, col(colFaint))
	}
	y += 30

	// The controls it is controlled by, each with its layout, lit while
	// held: there to be seen, not chosen.
	uses := e.doc.KnobUses(k.Name)
	held := liveOf(device)
	w.text(w.sans, "controlled by", x+knobLabelX, y+3, sizeText, col(colFaint))
	row = newFlow(x+knobRowX, x+inner, y, chipH+6, 6)
	if len(uses) == 0 {
		w.text(w.sans, "no control yet: choose one above, and this virtual knob in its vknob row", x+knobRowX, y+3, sizeText, col(colFaint))
	}
	for _, u := range uses {
		where := u.Layout
		if where == "" {
			where = "every layout"
		}
		label := where + ": " + u.At.Key() + " " + knobRoleWord(u.Role.Knob)
		cx, cy := row.put(w.chipWidth(label))
		w.drawUse(label, spotDown(held, u.At), cx, cy)
	}
	return row.y + chipH + 22
}

// touchHints say what the ways the pointer moves a knob do, for the
// pointer resting on them.
var touchHints = map[engine.PointerInput]string{
	engine.PointerRelative: "Relative: moving the mouse or a finger turns the knob.",
	engine.PointerAbsolute: "Absolute: the finger's place on a touchpad sets the knob. Touchpads only.",
}

// sendHints say what the choices of a knob's value do, for the pointer
// resting on them.
var sendHints = map[string]string{
	"absolute": "Absolute: the virtual knob sends where it stands, 0 to 127, or the pitch bend's place. It has two ends and stops at them.",
	"endless":  "Endless: the virtual knob sends how far it was turned, as an endless encoder does, not where it stands: it has no ends. For a synthesizer whose controller takes relative turns; written as one of the three ways beside.",
	"offset":   "Offset (binary offset): 64 is no turn; 65 is one step up, 63 one down, and so on. The most common way.",
	"twos":     "Two's complement: 0 is no turn; 1 is one step up, 127 one down, 126 two down, and so on.",
	"signed":   "Signed bit: 0 is no turn; 1 is one step up, 65 one down, 66 two down: the top bit says down.",
}

// editSend draws the two rows of one value of a knob, at x, y: what it
// sends, the pitch bend or a controller, and where a controller starts;
// then whether it is endless, how it lets go and how it glides. What does
// not apply as things are is greyed out where it stands: a controller's
// settings while it bends the pitch, a start while it starts in the
// middle, letting go and gliding while it is endless.
func (w *window) editSend(e *editor, k engine.Knob, i int, x, y float32, put func(engine.Knob)) {
	key := fmt.Sprintf("knob %s %d ", k.Name, i)
	a := *axisOf(&k, i)
	change := func(f func(a *engine.KnobAxis)) {
		next := k
		f(axisOf(&next, i))
		put(next)
	}
	bend := a.PitchBend
	endless := a.Encoding != engine.EncodingNone
	centered := bend || a.Rest == 0.5
	spec := numberSpec{lo: 0, hi: 127, whole: true}

	// The first row: the pitch bend or a controller, one or the other.
	bx := x
	for _, c := range []struct {
		label string
		bend  bool
	}{{"pitch bend", true}, {"controller", false}} {
		if w.chip(c.label, bend == c.bend, bx, y+2) && bend != c.bend {
			change(func(a *engine.KnobAxis) {
				// How it lets go and glides stays; a pitch bend is
				// not endless and starts in the middle.
				was := *a
				*a = engine.KnobAxis{PitchBend: true, Rest: 0.5, Release: was.Release, Glide: was.Glide, ChannelOffset: was.ChannelOffset}
				if !c.bend {
					*a = engine.KnobAxis{Controller: e.doc.FreeController(false), Release: was.Release, Glide: was.Glide, ChannelOffset: was.ChannelOffset}
				}
			})
		}
		bx += w.chipWidth(c.label) + 6
	}
	bx += 14
	// The controller's settings, greyed out while it bends the pitch:
	// no controller, as a control's own shows none, and the middle it
	// would start in.
	number := float64(a.Controller)
	if bend {
		number = math.NaN()
	}
	done := w.grey(bend)
	from := bx
	delta, typed, ok, end := w.stepper(key+"cc", "cc", number, spec, bx, y)
	if !bend && (ok || delta != 0) {
		n := int(typed)
		if !ok {
			n = min(max(int(a.Controller)+delta, 0), 127)
		}
		change(func(a *engine.KnobAxis) { a.Controller = uint8(n) })
	}
	bx = end + 18
	done(rl.NewRectangle(from, y-1, end-from, 26))

	// Where it starts, and comes back to: the middle, or where it says.
	done = w.grey(bend || endless)
	from = bx
	w.text(w.sans, "centered", bx, y+5, sizeText, col(colFaint))
	bx += width(w.sans, "centered", sizeText) + 8
	if w.pill(centered, bx, y+2) && !bend && !endless {
		change(func(a *engine.KnobAxis) {
			a.Rest = 0
			if !centered {
				a.Rest = 0.5
			}
		})
	}
	bx += 40
	done(rl.NewRectangle(from, y-1, bx-from, 26))
	bx += 18
	done = w.grey(centered || endless)
	from = bx
	start := float64(config.KnobValue(a, a.Rest))
	if bend {
		start = 64 // the middle, as a controller has it
	}
	delta, typed, ok, end = w.stepper(key+"start", "starts at", start, spec, bx, y)
	if !centered && !endless && (ok || delta != 0) {
		v := typed
		if !ok {
			v = min(max(start+float64(delta), 0), 127)
		}
		change(func(a *engine.KnobAxis) { a.Rest = v / 127 })
	}
	done(rl.NewRectangle(from, y-1, end-from, 26))

	// The second row: absolute or endless, and how an endless one
	// writes its turns; how it lets go, and how it glides.
	y += knobRowH
	bx = x
	for _, c := range []struct {
		label   string
		endless bool
	}{{"absolute", false}, {"endless", true}} {
		w.hint(rl.NewRectangle(bx, y+2, w.chipWidth(c.label), chipH), sendHints[c.label])
		done := w.grey(c.endless && bend) // a pitch bend has an end on both sides
		if w.chip(c.label, endless == c.endless, bx, y+2) && endless != c.endless && !(c.endless && bend) {
			change(func(a *engine.KnobAxis) {
				a.Encoding = engine.EncodingNone
				if c.endless {
					// It turns without a glide, and has no
					// place to rest at.
					a.Encoding, a.Release, a.Glide = engine.EncodingOffset, engine.ReleaseUnset, 0
				}
			})
		}
		done(rl.NewRectangle(bx, y+2, w.chipWidth(c.label), chipH))
		bx += w.chipWidth(c.label) + 6
	}
	bx += 8
	done = w.grey(!endless)
	from = bx
	for _, enc := range encodings {
		w.hint(rl.NewRectangle(bx, y+2, w.chipWidth(enc.String()), chipH), sendHints[enc.String()])
		if w.subChip(enc.String(), a.Encoding == enc, bx, y+2) && endless && a.Encoding != enc {
			change(func(a *engine.KnobAxis) { a.Encoding = enc })
		}
		bx += w.chipWidth(enc.String()) + 6
	}
	done(rl.NewRectangle(from, y+2, bx-6-from, chipH))
	bx += 18

	done = w.grey(endless)
	from = bx
	w.text(w.sans, "on release", bx, y+3, sizeText, col(colFaint))
	bx += width(w.sans, "on release", sizeText) + 8
	rest := a.Release == engine.ReleaseReturn
	for _, r := range []struct {
		label string
		rest  bool
	}{{"stays", false}, {"returns", true}} {
		if w.subChip(r.label, rest == r.rest && !endless, bx, y+2) && rest != r.rest && !endless {
			change(func(a *engine.KnobAxis) {
				a.Release = engine.ReleaseUnset
				if r.rest {
					a.Release = engine.ReleaseReturn
				}
			})
		}
		bx += w.chipWidth(r.label) + 6
	}
	bx += 12
	ms := float64(a.Glide / time.Millisecond)
	glideSpec := numberSpec{lo: 0, hi: float64(engine.MaxGlide / time.Millisecond), whole: true, unit: "ms"}
	delta, typed, ok, end = w.stepper(key+"glide", "glides", ms, glideSpec, bx, y)
	if !endless && (ok || delta != 0) {
		v := typed
		if !ok {
			v = stepTo(ms, delta, 50, glideSpec.lo, glideSpec.hi)
		}
		change(func(a *engine.KnobAxis) { a.Glide = time.Duration(v) * time.Millisecond })
	}
	done(rl.NewRectangle(from, y-1, end-from, 26))
}

// knobRoleWord says what a control does with a knob in a word or two.
func knobRoleWord(k KnobKey) string {
	switch k.Role {
	case engine.KnobStep:
		return "step " + steps[k.Direction]
	case engine.KnobTurn:
		return "turn " + arrows[k.Direction]
	case engine.KnobSet:
		if k.XY {
			return fmt.Sprintf("set %d, %d", k.Set[0], k.Set[1])
		}
		return fmt.Sprintf("set %d", k.Set[0])
	}
	if k.Toggle {
		return "grip toggle"
	}
	return "grip"
}

// drawUse draws a tag that stands for a control of the device, lit as
// pressed while it is held down. It is only to be seen: nothing happens
// on a click.
func (w *window) drawUse(label string, down bool, x, y float32) {
	r := rl.NewRectangle(x, y, w.chipWidth(label), chipH)
	rl.DrawRectangleRounded(r, 0.4, 6, col(colPanel))
	rl.DrawRectangleRoundedLinesEx(r, 0.4, 6, w.hair(), col(colPanelEdge))
	if down {
		rl.DrawRectangleRounded(r, 0.4, 6, rl.NewColor(255, 255, 255, 70))
		rl.DrawRectangleRoundedLinesEx(r, 0.4, 6, 2, col(w.pressed()))
	}
	w.text(w.mono, label, x+7, y+3, sizeMono, col(colText))
}

// spotDown reports whether a spot's key is held down, with the keys of
// its combination.
func spotDown(now live, at Spot) bool {
	if at.Half != engine.RangeWhole || !now.down[at.Code] {
		return false
	}
	if at.With == "" {
		return true
	}
	for _, name := range strings.Split(at.With, "+") {
		if code, err := control.ParseCode(name); err != nil || !now.down[code] {
			return false
		}
	}
	return true
}
