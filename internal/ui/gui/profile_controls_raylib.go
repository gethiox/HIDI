//go:build (linux || windows) && (amd64 || arm64) && !cgo && !headless

package gui

import (
	"cmp"
	"fmt"
	"slices"
	"strconv"
	"strings"

	rl "github.com/gen2brain/raylib-go/raylib"

	"github.com/gethiox/HIDI/internal/control"
	"github.com/gethiox/HIDI/internal/engine"
	"github.com/gethiox/HIDI/internal/ipc"
	"github.com/gethiox/HIDI/internal/midi"
)

// live is what the device a profile is shown for does at this moment, as
// far as the page shows it: the controls of its main part.
type live struct {
	// seen are the keys and buttons the device has, or has used so far,
	// and axes its axes, in the order the device's lists have them.
	// unlisted are those the device did not say it has.
	seen, axes []control.Code
	unlisted   map[control.Code]bool
	down       map[control.Code]bool
	// at is where each axis stands, from 0 to 1.
	at map[control.Code]float64
}

func liveOf(device *ipc.Instrument) live {
	now := live{down: map[control.Code]bool{}, at: map[control.Code]float64{}, unlisted: map[control.Code]bool{}}
	if device == nil {
		return now
	}
	for _, b := range device.Buttons {
		if code, err := control.ParseCode(b.Name); err == nil && b.Part == "" {
			now.seen = append(now.seen, code)
			now.down[code] = b.Down
			now.unlisted[code] = b.Unlisted
		}
	}
	for _, a := range device.Axes {
		if code, err := control.ParseCode(a.Name); err == nil && a.Part == "" {
			now.axes = append(now.axes, code)
			now.unlisted[code] = a.Unlisted
			// An axis that has said nothing yet stands nowhere that is
			// known.
			if a.Known {
				now.at[code] = a.Value
			}
		}
	}
	return now
}

// pointAt handles the pointer on one spot of the page: a click chooses
// it, a press begins carrying it, and the right button empties it, with
// Ctrl leaves a key to the system, and with Alt gives the control back to
// the profile's rule. It lays a light over the spot the
// pointer is on, and marks the one a carried spot would land on.
func (w *window) pointAt(e *editor, at Spot, r rl.Rectangle, roundness float32) {
	if !w.hovered(r) {
		return
	}
	e.over, e.overAny = at, true
	w.setCursor(rl.MouseCursorPointingHand)
	rl.DrawRectangleRounded(r, roundness, 6, rl.NewColor(255, 255, 255, 30))
	if e.building {
		// Keys are picked for the combination, and nothing else.
		if at.With == "" && at.Code.Kind == control.KindKey && rl.IsMouseButtonPressed(rl.MouseButtonLeft) {
			e.pick(at.Code)
		}
		return
	}
	if e.carrying && at != e.press {
		rl.DrawRectangleRoundedLinesEx(r, roundness, 6, 2, col(colAccent))
	}
	switch {
	case rl.IsMouseButtonPressed(rl.MouseButtonLeft):
		e.at, e.chosen = at, true
		e.pressing, e.carrying, e.press, e.pressAt = true, false, at, w.mouse()
	case rl.IsMouseButtonPressed(rl.MouseButtonRight) && ctrlHeld():
		if at.With != "" {
			// A combination is taken out; a key is left to the
			// system, which a combination cannot be.
			e.removeCombo(at)
		} else {
			e.at, e.chosen = at, true
			e.try(e.doc.SetPassthrough(e.layout, at.Code))
		}
	case rl.IsMouseButtonPressed(rl.MouseButtonRight) && altHeld():
		e.at, e.chosen = at, true
		switch {
		case at.With != "" || e.doc.ReadOnly || !e.doc.CanToRule(e.layout, at.Code):
			e.message = "No custom mapping to reset, or no automatic mapping available."
		default:
			e.try(e.doc.ToRule(e.layout, at.Code))
		}
	case rl.IsMouseButtonPressed(rl.MouseButtonRight):
		e.at, e.chosen = at, true
		if role := e.doc.RoleAt(e.layout, at); role.Kind != RoleNone {
			e.try(e.doc.ClearAt(e.layout, at))
		}
	}
}

// carry follows a spot that is being carried, once all controls of the
// frame are drawn: it draws what is carried at the pointer, and when the
// button is let go over another spot, the two swap what they do. With
// Ctrl the other spot gets a copy instead, and both do the same. A spot
// that does nothing is carried like any other: its nothing is swapped or
// copied.
func (w *window) carry(e *editor, device *ipc.Instrument) {
	if !e.pressing {
		return
	}
	at := w.mouse()
	far := func(a, b float32) bool { return a-b > 6 || b-a > 6 }
	if !e.carrying && (far(at.X, e.pressAt.X) || far(at.Y, e.pressAt.Y)) {
		// An axis bound by its halves is carried by its halves.
		role := e.doc.RoleAt(e.layout, e.press)
		e.carrying = !(role.Kind == RoleNone && role.Split)
		if !e.carrying {
			e.pressing = false
			return
		}
	}
	copying := ctrlHeld()
	if e.carrying {
		w.moving = true
		role := e.doc.RoleAt(e.layout, e.press)
		label := w.spotLabel(device, e.press) + " => " + role.Short()
		if copying {
			label += "  (copy)"
		} else {
			label += "  (swap)"
		}
		tag := rl.NewRectangle(at.X+12, at.Y+10, w.chipWidth(label), chipH)
		rl.DrawRectangleRounded(tag, 0.4, 6, col(RoleColour(role, w.caps())))
		rl.DrawRectangleRoundedLinesEx(tag, 0.4, 6, 1.5, col(colText))
		w.text(w.mono, label, tag.X+7, tag.Y+3, sizeMono, col(colText))
		w.setCursor(rl.MouseCursorPointingHand)
	}
	if rl.IsMouseButtonReleased(rl.MouseButtonLeft) || !rl.IsMouseButtonDown(rl.MouseButtonLeft) {
		if e.carrying && e.overAny && e.over != e.press {
			switch {
			case copying && e.doc.RoleAt(e.layout, e.press).Kind == RoleNone:
				// A copy of nothing: the other does nothing too.
				if e.doc.RoleAt(e.layout, e.over).Kind != RoleNone {
					e.try(e.doc.ClearAt(e.layout, e.over))
				}
			case copying:
				e.try(e.doc.CarryAt(e.layout, e.press, e.over, false))
			default:
				e.try(e.doc.SwapAt(e.layout, e.press, e.over))
			}
			e.at, e.chosen = e.over, true
		}
		e.pressing, e.carrying = false, false
	}
}

