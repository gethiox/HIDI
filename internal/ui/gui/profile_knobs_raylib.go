//go:build (linux || windows) && (amd64 || arm64) && !cgo && !headless

package gui

import (
	"fmt"
	"strings"
	"time"

	rl "github.com/gen2brain/raylib-go/raylib"

	"github.com/gethiox/HIDI/internal/config"
	"github.com/gethiox/HIDI/internal/control"
	"github.com/gethiox/HIDI/internal/engine"
	"github.com/gethiox/HIDI/internal/ipc"
)

// knobDoes says what a control does with a knob, after the control's
// name: "grips knob cutoff: the pointer turns it while held".
func knobDoes(k KnobKey) string {
	switch k.Role {
	case engine.KnobTurn:
		return fmt.Sprintf("turns knob %s %s: a step when tapped, on while held", k.Name, k.Direction)
	case engine.KnobSet:
		if k.XY {
			return fmt.Sprintf("sets knob %s to %d, %d", k.Name, k.Set[0], k.Set[1])
		}
		return fmt.Sprintf("sets knob %s to %d", k.Name, k.Set[0])
	case engine.KnobSwell:
		return fmt.Sprintf("swells knob %s: up while held, back when let go", k.Name)
	}
	return fmt.Sprintf("grips knob %s: the pointer turns it while held", k.Name)
}

