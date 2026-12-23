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
// name, the knob being called title: "grips virtual knob cutoff: the
// pointer turns it while held".
func knobDoes(k KnobKey, title string) string {
	switch k.Role {
	case engine.KnobStep:
		return fmt.Sprintf("steps virtual knob %s %s: one step a press", title, k.Direction)
	case engine.KnobTurn:
		return fmt.Sprintf("turns virtual knob %s %s while held", title, k.Direction)
	case engine.KnobSet:
		if k.XY {
			return fmt.Sprintf("sets virtual knob %s to %d, %d", title, k.Set[0], k.Set[1])
		}
		return fmt.Sprintf("sets virtual knob %s to %d", title, k.Set[0])
	}
	if k.Toggle {
		return fmt.Sprintf("grips virtual knob %s: the pointer turns it from one press to the next", title)
	}
	return fmt.Sprintf("grips virtual knob %s: the pointer turns it while held", title)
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
		cx, cy := row.put(w.chipWidth(k.Title()))
		if w.capChip(k.Title(), role.Kind == RoleKnob && role.Knob.Name == k.Name, w.caps().knob, cx, cy) {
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
	choices = append(choices, choice{"set", set, !knob.AnyEndless()})
	moves := k.Role == engine.KnobStep || k.Role == engine.KnobTurn
	items := make([]segment, len(choices))
	for i, c := range choices {
		on := k.Role == c.key.Role && (!moves || k.Direction == c.key.Direction)
		items[i] = segment{label: c.label, on: on, off: !c.can}
	}
	mx, my := row.put(w.segmentsWidth(segmentLabels(items)...))
	if i, _ := w.segments(items, mainChoice, mx, my); i >= 0 && !items[i].on {
		e.try(e.doc.SetKnobAt(e.layout, at, choices[i].key))
	}
	// How the pointer grips it: while the control is held, or from one
	// press to the next; shown while the control does something else as
	// well, greyed out.
	gripping := k.Role == engine.KnobGrip
	grips := []segment{{label: "while held", on: gripping && !k.Toggle}, {label: "toggle", on: gripping && k.Toggle}}
	gw := w.segmentsWidth(segmentLabels(grips)...)
	gx, gy := row.put(gw)
	done := w.grey(!gripping)
	if i, _ := w.segments(grips, detailChoice, gx, gy); i >= 0 && gripping && !grips[i].on {
		next := k
		next.Toggle = i == 1
		e.try(e.doc.SetKnobAt(e.layout, at, next))
	}
	done(rl.NewRectangle(gx, gy, gw, chipH))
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
	// What is clicked acts on a knob by its name, never by its place in
	// the list: a click may change the list.
	tops := make([]float32, len(knobs)+1)
	at, by := 0, 0
	for i, k := range knobs {
		tops[i] = y
		var moved int
		y, moved = w.editKnob(e, k, i > 0, i < len(knobs)-1, device, x, y, inner)
		if moved != 0 {
			at, by = i, moved
		}
	}
	tops[len(knobs)] = y
	if by != 0 {
		// The page moves along, so that the knob, and the button that
		// moves it, stay under the pointer.
		past := at + by
		e.scroll.Jump(float32(by) * (tops[past+1] - tops[past]))
	}
	return y
}

// editKnobTitle draws what a knob is called, and the button that changes
// it: the name the profile's keys go by, which stays as it is, and behind it
// the one the user gives the knob, which is typed in its place. It returns
// where it ends.
func (w *window) editKnobTitle(e *editor, k engine.Knob, x, y float32) float32 {
	name := w.typingOf("knob name " + k.Name)
	if e.renaming == k.Name && !name.on {
		e.renaming = "" // ended, by a key or by a click elsewhere
	}
	if e.renaming != k.Name {
		w.text(w.bold, k.Title(), x, y+1, sizeName, col(colText))
		hit, end := w.dimButton("Rename", !e.doc.ReadOnly, x+width(w.bold, k.Title(), sizeName)+12, y-2)
		if hit {
			e.renaming = k.Name
			name.start(k.Label)
			name.drawn = true // it is, from the next frame on
		}
		return end
	}
	w.text(w.bold, k.Name+":", x, y+1, sizeName, col(colText))
	r := rl.NewRectangle(x+width(w.bold, k.Name+":", sizeName)+8, y-2, 260, 24)
	done := rl.NewRectangle(r.X+r.Width+6, r.Y, w.buttonWidth("Done"), 24)
	valid := func(s string) bool { return engine.ValidKnobLabel(strings.TrimSpace(s)) }
	typed := k.Label
	look := fieldLook{hint: "a name of yours, or none", rules: fieldRules{most: engine.MaxKnobLabel}, valid: valid, with: []rl.Rectangle{done}}
	_, ended := w.field(name, r, &typed, look)
	if hit, _ := w.button("Done", done.X, done.Y); hit && name.on && valid(name.text()) {
		typed, ended = name.text(), accepted
		name.on = false
	}
	if ended != typingOn {
		e.renaming = ""
	}
	if label := strings.TrimSpace(typed); ended == accepted && label != k.Label {
		e.try(e.doc.LabelKnob(k.Name, label))
	}
	return done.X + done.Width
}

// Where the parts of a knob's rows stand: the names of the rows, and what
// they hold.
const (
	knobLabelX = 12
	knobRowX   = 112
	knobRowH   = 32
	// knobHeadRoom is the least room beside a knob's name for the
	// choices that stand there.
	knobHeadRoom = 330
)

// editKnob draws one knob of the profile; up and down say whether it can be
// moved past the one before it and after it. It returns where the knob ends,
// and by how many places it was moved.
func (w *window) editKnob(e *editor, k engine.Knob, up, down bool, device *ipc.Instrument, x, y, inner float32) (end float32, moved int) {
	put := func(next engine.Knob) { e.try(e.doc.PutKnob(next)) }
	top := y
	// Its name, how many values it has, and moving it and taking it out,
	// at the right.
	rl.DrawRectangleRec(rl.NewRectangle(x, y+2, 4, 20), col(colKnob))
	const (
		remove = "Remove"
		before = "▲"
		after  = "▼"
	)
	tools := x + inner - w.buttonWidth(remove) - w.buttonWidth(before) - w.buttonWidth(after) - 12
	left := w.editKnobTitle(e, k, x+knobLabelX, y) + 14
	if tools-12-left < knobHeadRoom {
		// A long name has the line for itself.
		left, y = x+knobLabelX, y+chipH+8
	}
	row := newFlow(left, tools-12, y, chipH+6, 6)
	kinds := []segment{{label: "single value", on: !k.XY}, {label: "XY", on: k.XY}}
	kx, ky := row.put(w.segmentsWidth(segmentLabels(kinds)...))
	if i, _ := w.segments(kinds, mainChoice, kx, ky); i >= 0 && !kinds[i].on {
		next := k
		next.XY = i == 1
		if next.XY {
			// The Y on the controller after the X's, or the first
			// one where X bends the pitch; it moves and lets go as
			// X does, as far as it can.
			next.Y = k.X
			next.Y.Controller = nextController(k.X.Controller)
			if k.X.PitchBend {
				next.Y = engine.KnobAxis{Controller: e.doc.FreeController(false), Channel: k.X.Channel, Release: k.X.Release, Glide: k.X.Glide}
			}
		}
		put(next)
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
	modes := []engine.PointerInput{engine.PointerRelative, engine.PointerAbsolute}
	pointers := []segment{
		{label: "relative", on: k.PointerInput == engine.PointerRelative, hint: touchHints[engine.PointerRelative]},
		{label: "absolute", on: k.PointerInput == engine.PointerAbsolute, off: !can, hint: touchHints[engine.PointerAbsolute]},
	}
	px, py := row.put(w.segmentsWidth(segmentLabels(pointers)...))
	if i, _ := w.segments(pointers, detailChoice, px, py); i >= 0 && !pointers[i].on {
		next := k
		next.PointerInput = modes[i]
		put(next)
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
	moveUp, bx := w.dimButton(before, up && !e.doc.ReadOnly, tools, top-2)
	moveDown, bx := w.dimButton(after, down && !e.doc.ReadOnly, bx+4, top-2)
	out, _ := w.button(remove, bx+8, top-2)
	switch {
	case moveUp:
		moved = -1
	case moveDown:
		moved = 1
	case out:
		e.try(e.doc.RemoveKnob(k.Name))
	}
	if moved != 0 {
		err := e.doc.MoveKnob(k.Name, moved)
		e.try(err)
		if err != nil {
			moved = 0
		}
	}
	y = row.y + chipH + 12

	// What each value sends and where it starts, how it moves and lets
	// go, and the channel it is sent on: three rows each.
	names := []string{"sends"}
	if k.XY {
		names = []string{"x sends", "y sends"}
	}
	for i, name := range names {
		w.text(w.sans, name, x+knobLabelX, y+5, sizeText, col(colFaint))
		w.editSend(e, k, i, x+knobRowX, y, put)
		y += 3*knobRowH + 6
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
		if k.Axis(i).Endless() {
			about := "endless: sends how far it turns"
			w.text(w.sans, fit(w.sans, about, sizeText-1, cell-labelW), cx+labelW, y+3, sizeText-1, col(colFaint))
			continue
		}
		// The white line is where the value starts and rests, as the
		// page has it now; the bar and the number are what was sent.
		start := k.Axis(i).Rest
		if k.Axis(i).PitchBend {
			start = 0.5
		}
		w.drawLevelMark(c, start, cx+labelW, y, cell-labelW-8-valueW, valueW, colKnob)
	}
	if !live {
		about := "where it starts: no device plays with this profile"
		ax := x + knobRowX + float32(len(now))*(cell+20)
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
	return row.y + chipH + 22, moved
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

// notEndless is the hint of "endless" while the finger on a touchpad sets
// the values.
const notEndless = "Endless is not for a virtual knob whose pointer input type is absolute: the finger's place says where it stands, not how far it was turned. Choose relative first."

// editSend draws the three rows of one value of a knob, at x, y: what it
// sends, the pitch bend or a controller, and where a controller starts;
// then whether it is endless, how it lets go and how it glides; then its
// channel. What does
// not apply as things are is greyed out where it stands: a controller's
// settings while it bends the pitch, a start while it starts in the
// middle, letting go and gliding while it is endless.
func (w *window) editSend(e *editor, k engine.Knob, axis int, x, y float32, put func(engine.Knob)) {
	key := fmt.Sprintf("knob %s %d ", k.Name, axis)
	a := *k.Axis(axis)
	change := func(f func(a *engine.KnobAxis)) {
		next := k
		f(next.Axis(axis))
		put(next)
	}
	bend := a.PitchBend
	endless := a.Encoding != engine.EncodingNone
	placed := k.PointerInput == engine.PointerAbsolute
	centered := bend || a.Rest == 0.5
	spec := numberSpec{lo: 0, hi: 127, whole: true}

	// The first row: the pitch bend or a controller, one or the other.
	sends := []segment{{label: "pitch bend", on: bend}, {label: "controller", on: !bend}}
	i, bx := w.segments(sends, mainChoice, x, y+2)
	if i >= 0 && !sends[i].on {
		change(func(a *engine.KnobAxis) {
			// How it lets go and glides stays; a pitch bend is not
			// endless and starts in the middle.
			was := *a
			*a = engine.KnobAxis{PitchBend: true, Rest: 0.5, Release: was.Release, Glide: was.Glide, Channel: was.Channel, ChannelOffset: was.ChannelOffset}
			if i == 1 {
				*a = engine.KnobAxis{Controller: e.doc.FreeController(false), Release: was.Release, Glide: was.Glide, Channel: was.Channel, ChannelOffset: was.ChannelOffset}
			}
		})
	}
	bx += 20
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
		start = math.NaN() // no controller, no value of one to start at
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
	kinds := []segment{
		{label: "absolute", on: !endless, hint: sendHints["absolute"]},
		// A pitch bend has an end on both sides, and so has a touchpad.
		{label: "endless", on: endless, off: bend || placed, hint: sendHints["endless"]},
	}
	switch {
	case bend:
		kinds[1].hint = "Endless is not for the pitch bend, which has an end on both sides."
	case placed:
		kinds[1].hint = notEndless
	}
	i, bx = w.segments(kinds, mainChoice, x, y+2)
	if i >= 0 && !kinds[i].on {
		change(func(a *engine.KnobAxis) {
			a.Encoding = engine.EncodingNone
			if i == 1 {
				// It turns without a glide, and has no place to
				// rest at.
				a.Encoding, a.Release, a.Glide = engine.EncodingOffset, engine.ReleaseUnset, 0
			}
		})
	}
	bx += 8
	done = w.grey(!endless)
	ways := make([]segment, len(encodings))
	for n, enc := range encodings {
		ways[n] = segment{label: enc.String(), on: a.Encoding == enc, hint: sendHints[enc.String()]}
	}
	from = bx
	i, bx = w.segments(ways, detailChoice, bx, y+2)
	if i >= 0 && endless && !ways[i].on {
		change(func(a *engine.KnobAxis) { a.Encoding = encodings[i] })
	}
	done(rl.NewRectangle(from, y+2, bx-from, chipH))
	bx += 24

	done = w.grey(endless)
	from = bx
	w.text(w.sans, "on release", bx, y+3, sizeText, col(colFaint))
	bx += width(w.sans, "on release", sizeText) + 8
	rest := a.Release == engine.ReleaseReturn
	releases := []segment{{label: "stays", on: !rest && !endless}, {label: "returns", on: rest && !endless}}
	i, bx = w.segments(releases, detailChoice, bx, y+2)
	if i >= 0 && !endless && !releases[i].on {
		change(func(a *engine.KnobAxis) {
			a.Release = engine.ReleaseUnset
			if i == 1 {
				a.Release = engine.ReleaseReturn
			}
		})
	}
	bx += 18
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

	// The third row: the channel.
	y += knobRowH
	w.text(w.sans, "channel", x, y+5, sizeText, col(colFaint))
	if channel, ok := w.channelChoice(key+"channel", a.Channel, e.doc.PlaysOn(a.Channel, a.ChannelOffset), x+width(w.sans, "channel", sizeText)+10, y); ok {
		change(func(a *engine.KnobAxis) { a.Channel, a.ChannelOffset = channel, 0 })
	}
}

// channelHints say what the choices of a channel do, for the pointer
// resting on them.
var channelHints = [2]string{
	"Instrument's: sent on the channel the instrument is on, and moves with it as the channel is changed.",
	"Fixed: always sent on this channel, whatever channel the instrument is on.",
}

// channelChoice draws the choice between the instrument's channel and a
// fixed one, which own is, 1 to 16, or 0 for none, with the field of the
// fixed channel behind it, greyed out while there is none. now is the
// channel played on as things are, which is the one a fixed channel begins
// with. It reports the channel chosen, if one was.
func (w *window) channelChoice(name string, own, now uint8, x, y float32) (chosen uint8, ok bool) {
	choices := []segment{{label: "instrument's", on: own == 0, hint: channelHints[0]}, {label: "fixed", on: own != 0, hint: channelHints[1]}}
	i, end := w.segments(choices, detailChoice, x, y+2)
	switch {
	case i == 0 && own != 0:
		return 0, true
	case i == 1 && own == 0:
		return now, true
	}
	value := math.NaN()
	if own != 0 {
		value = float64(own)
	}
	from := end + 10
	done := w.grey(own == 0)
	delta, typed, took, end := w.stepper(name, "", value, numberSpec{lo: 1, hi: 16, whole: true}, from, y)
	done(rl.NewRectangle(from, y-1, end-from, 26))
	switch {
	case own == 0:
	case took:
		return uint8(typed), true
	case delta != 0:
		next := min(max(int(own)+delta, 1), 16)
		return uint8(next), next != int(own)
	}
	return 0, false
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
	for name := range strings.SplitSeq(at.With, "+") {
		if code, err := control.ParseCode(name); err != nil || !now.down[code] {
			return false
		}
	}
	return true
}