// spotLabel names a spot as the page does; a key of a keyboard without
// the "KEY_" every one of them begins with.
func (w *window) spotLabel(device *ipc.Instrument, at Spot) string {
	return strings.TrimPrefix(SpotLabel(device, at, w.names), "KEY_")
}

// mapping is the lettering of a spot with what it does: the two set apart
// by "=>", as "12 => C3".
func mapping(label string, role Role) string {
	if does := role.Short(); does != "" {
		return label + " => " + does
	}
	return label
}

// target is the lettering of what an axis is mapped to, behind the "=>"
// of its line: what it does, led by the sign of the half where it is one,
// and a dash for nothing.
func target(sign string, role Role) string {
	does := role.Short()
	if does == "" {
		does = "—"
	}
	if sign != "" {
		return sign + " " + does
	}
	return does
}

// spotChip draws one spot as a chip that says what it does, in the colour
// of that, takes the pointer for it, and shows what its control does at
// this moment, as the engine has it: a spot that is held like a key lights
// up while it counts as held, and one that sends a controller or bends the
// pitch fills by the value it sends. A spot that sends what another
// control sends too is ringed in yellow. It returns the width it took.
func (w *window) spotChip(e *editor, at Spot, text string, now live, x, y float32) float32 {
	role := e.doc.RoleAt(e.layout, at)
	cw := w.spotWidth(role, text)
	follows := role.Kind == RoleController || role.Kind == RoleBend
	chip := rl.NewRectangle(x, y, cw, chipH)
	back := RoleColour(role, w.caps())
	// A key that is down shows, whatever it does; anything else when
	// what it does counts as held.
	held := e.shadow.Held(at) && !follows
	if at.Code.Kind != control.KindAxis && now.down[at.Code] {
		// A combination, when its other keys are down with it.
		held = true
		for _, m := range at.Modifiers() {
			held = held && now.down[m]
		}
	}
	ink := col(colText)
	switch {
	case held:
		rl.DrawRectangleRounded(chip, 0.4, 6, col(w.pressed()))
		ink = col(colBar)
	case follows:
		// The value fills the chip, on a ground of the same colour
		// turned down.
		rl.DrawRectangleRounded(chip, 0.4, 6, col(Mix(colBar, back, 0.45)))
		if from, to, ok := e.shadow.Level(at); ok && cw*float32(to-from) >= 1 {
			w.clip(w.span(chip, from, to))
			rl.DrawRectangleRounded(chip, 0.4, 6, col(Mix(back, colMIDI, 0.55)))
			w.unclip()
		}
	case role.Generated:
		// Given by the profile's rule, by its number: hollow.
		rl.DrawRectangleRounded(chip, 0.4, 6, col(Mix(colBar, back, 0.45)))
	default:
		rl.DrawRectangleRounded(chip, 0.4, 6, col(back))
	}
	if role.Generated && !held {
		rl.DrawRectangleRoundedLinesEx(chip, 0.4, 6, 1.5, col(back))
	}
	switch {
	case e.building && at.With == "" && slices.Contains(e.parts, at.Code):
		rl.DrawRectangleRounded(chip, 0.4, 6, rl.NewColor(255, 255, 255, 110))
		rl.DrawRectangleRoundedLinesEx(chip, 0.4, 6, 3, col(colText))
	case e.chosen && e.at == at && !e.building:
		rl.DrawRectangleRoundedLinesEx(chip, 0.4, 6, 2, col(colText))
	case e.doubled[at]:
		rl.DrawRectangleRoundedLinesEx(chip, 0.4, 6, 2, col(colUnsaved))
	}
	w.pointAt(e, at, chip, 0.4)
	w.text(w.mono, text, x+7, y+3, sizeMono, ink)
	w.channelMark(e, role, x+cw-4, y+3, markSize)
	return cw
}

// markSize is the size of the lettering of a channel mark on a chip.
const markSize = sizeMono - 2

// channelMark marks a control that plays on a fixed channel with the number
// of it, on a small dark tag whose upper right corner is given. Dots mean
// something else in the window: that something is not saved, or wrong.
func (w *window) channelMark(e *editor, role Role, right, y, size float32) {
	if !role.Fixed() {
		return
	}
	e.marked = true
	tw := w.markWidth(role, size)
	rl.DrawRectangleRounded(rl.NewRectangle(right-tw, y, tw, size+3), 0.3, 4, col(colBar))
	w.text(w.mono, strconv.Itoa(int(role.Channel)), right-tw+3, y+1, size, col(colText))
}

// markWidth is the width of the channel mark of a role; 0 without one.
func (w *window) markWidth(role Role, size float32) float32 {
	if !role.Fixed() {
		return 0
	}
	return width(w.mono, strconv.Itoa(int(role.Channel)), size) + 6
}

// putSpot draws a spot as a chip at the next place in a row, with its name
// and what it does. The place is as wide as the chip: one that fills by
// the value it sends is wider than its text.
func (w *window) putSpot(e *editor, row *flow, device *ipc.Instrument, at Spot, now live) {
	role := e.doc.RoleAt(e.layout, at)
	text := mapping(w.spotLabel(device, at), role)
	cx, cy := row.put(w.spotWidth(role, text))
	w.spotChip(e, at, text, now, cx, cy)
}

// spotWidth is the width of the chip of a spot: its text with the mark of
// a fixed channel, and for one that fills by the value it sends, room for
// that to show.
func (w *window) spotWidth(role Role, text string) float32 {
	cw := w.chipWidth(text) + w.markWidth(role, markSize)
	if role.Kind == RoleController || role.Kind == RoleBend {
		return max(cw, fillChip)
	}
	return cw
}

// neutralMark draws the mark of where an axis rests: a small triangle
// that points down at a bar, with its tip at x, y.
func (w *window) neutralMark(x, y float32) {
	rl.DrawTriangle(rl.NewVector2(x-4, y-6), rl.NewVector2(x, y), rl.NewVector2(x+4, y-6), col(colNeutral))
}

// heading draws the name of a group of controls and returns where the
// group begins.
func (w *window) heading(name string, x, y float32) float32 {
	w.text(w.sans, name, x, y, sizeText-1, col(colFaint))
	return y + 20
}