// editKnobKey draws the rows that bind the chosen control to a knob: the
// knobs of the profile and a new one, and for a control bound to one what
// it does with it.
func (w *window) editKnobKey(e *editor, at Spot, role Role, x, y, inner float32) float32 {
	w.text(w.sans, "knob", x, y+3, sizeText, col(colFaint))
	row := newFlow(x+70, x+inner, y, chipH+6, 6)
	knobs := e.doc.Knobs()
	for _, k := range knobs {
		cx, cy := row.put(w.chipWidth(k.Name))
		if w.chip(k.Name, role.Kind == RoleKnob && role.Knob.Name == k.Name, cx, cy) {
			// Another knob is moved the same way, as far as it can be.
			key := KnobKey{Name: k.Name}
			if role.Kind == RoleKnob {
				key = role.Knob
				key.Name = k.Name
			}
			e.try(e.doc.SetKnobAt(e.layout, at, key))
		}
	}
	label := "New knob"
	cx, cy := row.put(w.buttonWidth(label))
	if hit, _ := w.button(label, cx, cy-2); hit {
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
	w.text(w.sans, "moves it", x, y+3, sizeText, col(colFaint))
	row = newFlow(x+70, x+inner, y, chipH+6, 6)
	type choice struct {
		label string
		key   KnobKey
	}
	k := role.Knob
	choices := []choice{{"with the pointer", KnobKey{Name: k.Name, Role: engine.KnobGrip}}}
	ways := []engine.Direction{engine.DirectionUp, engine.DirectionDown}
	if knob.XY {
		ways = append(ways, engine.DirectionLeft, engine.DirectionRight)
	}
	for _, d := range ways {
		choices = append(choices, choice{"turn " + arrows[d], KnobKey{Name: k.Name, Role: engine.KnobTurn, Direction: d}})
	}
	endless := knob.Encoding != engine.EncodingNone
	if !endless {
		set := k
		set.Role = engine.KnobSet
		if k.Role != engine.KnobSet {
			set.Set = [2]int{config.KnobValue(knob.X, knob.X.Rest), config.KnobValue(knob.Y, knob.Y.Rest)}
		}
		choices = append(choices, choice{"set", set})
		if !knob.XY {
			choices = append(choices, choice{"swell", KnobKey{Name: k.Name, Role: engine.KnobSwell}})
		}
	}
	for _, c := range choices {
		on := k.Role == c.key.Role && (k.Role != engine.KnobTurn || k.Direction == c.key.Direction)
		cx, cy := row.put(w.chipWidth(c.label))
		if w.chip(c.label, on, cx, cy) && !on {
			e.try(e.doc.SetKnobAt(e.layout, at, c.key))
		}
	}
	// Where a setting control puts it, as a profile writes it.
	if k.Role == engine.KnobSet {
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
			need := w.stepperWidth(label, "")
			cx, cy := row.put(need + 8)
			delta, typed, ok, _ := w.stepper(fmt.Sprintf("knob set %d %s %s", i, e.layout, at.Key()), label, float64(k.Set[i]), spec, cx+8, cy-2)
			next := k
			switch {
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
	}
	y = row.y + chipH + 10
	line := "The knob's own settings, and every control that moves it, are under Knobs below."
	w.text(w.sans, fit(w.sans, line, sizeText-1, inner), x, y, sizeText-1, col(colFaint))
	return y + 24
}

// encodings are the ways an endless knob sends its turns, as the page
// offers them.
var encodings = []engine.Encoding{engine.EncodingOffset, engine.EncodingTwos, engine.EncodingSigned}

// editKnobs draws the knobs of the profile: what each sends and where it
// starts, how it lets go and glides, whether it is endless, and the
// controls that move it, which choose themselves when clicked.
func (w *window) editKnobs(e *editor, device *ipc.Instrument, x, y, inner float32) float32 {
	knobs := e.doc.Knobs()
	y += 8
	rl.DrawRectangleRec(rl.NewRectangle(x, y, inner, 1), col(colPanelEdge))
	y += 12
	w.text(w.bold, "Knobs", x, y, sizeName, col(colText))
	about := "HIDI keeps them: keys turn, set and swell them, the pointer turns one while a key grips it."
	if len(knobs) == 0 {
		about = "None yet. A knob is a controller or the pitch bend HIDI keeps: keys turn, set and swell it, the pointer turns it while a key grips it."
	}
	ax := x + width(w.bold, "Knobs", sizeName) + 14
	label := "New knob"
	if hit, _ := w.button(label, x+inner-w.buttonWidth(label), y-2); hit {
		_, err := e.doc.NewKnob()
		e.try(err)
	}
	w.text(w.sans, fit(w.sans, about, sizeText, x+inner-w.buttonWidth(label)-14-ax), ax, y+3, sizeText, col(colFaint))
	y += 34
	for _, k := range knobs {
		y = w.editKnob(e, k, device, x, y, inner)
	}
	return y
}

// editKnob draws one knob of the profile.
func (w *window) editKnob(e *editor, k engine.Knob, device *ipc.Instrument, x, y, inner float32) float32 {
	put := func(next engine.Knob) { e.try(e.doc.PutKnob(next)) }
	key := "knob " + k.Name + " "
	// Its name, how many values it has, and taking it out.
	rl.DrawRectangleRec(rl.NewRectangle(x, y+2, 4, 20), col(colKnob))
	w.text(w.bold, k.Name, x+12, y+1, sizeName, col(colText))
	row := newFlow(x+12+max(width(w.bold, k.Name, sizeName)+14, 90), x+inner, y, chipH+6, 6)
	for _, kind := range []struct {
		label string
		xy    bool
	}{{"one value", false}, {"XY", true}} {
		cx, cy := row.put(w.chipWidth(kind.label))
		if w.chip(kind.label, k.XY == kind.xy, cx, cy) && k.XY != kind.xy {
			next := k
			next.XY = kind.xy
			if kind.xy {
				// The Y on the controller after the X's, or the
				// first one where X bends the pitch.
				next.Y = engine.KnobAxis{Controller: nextController(k.X.Controller), Rest: k.X.Rest}
				if k.X.PitchBend {
					next.Y = engine.KnobAxis{Controller: e.doc.FreeController(false)}
				}
			}
			put(next)
		}
	}
	row.put(10)
	// Endless: sends how far it turned, in one of three ways.
	endless := k.Encoding != engine.EncodingNone
	pitch := k.X.PitchBend || k.XY && k.Y.PitchBend
	for _, out := range []struct {
		label string
		enc   engine.Encoding
	}{{"absolute", engine.EncodingNone}, {"endless", engine.EncodingOffset}} {
		if out.enc != engine.EncodingNone && pitch {
			continue // a pitch bend has an end on both sides
		}
		cx, cy := row.put(w.chipWidth(out.label))
		if w.chip(out.label, endless == (out.enc != engine.EncodingNone), cx, cy) && endless != (out.enc != engine.EncodingNone) {
			next := k
			next.Encoding = out.enc
			if out.enc != engine.EncodingNone {
				next.Release, next.Glide = engine.ReleaseUnset, 0
			}
			put(next)
		}
	}
	if endless {
		for _, enc := range encodings {
			cx, cy := row.put(w.chipWidth(enc.String()))
			if w.chip(enc.String(), k.Encoding == enc, cx, cy) && k.Encoding != enc {
				next := k
				next.Encoding = enc
				put(next)
			}
		}
	}
	remove := "Remove"
	if hit, _ := w.button(remove, x+inner-w.buttonWidth(remove), y-2); hit {
		e.try(e.doc.RemoveKnob(k.Name))
	}
	y = row.y + chipH + 12

	// What each value sends, and where it starts.
	axes := []*engine.KnobAxis{&k.X}
	names := []string{"sends"}
	if k.XY {
		axes = append(axes, &k.Y)
		names = []string{"x sends", "y sends"}
	}
	for i, a := range axes {
		w.text(w.sans, names[i], x+12, y+5, sizeText, col(colFaint))
		bx := x + 82
		spec := numberSpec{lo: 0, hi: 127, whole: true}
		if a.PitchBend {
			if hit, end := w.button("controller", bx, y); hit {
				next := k
				*axisOf(&next, i) = engine.KnobAxis{Controller: e.doc.FreeController(false)}
				put(next)
			} else {
				bx = end + 8
			}
			w.text(w.mono, "the pitch bend, from the middle", bx, y+6, sizeMono, col(colText))
		} else {
			delta, typed, ok, end := w.stepper(key+fmt.Sprintf("cc %d", i), "cc", float64(a.Controller), spec, bx, y)
			if ok || delta != 0 {
				next := k
				n := int(typed)
				if !ok {
					n = min(max(int(a.Controller)+delta, 0), 127)
				}
				axisOf(&next, i).Controller = uint8(n)
				put(next)
			}
			bx = end + 18
			if endless {
				y += 32
				continue // it has no place to start at
			}
			// Where it starts, and comes back to: an end, or the
			// middle.
			centered := a.Rest == 0.5
			w.text(w.sans, "centred", bx, y+5, sizeText, col(colFaint))
			bx += width(w.sans, "centred", sizeText) + 8
			if w.pill(centered, bx, y+2) {
				next := k
				axisOf(&next, i).Rest = 0
				if !centered {
					axisOf(&next, i).Rest = 0.5
				}
				put(next)
			}
			bx += 60
			startAt := bx
			if !centered {
				start := float64(config.KnobValue(*a, a.Rest))
				delta, typed, ok, _ := w.stepper(key+fmt.Sprintf("start %d", i), "starts at", start, spec, bx, y)
				if ok || delta != 0 {
					v := typed
					if !ok {
						v = min(max(start+float64(delta), 0), 127)
					}
					next := k
					axisOf(&next, i).Rest = v / 127
					put(next)
				}
			}
			// In one place, whether the start is shown or not.
			bx = startAt + w.stepperWidth("starts at", "") + 18
			if hit, _ := w.button("pitch bend", bx, y); hit {
				next := k
				*axisOf(&next, i) = engine.KnobAxis{PitchBend: true, Rest: 0.5}
				put(next)
			}
		}
		y += 32
	}
	if !k.XY {
		// The room of the Y of an XY knob.
		w.text(w.sans, "one value: XY would give it a second, sent here", x+82, y+5, sizeText, col(colFaint))
		y += 32
	}

	// Where it stands now, as the device that plays with the profile
	// says; the line is there for every knob, so that nothing below it
	// moves as a device comes and goes.
	w.text(w.sans, "now", x+12, y+3, sizeText, col(colFaint))
	if now, live := KnobNow(k, device, e.doc.Path); len(now) == 0 {
		w.text(w.sans, "sends how far it turns, and stands nowhere", x+82, y+3, sizeText, col(colFaint))
	} else {
		valueW := width(w.mono, "+100%", axisSize)
		labelW := float32(0)
		if k.XY {
			labelW = width(w.mono, "x", axisSize) + 8
		}
		// One bar for each value, side by side, as wide as half the
		// room at most.
		cell := min((inner-82-20)/2, 320)
		for i, c := range now {
			cx := x + 82 + float32(i)*(cell+20)
			if k.XY {
				w.text(w.mono, []string{"x", "y"}[i], cx, y+3, axisSize, col(colKnob))
			}
			w.drawLevel(c, cx+labelW, y, cell-labelW-8-valueW, valueW, colKnob)
		}
		if !live {
			about := "where it starts: no device plays with this profile"
			ax := x + 82 + 2*(cell+20)
			w.text(w.sans, fit(w.sans, about, sizeText-1, x+inner-ax), ax, y+3, sizeText-1, col(colFaint))
		}
	}
	y += 30

	// How it lets go and glides; an endless knob does neither, and has
	// the room for it all the same.
	w.text(w.sans, "let go", x+12, y+3, sizeText, col(colFaint))
	if endless {
		row = newFlow(x+82, x+inner, y, chipH+6, 6)
		for _, wide := range []float32{w.chipWidth("stays"), w.chipWidth("returns to its start"), w.stepperWidth("glides", "ms") + 12} {
			row.put(wide)
		}
		w.text(w.sans, "endless: it sends its turns, and neither lets go nor glides", x+82, y+3, sizeText, col(colFaint))
		y = row.y + chipH + 12
	} else {
		row = newFlow(x+82, x+inner, y, chipH+6, 6)
		rest := k.Release == engine.ReleaseRest
		for _, r := range []struct {
			label string
			rest  bool
		}{{"stays", false}, {"returns to its start", true}} {
			cx, cy := row.put(w.chipWidth(r.label))
			if w.chip(r.label, rest == r.rest, cx, cy) && rest != r.rest {
				next := k
				next.Release = engine.ReleaseUnset
				if r.rest {
					next.Release = engine.ReleaseRest
				}
				put(next)
			}
		}
		ms := float64(k.Glide / time.Millisecond)
		glideSpec := numberSpec{lo: 0, hi: float64(engine.MaxGlide / time.Millisecond), whole: true, unit: "ms"}
		cx, cy := row.put(w.stepperWidth("glides", "ms") + 12)
		delta, typed, ok, _ := w.stepper(key+"glide", "glides", ms, glideSpec, cx+12, cy-2)
		if ok || delta != 0 {
			v := typed
			if !ok {
				v = stepTo(ms, delta, 50, glideSpec.lo, glideSpec.hi)
			}
			next := k
			next.Glide = time.Duration(v) * time.Millisecond
			put(next)
		}
		y = row.y + chipH + 12
	}

	// The controls that move it; a click chooses one, in its layout.
	uses := e.doc.KnobUses(k.Name)
	now := liveOf(device)
	w.text(w.sans, "moved by", x+12, y+3, sizeText, col(colFaint))
	row = newFlow(x+82, x+inner, y, chipH+6, 6)
	if len(uses) == 0 {
		w.text(w.sans, "no control yet: choose one above, and this knob in its knob row", x+82, y+3, sizeText, col(colFaint))
	}
	for _, u := range uses {
		label := u.At.Key() + " " + knobRoleWord(u.Role.Knob)
		if u.Layout != e.layout {
			where := u.Layout
			if where == "" {
				where = "every layout"
			}
			label = where + ": " + label
		}
		cx, cy := row.put(w.chipWidth(label))
		chosen := e.chosen && e.at == u.At && (u.Layout == e.layout || u.Layout == "")
		if w.useChip(label, chosen, spotDown(now, u.At), cx, cy) {
			if u.Layout != "" {
				e.layout = u.Layout
			}
			e.at, e.chosen = u.At, true
		}
	}
	return row.y + chipH + 22
}

// knobRoleWord says what a control does with a knob in a word or two.
func knobRoleWord(k KnobKey) string {
	switch k.Role {
	case engine.KnobTurn:
		return "turn " + arrows[k.Direction]
	case engine.KnobSet:
		if k.XY {
			return fmt.Sprintf("set %d, %d", k.Set[0], k.Set[1])
		}
		return fmt.Sprintf("set %d", k.Set[0])
	case engine.KnobSwell:
		return "swell"
	}
	return "grip"
}

// useChip draws a chip that stands for a control of the device, as the
// controls themselves show: a white edge while it is the control chosen,
// lit as pressed while it is held down. It reports a click on it.
func (w *window) useChip(label string, chosen, down bool, x, y float32) bool {
	r := rl.NewRectangle(x, y, w.chipWidth(label), chipH)
	over := w.hovered(r)
	if over {
		w.setCursor(rl.MouseCursorPointingHand)
		rl.DrawRectangleRounded(r, 0.4, 6, col(colPanelEdge))
	} else {
		rl.DrawRectangleRounded(r, 0.4, 6, col(colPanel))
		rl.DrawRectangleRoundedLinesEx(r, 0.4, 6, w.hair(), col(colPanelEdge))
	}
	switch {
	case down:
		rl.DrawRectangleRounded(r, 0.4, 6, rl.NewColor(255, 255, 255, 70))
		rl.DrawRectangleRoundedLinesEx(r, 0.4, 6, 2, col(w.pressed()))
	case chosen:
		rl.DrawRectangleRoundedLinesEx(r, 0.4, 6, 2, col(colText))
	}
	w.text(w.mono, label, x+7, y+3, sizeMono, col(colText))
	return w.clicked(r)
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