// editKeyboard draws the keyboard of a profile for keyboards: every key
// in the colour of what it does, with its name and its part, the keys
// that are down on the device marked. Keys that are not on the drawing,
// which the profile binds or the device has shown it has, follow in a row
// below and are changed like the others.
func (w *window) editKeyboard(e *editor, now live, x, y, inner float32) float32 {
	unit := min(inner/KeyboardUnitsW, 38)
	small := min(float32(10), unit*0.3)
	drawn := map[control.Code]bool{}
	for _, key := range Keyboard() {
		code, err := control.ParseCode(key.Name)
		if err != nil {
			continue
		}
		drawn[code] = true
		at := Whole(code)
		role := e.doc.RoleAt(e.layout, at)
		rect := rl.NewRectangle(x+key.X*unit+1, y+key.Y*unit+1, key.W*unit-2, key.H*unit-2)
		rl.DrawRectangleRounded(rect, 0.2, 4, col(RoleColour(role, w.caps())))
		switch {
		case e.building && slices.Contains(e.parts, code):
			// Picked for the combination: lit white, unlike a key that
			// is down.
			rl.DrawRectangleRounded(rect, 0.2, 4, rl.NewColor(255, 255, 255, 110))
			rl.DrawRectangleRoundedLinesEx(rect, 0.2, 4, 3, col(colText))
		case now.down[code]:
			rl.DrawRectangleRounded(rect, 0.2, 4, rl.NewColor(255, 255, 255, 70))
			rl.DrawRectangleRoundedLinesEx(rect, 0.2, 4, 2, col(w.pressed()))
		case e.chosen && e.at == at && !e.building:
			rl.DrawRectangleRoundedLinesEx(rect, 0.2, 4, 2, col(colText))
		}
		w.pointAt(e, at, rect, 0.2)
		// The key's own name small at the top, what it does below.
		w.text(w.mono, key.Label, rect.X+3, rect.Y+2, small, col(colFaint))
		if label := []rune(role.Short()); len(label) > 0 {
			// Cut by characters: "PB↓" is not cut in the middle of its
			// arrow.
			for len(label) > 1 && width(w.mono, string(label), small+1) > rect.Width-4 {
				label = label[:len(label)-1]
			}
			w.text(w.mono, string(label), rect.X+3, rect.Y+rect.Height-small-4, small+1, col(colText))
		}
		w.channelMark(e, role, rect.X+rect.Width-2, rect.Y+2, small)
	}
	y += unit*KeyboardUnitsH + 6

	// The keys the drawing has no place for.
	others := slices.DeleteFunc(e.named(control.KindKey, now), func(c control.Code) bool { return drawn[c] })
	// The chosen key stays in the row also when it no longer does
	// anything, so that nothing moves while its buttons are clicked.
	if at := e.at; e.chosen && at.With == "" && at.Code.Kind == control.KindKey && !drawn[at.Code] && !slices.Contains(others, at.Code) {
		others = append(others, at.Code)
	}
	if len(others) > 0 {
		y = w.heading("Other keys", x, y)
		row := newFlow(x, x+inner, y, chipH+6, 6)
		for _, code := range others {
			w.putSpot(e, row, nil, Whole(code), now)
		}
		y = row.y + chipH + 6
	}
	return w.editCombos(e, nil, false, now, x, y, inner)
}

// editCombos draws the combinations of keys or buttons the profile has,
// each a chip that is changed like a key; one that does nothing stays
// until it is taken out. "+ Combination" puts a new one together, of keys
// or buttons clicked on the page or pressed on the device: only it makes
// one. pad says that they are a game controller's buttons, which device,
// where there is one, names by their numbers.
func (w *window) editCombos(e *editor, device *ipc.Instrument, pad bool, now live, x, y, inner float32) float32 {
	combos := e.doc.Combos()
	if e.chosen && e.at.With != "" && !slices.Contains(combos, e.at) {
		e.chosen = false // taken out, or its making taken back
	}
	y = w.heading("Combinations", x, y)
	row := newFlow(x, x+inner, y, chipH+6, 6)
	for _, at := range combos {
		w.putSpot(e, row, device, at, now)
	}
	if !e.building {
		label := "+ Combination"
		bw := w.buttonWidth(label)
		cx, cy := row.put(bw)
		// The button is as tall as a button, a little more than a chip.
		if hit, _ := w.button(label, cx, cy-2); hit {
			e.building, e.parts = true, nil
		}
		// Beside the button, on its line: a line of its own would come
		// and go above what follows.
		line := "Ctrl + right-click to remove"
		if len(combos) == 0 {
			line = "key combinations with their own action"
			if pad {
				line = "button combinations with their own action"
			}
		}
		hx := cx + bw + 12
		w.text(w.sans, fit(w.sans, line, sizeText-1, x+inner-hx), hx, cy+3, sizeText-1, col(colFaint))
		return row.y + chipH + 10
	}
	if !row.empty() {
		y = row.y + chipH + 10
	}

	// The combination being put together, and what can be done with it.
	combo, ok := ComboOf(e.parts)
	shown := "—"
	switch {
	case ok:
		shown = w.spotLabel(device, combo)
	case len(e.parts) == 1:
		shown = w.spotLabel(device, Whole(e.parts[0])) + "+ …"
	}
	w.text(w.sans, "new", x, y+5, sizeText, col(colFaint))
	bx := x + w.chosenIndent()
	tag := rl.NewRectangle(bx, y+2, max(w.chipWidth(shown), 90), chipH)
	rl.DrawRectangleRounded(tag, 0.4, 6, col(colPanel))
	rl.DrawRectangleRoundedLinesEx(tag, 0.4, 6, 2, col(colText))
	w.text(w.mono, shown, tag.X+7, tag.Y+3, sizeMono, col(colText))
	bx += tag.Width + 10
	add, end := w.dimButton("Add", ok, bx, y)
	cancel, end := w.button("Cancel", end+6, y)
	if clear, _ := w.dimButton("Clear", len(e.parts) > 0, end+6, y); clear {
		e.parts = nil
	}
	switch {
	case add:
		// It is the profile's at once, doing nothing until it is told
		// what to; one the profile has already is chosen.
		if err := e.doc.DefineCombo(e.layout, combo); err != nil {
			e.try(err)
		} else {
			e.try(nil)
			e.at, e.chosen = combo, true
		}
		e.building, e.parts = false, nil
	case cancel, e.keys && rl.IsKeyPressed(rl.KeyEscape):
		e.building, e.parts = false, nil
	}
	y += 30
	line := "Click the keys above or press them on the device. The last key other than Ctrl, Shift, Alt or Win triggers the combination; the rest are held."
	if pad {
		line = "Click the buttons above or press them on the device. The last button triggers the combination; the rest are held."
	}
	for _, l := range Wrap(line, inner, func(s string) float32 { return width(w.sans, s, sizeText-1) }) {
		w.text(w.sans, l, x, y, sizeText-1, col(colFaint))
		y += 17
	}
	return y + 6
}

// named returns the controls of one kind that the profile names in any
// layout or for all of them, with those the device has beside them, each
// once: in the order of their codes, and after them those the device used
// without listing them, in the order they came, so that a control that
// turns up does not move the others.
func (e *editor) named(kind control.Kind, now live) []control.Code {
	more := now.seen
	if kind == control.KindAxis {
		more = now.axes
	}
	var out []control.Code
	add := func(bindings []engine.Binding) {
		for _, b := range bindings {
			if b.Source.Part == "" && b.Source.Code.Kind == kind {
				out = append(out, b.Source.Code)
			}
		}
	}
	for _, l := range e.doc.Profile.Engine.Layouts {
		add(l.Bindings)
	}
	add(e.doc.Profile.Engine.Global)
	for _, c := range more {
		if c.Kind == kind && !now.unlisted[c] {
			out = append(out, c)
		}
	}
	slices.SortFunc(out, func(a, b control.Code) int { return cmp.Compare(a.Num, b.Num) })
	out = slices.Compact(out)
	for _, c := range more {
		if c.Kind == kind && now.unlisted[c] && !slices.Contains(out, c) {
			out = append(out, c)
		}
	}
	return out
}

// isHat reports whether an axis is one of a hat: by what the device says
// where a device is there to say, and by its code otherwise.
func (e *editor) isHat(code control.Code) bool {
	for _, c := range e.doc.controls {
		if c.Code == code && c.Part == "" {
			return c.Hat
		}
	}
	return code.Kind == control.KindAxis && code.Num >= 0x10 && code.Num <= 0x17
}

// The measures of a row of the axes.
const (
	axisRow   = 26  // the height of one
	axisBar   = 110 // the width of the bar that shows where the axis stands
	axisCell  = 400 // the least width of a row, for two to stand abreast
	arrowSize = sizeMono
	fillChip  = 72 // the least width of a chip that fills by a value
)

// editControls draws the controls of a profile for anything but a
// keyboard, in three groups: the buttons as chips, the axes each with a
// bar for where it stands and with what it is mapped to, and the hats,
// whose directions are buttons. What the device does at this moment
// shows on all of them.
func (w *window) editControls(e *editor, device *ipc.Instrument, now live, x, y, inner float32) float32 {
	buttons := e.named(control.KindKey, now)
	var axes, hats []control.Code
	for _, code := range e.named(control.KindAxis, now) {
		if e.isHat(code) {
			hats = append(hats, code)
		} else {
			axes = append(axes, code)
		}
	}
	if len(buttons)+len(axes)+len(hats) == 0 {
		w.text(w.sans, "No controls yet. Press a button or move an axis on the device.", x, y, sizeText, col(colFaint))
		return y + 24
	}
	if e.doc.Profile.Generate.Any() && (device == nil || !device.Complete) {
		// What the rule makes depends on the device, and none is here
		// to ask.
		line := "Connect a controller to see its other buttons and axes. They are mapped automatically."
		w.text(w.sans, fit(w.sans, line, sizeText, inner), x, y, sizeText, col(colFaint))
		y += 24
	}

	// What sends the same as something else, of all that is shown.
	var spots []Spot
	for _, code := range buttons {
		spots = append(spots, Whole(code))
	}
	for _, code := range slices.Concat(axes, hats) {
		spots = append(spots, Whole(code), Spot{Code: code, Half: engine.RangeLower}, Spot{Code: code, Half: engine.RangeUpper})
	}
	e.doubled = e.doc.Doubled(e.layout, spots)

	if len(buttons) > 0 {
		if e.doc.Profile.Generate.Any() {
			// What the chips that are hollow mean.
			note := "outlined: automatic mapping; use \"Restore automatic mapping\" to reset a control"
			hx := x + width(w.sans, "Buttons", sizeText-1) + 14
			w.text(w.sans, fit(w.sans, note, sizeText-2, x+inner-hx), hx, y+1, sizeText-2, col(colFaint))
		}
		y = w.heading("Buttons", x, y)
		row := newFlow(x, x+inner, y, chipH+6, 6)
		for _, code := range buttons {
			w.putSpot(e, row, device, Whole(code), now)
		}
		y = row.y + chipH + 8
		// Buttons held together, as a keyboard's keys are.
		y = w.editCombos(e, device, true, now, x, y, inner) + 6
	}
	for _, group := range []struct {
		name  string
		codes []control.Code
		hat   bool
	}{{"Axes", axes, false}, {"Hats", hats, true}} {
		if len(group.codes) == 0 {
			continue
		}
		y = w.heading(group.name, x, y)
		// The names take the room of the widest of them.
		var labelW float32
		for _, code := range group.codes {
			labelW = max(labelW, width(w.mono, w.spotLabel(device, Whole(code)), sizeMono))
		}
		cols := max(int(inner/axisCell), 1)
		cell := inner / float32(cols)
		for i, code := range group.codes {
			w.axisLine(e, device, now, code, group.hat, x+float32(i%cols)*cell, y+float32(i/cols)*axisRow, labelW, cell-16)
		}
		y += float32((len(group.codes)+cols-1)/cols)*axisRow + 10
		if !group.hat {
			y = w.detectResting(e, now, group.codes, x, y, inner)
		}
	}
	// What is ringed in yellow is said at the foot of the page (editHelp):
	// here it would come and go above the buttons of the chosen control as
	// they are clicked, and move them from under the pointer.
	return y
}

// detectResting draws the button that looks at where the axes stand right
// now and takes those near their middle for axes that rest there, sticks,
// and the others for axes that do not, levers and triggers: with the
// controller left alone, that is the difference. "Rests in the middle" of
// every axis that sends a controller or bends the pitch is set by it, in
// one change. How near the middle counts is set beside the button.
func (w *window) detectResting(e *editor, now live, axes []control.Code, x, y, inner float32) float32 {
	if e.doc.ReadOnly || len(now.at) == 0 {
		return y // nothing to change, or no device to look at
	}
	if e.window == 0 {
		e.window = 10
	}
	// Where the axes stand now, near their middle or not: the button is
	// tinted yellow where a press would change what the profile says,
	// and green where it says so already.
	rests := map[control.Code]Rest{}
	for _, code := range axes {
		if v, known := now.at[code]; known {
			d := v - 0.5
			centered := d <= float64(e.window)/100 && -d <= float64(e.window)/100
			rests[code] = Rest{Centered: centered, Upper: v > 0.5, Reverse: e.reverse}
		}
	}
	label := "Detect axes rest position"
	var hit bool
	var end float32
	switch {
	case len(rests) == 0:
		hit, end = w.button(label, x, y)
	case e.doc.RestChanges(e.layout, rests) > 0:
		hit, end = w.tintedButton(label, x, y, colUnsaved)
	default:
		hit, end = w.tintedButton(label, x, y, colOn)
	}
	// What it goes by, in brackets behind it.
	end += 12
	w.text(w.sans, "(", end, y+3, sizeText+1, col(colFaint))
	delta, typed, ok, end := w.stepper("resting window", "within", float64(e.window), numberSpec{lo: 1, hi: 50, whole: true, unit: "%"}, end+8, y)
	switch {
	case ok:
		e.window = int(typed)
	case delta != 0:
		e.window = int(stepTo(float64(e.window), delta, 5, 5, 45))
	}
	note := "of centre,"
	w.text(w.sans, note, end+8, y+5, sizeText-1, col(colFaint))
	end += 8 + width(w.sans, note, sizeText-1) + 10
	reverse := "reverse if needed"
	room := 22 + width(w.sans, reverse, sizeText-1)
	if w.checkbox(e.reverse, end, y+3, room) {
		e.reverse = !e.reverse
	}
	w.text(w.sans, reverse, end+22, y+5, sizeText-1, col(colFaint))
	w.text(w.sans, ")", end+room+2, y+3, sizeText+1, col(colFaint))
	if hit {
		yes, changed, err := e.doc.SetRests(e.layout, rests)
		e.try(err)
		if err == nil {
			e.message = fmt.Sprintf("%d of %d axes detected as centered; %d changed.", yes, len(rests), changed)
		}
	}
	return y + 34
}

// axisLine draws one axis: its name, a bar for where it stands, and
// behind "=>" what it is mapped to, as one chip for the axis as a whole or
// as two for its halves where they are bound apart. A hat has its two
// directions there always: they are what one binds of a hat.
func (w *window) axisLine(e *editor, device *ipc.Instrument, now live, code control.Code, hat bool, x, y, labelW, room float32) {
	whole := Whole(code)
	role := e.doc.RoleAt(e.layout, whole)
	label := w.spotLabel(device, whole)
	// The name and the bar stand for the axis: they are marked whenever
	// anything of the axis is chosen, and a click on them chooses the
	// first thing the axis is mapped to, the axis as a whole or else its
	// lower half.
	halves := role.Split || hat
	wholeToo := role.Kind != RoleNone || role.Silent || !halves
	first := whole
	if !wholeToo {
		first = Spot{Code: code, Half: engine.RangeLower}
	}
	head := rl.NewRectangle(x-3, y, labelW+14+axisBar+6, chipH)
	if e.chosen && e.at.Code == code {
		rl.DrawRectangleRoundedLinesEx(head, 0.3, 6, 1.5, col(colText))
	}
	w.pointAt(e, first, head, 0.3)
	w.text(w.mono, label, x+labelW-width(w.mono, label, sizeMono), y+3, sizeMono, col(colText))
	bar := w.drawBar(rl.NewRectangle(x+labelW+10, y+(chipH-axisBarH)/2, axisBar, axisBarH))
	if v, known := now.at[code]; known {
		w.fillBar(bar, 0, min(max(v, 0), 1), w.pressed())
	}
	// The dead zone, faintly red over the bar, with its ends marked: the
	// part of the travel that is read as rest, as HIDI plays it.
	for _, dead := range e.shadow.Deadzones(code) {
		from, to := bar.X+bar.Width*float32(dead[0]), bar.X+bar.Width*float32(dead[1])
		rl.DrawRectangleRec(rl.NewRectangle(from, bar.Y-2, to-from, bar.Height+4), colA(colDeadzone, 70))
		for _, edge := range []float32{from, to} {
			rl.DrawRectangleRec(rl.NewRectangle(edge-0.5, bar.Y-3, 1, bar.Height+6), colA(colDeadzone, 190))
		}
	}
	// Where the axis rests, as it is read: in the middle for a stick and
	// for halves, at an end for a lever. Over the dead zone.
	if at, ok := e.shadow.Neutral(code); ok {
		w.neutralMark(bar.X+bar.Width*float32(at), bar.Y)
	}

	cx := bar.X + bar.Width + 10
	w.text(w.mono, "=>", cx, y+3, arrowSize, col(colFaint))
	cx += width(w.mono, "=>", arrowSize) + 8
	end := x + room
	// A chip stays within the column: one drawn into the next would lie
	// under what is drawn there and take its clicks too. A long one is
	// shortened, and one that does not fit even so is left out.
	put := func(at Spot, sign string) {
		role := e.doc.RoleAt(e.layout, at)
		text := target(sign, role)
		if mark := w.markWidth(role, markSize); w.chipWidth(text)+mark > end-cx {
			text = fit(w.mono, text, sizeMono, end-cx-w.chipWidth("")-mark)
		}
		if text == "" || cx+w.spotWidth(role, text) > end {
			return
		}
		cx += w.spotChip(e, at, text, now, cx, y) + 6
	}
	if wholeToo {
		put(whole, "")
	}
	if halves {
		put(Spot{Code: code, Half: engine.RangeLower}, "−")
		put(Spot{Code: code, Half: engine.RangeUpper}, "+")
	}
}

// axisNameID is the id of the field the name of what an axis sends is
// typed in.
func axisNameID(layout string, at Spot) string { return "axis name " + layout + " " + at.Key() }

// takeAxisName takes the name that is being typed for what an axis sends
// once another control, or another layout, is chosen. A click elsewhere
// ends the typing in a field by taking what was typed, but this field is
// gone with its axis before it is told of the click.
func (w *window) takeAxisName(e *editor) {
	was := e.renamed
	id := axisNameID(was.layout, was.at)
	if e.renaming != id || e.chosen && e.at == was.at && e.layout == was.layout {
		return
	}
	e.renaming = ""
	typed := w.typingOf(id)
	label := strings.TrimSpace(typed.text())
	if !typed.on || !engine.ValidKnobLabel(label) || !slices.Contains(e.doc.Layouts(), was.layout) {
		return
	}
	typed.on = false
	role := e.doc.RoleAt(was.layout, was.at)
	if (role.Kind == RoleController || role.Kind == RoleBend) && label != role.Label {
		e.try(e.doc.SetLabelAt(was.layout, was.at, label))
	}
}

// editChosen draws what the chosen spot does and the ways to change it.
// A key or a button plays a note, sends a controller, runs a command or
// is left to the system. An axis does the same by its position, or bends
// the pitch, as a whole or by its two halves apart.
//
// It takes as much room whatever is chosen, and while nothing is: every
// row has the room of its largest form, so that nothing below moves as
// another control is chosen or what it does changes.
func (w *window) editChosen(e *editor, device *ipc.Instrument, x, y, inner float32) float32 {
	w.takeAxisName(e)
	slots := w.chosenSlots(e, inner)
	if e.chosen && e.at.Code.Kind == control.KindAxis && slots.shape == 0 {
		// An axis on a keyboard's page, a pointing stick's.
		slots.shape, slots.split = 34+22, float32(len(splitHelp))*17+6
	}
	end := y + slots.total()
	if !e.chosen {
		// The room of the rows is marked out, and says what fills it.
		r := rl.NewRectangle(x, y, inner, end-y-12)
		rl.DrawRectangleRounded(r, 0.04, 8, colA(colPanel, 120))
		rl.DrawRectangleRoundedLinesEx(r, 0.04, 8, w.hair(), col(colPanelEdge))
		head := "No control selected"
		line := fit(w.sans, "Click a control above or press it on the device to edit it.", sizeText, inner-24)
		mid := y + r.Height/2
		w.text(w.bold, head, x+(inner-width(w.bold, head, sizeName))/2, mid-26, sizeName, col(colFaint))
		w.text(w.sans, line, x+(inner-width(w.sans, line, sizeText))/2, mid+4, sizeText, col(colFaint))
		return end
	}
	at := e.at
	role := e.doc.RoleAt(e.layout, at)
	axis := at.Code.Kind == control.KindAxis
	does := "does nothing"
	switch role.Kind {
	case RoleNote:
		does = "plays " + role.Text
	case RoleCommand:
		does = "runs " + role.Text
	case RoleController:
		does = fmt.Sprintf("sends controller %d", role.Controller)
	case RoleBend:
		does = "pitch bend"
	case RoleProgram:
		does = "program change: " + role.Text + " (editable only in the file)"
	case RolePass:
		does = "passed through to the system"
	case RoleKnob:
		title := role.Knob.Name
		if k, ok := e.doc.knob(title); ok {
			title = k.Title()
		}
		does = knobDoes(role.Knob, title)
	}
	if role.Fixed() {
		does += fmt.Sprintf(", on channel %d", role.Channel)
	}
	switch {
	case role.Kind == RoleNone && role.Split:
		does = "each half is mapped separately"
	case role.Generated:
		does += " (automatic mapping)"
	case role.Kind != RoleNone && role.Section.Layout == "":
		does += " (global: all layouts, also while HIDI is off)"
	}
	// The number the window shows it by, and the name profiles write.
	name := at.Key()
	if n, ok := ControlNumber(device, at.Code.String()); ok && at.With == "" {
		name = strconv.Itoa(n) + " · " + name
	} else if label := SpotLabel(device, at, false); at.With != "" && !strings.HasPrefix(at.Key(), "KEY_") {
		name = label + " · " + name // the buttons of a combination by their numbers
	}
	if axis && (role.Kind == RoleController || role.Kind == RoleBend) {
		// What an axis sends can have a name of the user's, as a virtual
		// knob can.
		layout := e.layout
		e.renamed.layout, e.renamed.at = layout, at
		left := w.editTitle(e, axisNameID(layout, at), name, role.Label, x, y-1, func(label string) error { return e.doc.SetLabelAt(layout, at, label) }) + 14
		w.text(w.sans, fit(w.sans, does, sizeText, x+inner-left), left, y+3, sizeText, col(colFaint))
	} else {
		w.text(w.bold, name, x, y, sizeName, col(colText))
		w.text(w.sans, does, x+width(w.bold, name, sizeName)+12, y+3, sizeText, col(colFaint))
	}
	y += 32

	if axis && at.Half == engine.RangeWhole && role.Split {
		// The halves are what is changed; the axis as a whole can be
		// had back.
		w.text(w.sans, "Select one of the halves above to edit it.", x, y+5, sizeText, col(colFaint))
		if !e.isHat(at.Code) {
			if hit, _ := w.button("Join the halves", x+width(w.sans, "Select one of the halves above to edit it.", sizeText)+14, y); hit {
				e.try(e.doc.Join(e.layout, at.Code))
			}
		}
		return end
	}

	// A note, moved by semitones and octaves.
	w.text(w.sans, "note", x, y+5, sizeText, col(colFaint))
	bx := x + w.chosenIndent()
	note := int(role.Note)
	for _, step := range []struct {
		label string
		delta int
	}{{"−12", -12}, {"−1", -1}, {"+1", 1}, {"+12", 12}} {
		if step.delta == 1 {
			// The note can be typed by its name, in either case; a
			// name that is none is red and is not taken.
			shown := ""
			if role.Kind == RoleNote {
				shown = role.Text
			}
			r := rl.NewRectangle(bx, y, width(w.mono, "C#-2", sizeMono)+20, 24)
			look := fieldLook{hint: "—", rules: fieldRules{most: 5}, valid: func(s string) bool { _, ok := noteName(s); return ok }}
			if _, end := w.field(w.typingOf("note "+e.layout+" "+at.Key()), r, &shown, look); end == accepted {
				if n, ok := noteName(shown); ok {
					e.try(e.doc.SetNoteAt(e.layout, at, n))
				}
			}
			bx += r.Width + 6
		}
		hit, end := w.repeatButton(step.label, bx, y)
		if hit {
			next := note + step.delta
			if role.Kind != RoleNote {
				next = 60 // the first click makes it a note at all
			}
			if next >= 0 && next <= 127 {
				e.try(e.doc.SetNoteAt(e.layout, at, midi.Note(next)))
			}
		}
		bx = end + 6
	}
	y += 36

	// A controller: an axis sends its position, a key 127 while held.
	w.text(w.sans, "controller", x, y+5, sizeText, col(colFaint))
	bx = x + w.chosenIndent()
	for _, step := range []struct {
		label string
		delta int
	}{{"−10", -10}, {"−1", -1}, {"+1", 1}, {"+10", 10}} {
		if step.delta == 1 {
			// The number of the controller can be typed, 0 to 127.
			shown := ""
			if role.Kind == RoleController {
				shown = strconv.Itoa(int(role.Controller))
			}
			spec := numberSpec{lo: 0, hi: 127, whole: true}
			r := rl.NewRectangle(bx, y, width(w.mono, "000", sizeMono)+20, 24)
			look := fieldLook{hint: "—", rules: spec.rules(), valid: func(s string) bool { _, ok := spec.parse(s); return ok }}
			if _, end := w.field(w.typingOf("controller "+e.layout+" "+at.Key()), r, &shown, look); end == accepted {
				if n, ok := spec.parse(shown); ok {
					e.try(e.doc.SetControllerAt(e.layout, at, uint8(n), role.Shape))
				}
			}
			bx += r.Width + 6
		}
		hit, end := w.repeatButton(step.label, bx, y)
		if hit {
			next := int(role.Controller) + step.delta
			if role.Kind != RoleController {
				// The first click makes it a controller at all, of no knob.
				next = int(e.doc.FreeController(true))
			}
			e.try(e.doc.SetControllerAt(e.layout, at, uint8(min(max(next, 0), 127)), role.Shape))
		}
		bx = end + 6
	}
	if axis {
		// The pitch bend, which only something with a position sends.
		bx += 16
		if role.Kind == RoleBend {
			w.text(w.mono, "pitch bend", bx, y+6, sizeMono, col(colText))
		} else if hit, _ := w.button("Pitch bend", bx, y); hit {
			e.try(e.doc.SetBendAt(e.layout, at, role.Shape))
		}
	}
	y += 36

	// The channel of what is sent; greyed out while nothing is.
	w.text(w.sans, "channel", x, y+5, sizeText, col(colFaint))
	bx = x + w.chosenIndent()
	done := w.grey(!role.Plays())
	if channel, ok := w.channelChoice("channel "+e.layout+" "+at.Key(), role.Channel, e.doc.PlaysOn(role.Channel, role.Offset), bx, y); ok && role.Plays() {
		e.try(e.doc.SetChannelAt(e.layout, at, channel))
	}
	done(rl.NewRectangle(bx, y-1, x+inner-bx, 26))
	y += 36

	// A command.
	w.text(w.sans, "command", x, y+3, sizeText, col(colFaint))
	row := newFlow(x+w.chosenIndent(), x+inner, y, chipH+6, 6)
	for _, command := range engine.Commands() {
		label := command.String()
		cx, cy := row.put(w.chipWidth(label))
		if w.capChip(label, role.Kind == RoleCommand && role.Command == command, w.caps().command, cx, cy) {
			e.try(e.doc.SetCommandAt(e.layout, at, command))
		}
	}
	y += slots.commands

	// A knob of the profile.
	w.editKnobKey(e, at, role, x, y, inner)
	y += slots.knobs

	if axis && role.Kind != RoleNone {
		w.editShape(e, at, role, x, y, inner)
	}
	y += slots.shape

	bx = x
	// Only a key alone can be left to the system: a combination is HIDI's
	// or does nothing.
	if !axis && role.Kind != RolePass && at.With == "" {
		hit, end := w.capButton("Pass through to system", w.caps().pass, bx, y)
		if hit {
			e.try(e.doc.SetPassthrough(e.layout, at.Code))
		}
		bx = end + 8
	}
	if axis && at.Half == engine.RangeWhole && !e.isHat(at.Code) {
		hit, end := w.button("Split into two halves", bx, y)
		if hit {
			e.try(e.doc.Split(e.layout, at.Code))
			if e.message == "" {
				e.at = Spot{Code: at.Code, Half: engine.RangeUpper}
			}
		}
		bx = end + 8
	}
	if axis && at.Half != engine.RangeWhole && !e.isHat(at.Code) {
		hit, end := w.button("Join the halves", bx, y)
		if hit {
			e.try(e.doc.Join(e.layout, at.Code))
			if e.message == "" {
				e.at = Whole(at.Code)
			}
		}
		bx = end + 8
	}
	if role.Kind != RoleNone {
		hit, end := w.capButton("Make it do nothing", w.caps().nothing, bx, y)
		if hit {
			e.try(e.doc.ClearAt(e.layout, at))
		}
		bx = end + 8
	}
	if at.With != "" {
		hit, end := w.button("Remove combination", bx, y)
		if hit {
			e.removeCombo(at)
		}
		bx = end + 8
	}
	// What the profile's rule gives the control, by its number, in
	// place of what its own lines say.
	if !e.doc.ReadOnly && at.With == "" && e.doc.CanToRule(e.layout, at.Code) {
		if hit, _ := w.button("Restore automatic mapping", bx, y); hit {
			e.try(e.doc.ToRule(e.layout, at.Code))
		}
	}
	y += 32
	if axis && at.Half == engine.RangeWhole && !e.isHat(at.Code) {
		for i, line := range splitHelp {
			w.text(w.sans, fit(w.sans, line, sizeText-1, inner), x, y+float32(i)*17, sizeText-1, col(colFaint))
		}
	}
	return end
}

// splitHelp says what splitting an axis does, below the buttons of an
// axis.
var splitHelp = []string{
	"Split: maps each direction of the axis separately. A controller is split into two,",
	"both sending 0 at rest instead of one sending 64.",
}

// chosenRows are the heights of the rows of editChosen that change: each
// as high as its largest form.
type chosenRows struct {
	commands, knobs, shape, split float32
}

// total is the height editChosen takes: what changes and what does not,
// the line that names the control, the rows of a note, a controller and
// the channel, and the buttons.
func (r chosenRows) total() float32 {
	return 32 + 36 + 36 + 36 + r.commands + r.knobs + r.shape + 32 + r.split
}

// chosenSlots measures the rows of editChosen for the page as it is. The
// rows of an axis have room only on a page with axes: a keyboard's has
// none.
func (w *window) chosenSlots(e *editor, inner float32) chosenRows {
	flowHeight := func(widths []float32) float32 {
		row := newFlow(w.chosenIndent(), inner, 0, chipH+6, 6)
		for _, wide := range widths {
			row.put(wide)
		}
		return row.y + chipH
	}
	var r chosenRows
	var commands []float32
	for _, command := range engine.Commands() {
		commands = append(commands, w.chipWidth(command.String()))
	}
	r.commands = flowHeight(commands) + 14
	// The knobs to choose from, and the most a control can do with one:
	// every way to step and turn it, and setting both its values.
	var knobs []float32
	for _, k := range e.doc.Knobs() {
		knobs = append(knobs, w.chipWidth(k.Title()))
	}
	knobs = append(knobs, w.buttonWidth(newKnobLabel))
	// The control types as one row, then how it grips, then the values
	// to set to.
	types := []string{"with the pointer"}
	for _, d := range []engine.Direction{engine.DirectionUp, engine.DirectionDown, engine.DirectionLeft, engine.DirectionRight} {
		types = append(types, "step "+steps[d], "turn "+arrows[d])
	}
	types = append(types, "set")
	moves := []float32{w.segmentsWidth(types...), w.segmentsWidth("while held", "toggle")}
	for range 2 {
		moves = append(moves, w.stepperWidth("to", "")+8)
	}
	r.knobs = flowHeight(knobs) + 14 + flowHeight(moves) + 10 + 24
	if e.doc.Profile.Match.Type != control.DeviceKeyboard {
		r.shape = 34 + 22
		r.split = float32(len(splitHelp))*17 + 6
	}
	return r
}

// editShape draws how the position of the chosen axis is read. What
// follows the position, a controller or the pitch bend, has its rest in
// the middle or not, a direction and a dead zone; what is held like a
// key, a note or a command, has a direction and the point where it
// triggers.
func (w *window) editShape(e *editor, at Spot, role Role, x, y, inner float32) float32 {
	shape := role.Shape
	again := func() { e.try(e.doc.SetShapeAt(e.layout, at, shape)) }
	follows := role.Kind == RoleController || role.Kind == RoleBend
	px := x
	toggle := func(label string, on *bool) {
		w.text(w.sans, label, px, y+2, sizeText, col(colFaint))
		px += width(w.sans, label, sizeText) + 10
		if w.pill(*on, px, y) {
			*on = !*on
			again()
		}
		px += 64
	}
	if follows && at.Half == engine.RangeWhole {
		toggle("centered", &shape.Centered)
	}
	toggle("reversed", &shape.Invert)
	if follows {
		// The dead zone is the profile's unless the axis has its own.
		toggle("own dead zone", &shape.OwnDeadzone)
		if shape.OwnDeadzone {
			zone := shape.Deadzone * 100
			delta, typed, ok, _ := w.stepper("axis deadzone "+e.layout+" "+at.Key(), "", zone, zoneSpec, px-10, y-2)
			switch {
			case ok:
				shape.Deadzone = typed / 100
				again()
			case delta != 0:
				shape.Deadzone = stepZone(zone, delta) / 100
				again()
			}
		} else {
			w.text(w.mono, percentOf(shape.Deadzone)+" (profile default)", px, y+3, sizeMono, col(colFaint))
		}
	} else {
		// Where the axis counts as pressed, in steps of a twentieth.
		trigger := shape.Threshold
		if trigger == 0 {
			trigger = 0.5
		}
		point := trigger * 100
		delta, typed, ok, _ := w.stepper("threshold "+e.layout+" "+at.Key(), "triggers at", point, thresholdSpec, px, y-2)
		switch {
		case ok:
			shape.Threshold = typed / 100
			again()
		case delta != 0:
			shape.Threshold = stepTo(point, delta, 5, 5, 95) / 100
			again()
		}
	}
	y += 34
	if follows && at.Half == engine.RangeWhole {
		line := "Centered: for sticks. The dead zone applies around the centre, pitch bend works in both directions, and a controller rests at 64."
		w.text(w.sans, fit(w.sans, line, sizeText-1, inner), x, y, sizeText-1, col(colFaint))
		y += 22
	}
	return y
}

// mouseHelp lists what the mouse does on the profile page, at its foot.
var mouseHelp = []string{
	"Click: select a control (or press it on the device). Drag: swap two controls. Ctrl + drag: copy.",
	"Right-click: make it do nothing. Ctrl + right-click: pass key through to the system, or remove a combination. Alt + right-click: restore automatic mapping.",
	"+ Combination: click keys or buttons to select or deselect them, then Add. Assign an action afterwards.",
}

// editHelp draws mouseHelp below a line across the page, after what the
// yellow rings and the channel marks mean where there are any. Notes that come and go are said
// here, below every button, so that none moves from under the pointer as
// they do.
func (w *window) editHelp(e *editor, x, y, inner float32) float32 {
	y += 8
	rl.DrawRectangleRec(rl.NewRectangle(x, y, inner, 1), col(colPanelEdge))
	y += 10
	if len(e.doubled) > 0 {
		line := "Yellow outline: several controls send the same controller or pitch bend and override each other."
		w.text(w.sans, fit(w.sans, line, sizeText-1, inner), x, y, sizeText-1, col(colUnsaved))
		y += 20
	}
	if e.marked {
		w.text(w.sans, fit(w.sans, "Number on a dark tag: plays on this fixed MIDI channel.", sizeText-1, inner), x, y, sizeText-1, col(colFaint))
		y += 20
		e.marked = false
	}
	for _, line := range mouseHelp {
		for _, l := range Wrap(line, inner, func(s string) float32 { return width(w.sans, s, sizeText-1) }) {
			w.text(w.sans, l, x, y, sizeText-1, col(colFaint))
			y += 17
		}
	}
	return y
}

// removeCombo takes a combination out of the profile, in every layout; it
// is chosen no more.
func (e *editor) removeCombo(at Spot) {
	if err := e.doc.RemoveCombo(at); err != nil {
		e.try(err)
		return
	}
	e.try(nil)
	if e.at == at {
		e.chosen = false
	}
	e.message = at.Key() + " removed from all layouts. Use Undo to restore."
}
