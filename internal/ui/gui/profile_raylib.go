//go:build (linux || windows) && (amd64 || arm64) && !cgo && !headless

package gui

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	rl "github.com/gen2brain/raylib-go/raylib"

	"github.com/gethiox/HIDI/internal/control"
	"github.com/gethiox/HIDI/internal/engine"
	"github.com/gethiox/HIDI/internal/ipc"
)

// editor is the page on which a profile is changed.
type editor struct {
	doc *ProfileDoc
	// reset is what the profile is made anew of by "Reset", and from
	// says what that is; looked up every so often (ResetSource).
	reset     []byte
	resetFrom string
	resetOK   bool
	layout    string
	// at is the control, or the half of an axis, that is chosen, if
	// chosen says that one is.
	at      Spot
	chosen  bool
	message string
	scroll  glide
	content float32 // the height of the page when it was last drawn
	// touched says that what is shown changed in this frame; the running
	// HIDI is then given it to play with.
	touched bool
	// adding says that a layout is being added, and newName is its name
	// as far as it is typed.
	adding  bool
	newName string
	naming  typing
	// held are the controls that were down at the last look, to notice a
	// new press: pressing a control of the device chooses it.
	held map[string]bool
	// building says that a combination is being put together, of the
	// keys in parts, in the order they were picked.
	building bool
	parts    []control.Code
	// looked is when the file was last compared with what is shown.
	looked time.Time
	// A control that is pressed and carried to another: pressing says
	// that the button went down on press, at pressAt; carrying that the
	// pointer has moved far enough since to mean it. over is the control
	// under the pointer in the frame being drawn, if overAny.
	pressing, carrying bool
	press              Spot
	pressAt            rl.Vector2
	over               Spot
	overAny            bool
	// offering says that the list of devices that can have a profile
	// of their own is unfolded.
	offering bool
	// saved says that the file was written in this frame; the running
	// HIDI is then asked to look at it at once.
	saved bool
	// shadow plays what the device does through an engine made of the
	// profile as it is shown, for what the page shows of it.
	shadow Shadow
	// doubled are the spots that send a controller, or bend the pitch,
	// which another control sends as well, in the frame being drawn.
	doubled map[Spot]bool
	// marks are the marks of fixed channels in the frame being drawn.
	marks []channelMark
	// renaming is the field a name of the user's is being typed in, by its
	// id, empty while none is; see editTitle. Where the name is for what
	// an axis sends, renamed is that axis and the layout.
	renaming string
	renamed  struct {
		layout string
		at     Spot
	}
	// window is how far from its middle an axis may stand to be taken
	// for one that rests there, in hundredths of its travel; 0 before
	// it was set.
	window int
	// reverse asks the detection of where axes rest to reverse an axis
	// that rests at its upper end, and not one at its lower end.
	reverse bool
	// keys says that the keys of the window are the page's in the frame
	// being drawn: no field is typed in, and nothing lies over the page.
	keys bool
	// device names the instrument the page was opened for, as
	// [EntryKey] does: the page shows what that device has and does.
	// Empty where it was opened for none, from the list of profiles.
	device string
}

// editProfile opens the page for a profile file, for the instrument that
// device names by its [EntryKey], or for none in particular.
func (w *window) editProfile(path, device string) {
	// A page that was left with changes on it is as it was left, and
	// shown for the device it is opened for now.
	if e := w.docs[path]; e != nil {
		w.edit = e
		if device != "" && device != e.device {
			e.device, e.chosen = device, false
		}
		return
	}
	doc, err := OpenProfile(path)
	if err != nil {
		w.cannotEdit(path, err)
		return
	}
	w.edit = w.addDoc(doc)
	w.edit.device = device
}

// addDoc keeps a profile that is open for changing, and the state of its
// page.
func (w *window) addDoc(doc *ProfileDoc) *editor {
	doc.ReadOnly = IsFactory(doc.Path, w.opts.Paths)
	if w.docs == nil {
		w.docs = map[string]*editor{}
	}
	e := &editor{doc: doc, layout: doc.DefaultLayout(), held: map[string]bool{}}
	w.docs[doc.Path] = e
	return e
}

// cannotEdit says on the settings sheet, which is opened for it, why a page
// does not open. The file goes by its name alone, since the line is cut where
// it is too long, and the reason is at its end.
func (w *window) cannotEdit(path string, err error) {
	w.settings.message = fmt.Sprintf("%s cannot be edited here: %v", filepath.Base(path), strings.ReplaceAll(err.Error(), "\n", " "))
	w.gear.set(true, time.Now())
	w.settings.refresh(w.opts.Paths, w.opts.Ports, time.Now(), true)
}

// offerOwn draws the button that gives a device a profile for itself
// alone, where a device plays with the profile shown that can have one.
// The button unfolds a line with those devices; a click on one makes a
// profile of the user's out of what is shown, for devices of its vendor
// and product, and opens it. It returns where the button ends, how much
// room the unfolded line takes below it, and whether the page was left
// for the new profile.
func (w *window) offerOwn(e *editor, devices []*ipc.Instrument, x, y, left, right float32) (end, below float32, gone bool) {
	var can []*ipc.Instrument
	offered := map[string]bool{}
	for _, device := range devices {
		id := device.Name + "\x00" + device.Hardware
		hardware, err := control.ParseHardwareID(device.Hardware)
		if offered[id] || err != nil || hardware.Vendor == 0 && hardware.Product == 0 {
			continue // a device that does not say what it is cannot be told apart
		}
		offered[id] = true
		can = append(can, device)
	}
	if len(can) == 0 {
		e.offering = false
		return x - 12, 0, false // nothing drawn: what follows begins at x
	}
	mark := " ▼"
	if e.offering {
		mark = " ▲"
	}
	label := "Customise for specific device" + mark
	hit, end := w.button(label, x, y)
	// Where the page was opened for one of these devices, a profile for
	// it alone is what is suggested: the button wears the tint the device
	// has in the list.
	if slices.ContainsFunc(can, func(d *ipc.Instrument) bool { return EntryKey(*d) == e.device }) {
		w.suggested(rl.NewRectangle(x, y, end-x, 24))
	}
	if hit {
		e.offering = !e.offering
	}
	if !e.offering {
		return end, 0, false
	}
	row := newFlow(left, right, y+32, 30, 8)
	for _, device := range can {
		label := fit(w.sans, device.Name, sizeText, 260)
		bw := w.buttonWidth(label)
		bx, by := row.put(bw)
		hit, _ := w.button(label, bx, by)
		if EntryKey(*device) == e.device {
			w.suggested(rl.NewRectangle(bx, by, bw, 24)) // the device the page was opened for
		}
		if !hit {
			continue
		}
		own, made, err := CustomiseFor(e.doc.Text(), w.opts.Paths.User, *device)
		if err != nil {
			e.message = strings.ReplaceAll(err.Error(), "\n", " ")
			continue
		}
		// What was shown and not saved is the new profile's now.
		if made && e.doc.Dirty() {
			e.doc.Revert()
			e.touched = true
		}
		e.offering = false
		w.settings.refresh(w.opts.Paths, w.opts.Ports, time.Now(), true)
		w.reload()
		w.edit = nil
		w.editProfile(own, EntryKey(*device))
		if w.edit != nil && made {
			w.edit.message = fmt.Sprintf("Profile for %s, based on %q.", device.Name, e.doc.Profile.Name)
		}
		return end, 0, true
	}
	return end, row.y + 30 - (y + 32) + 4, false
}

// try takes the outcome of a change: what went wrong goes to the message
// line, and what is shown now is to be played with.
func (e *editor) try(err error) {
	e.message, e.touched = "", true
	if err != nil {
		e.message = strings.ReplaceAll(err.Error(), "\n", " ")
	}
	// The layout that is shown may be gone, by a change or by taking one
	// back.
	if !slices.Contains(e.doc.Layouts(), e.layout) {
		e.layout = e.doc.DefaultLayout()
	}
}

// preview gives the running HIDI the profile as it is shown, to play with
// and to keep, if it differs from the file; otherwise the file counts again.
// The asking is done beside the drawing, the newest text for each file
// last.
func (w *window) preview(doc *ProfileDoc) {
	text := ""
	if doc.Dirty() {
		text = string(doc.Text())
	}
	w.profiles.put(doc.Path, text)
}

// freeLayoutName returns a name no layout of the profile has.
func freeLayoutName(doc *ProfileDoc) string {
	for n := len(doc.Layouts()) + 1; ; n++ {
		if name := fmt.Sprintf("Layout %d", n); !slices.Contains(doc.Layouts(), name) {
			return name
		}
	}
}

// caps are the colours of key caps for what keys do, of the colours of
// the lights as the settings in use have them, changed ones included.
func (w *window) caps() caps { return capsOf(w.settings.edit.shown.Lights.Colours) }

// drawEditor draws the page in place of the instruments.
func (w *window) drawEditor(state *ipc.Snapshot, area rl.Rectangle) {
	e := w.edit
	doc := e.doc
	w.active = state != nil && state.Active
	// The file may be changed in an editor meanwhile; the page follows.
	if now := time.Now(); now.Sub(e.looked) > settingsRefresh {
		e.looked = now
		e.reset, e.resetFrom, e.resetOK = ResetSource(doc.Profile, w.opts.Paths)
		if changed, err := doc.Reload(); err != nil {
			e.message = strings.ReplaceAll(err.Error(), "\n", " ")
		} else if changed {
			e.message = "File modified externally; reloaded."
			if !slices.Contains(doc.Layouts(), e.layout) {
				e.layout = doc.DefaultLayout()
			}
		}
	}
	// What a change in this frame leaves is given to HIDI when the frame
	// is drawn.
	defer func() {
		if e.touched {
			e.touched = false
			w.preview(doc)
		}
		if e.saved {
			e.saved = false
			// HIDI knows what was saved also where the last change did not
			// reach it: it is the same as the file, which counts again.
			w.profiles.put(doc.Path, string(doc.Text()))
			w.reload()
		}
	}()
	// The keys that take a change back, make it again, and save. They
	// reach the window only while the keyboard is not HIDI's alone, and
	// are a field's while one is typed in. Whether they are the page's is
	// told before anything is drawn: a field that Escape ends in this frame
	// is still typed in.
	e.keys = !w.deaf && !w.blocked && !e.adding && !w.typingAny()
	if e.keys && ctrlHeld() {
		shift := shiftHeld()
		switch {
		case rl.IsKeyPressed(rl.KeyZ) && !shift:
			if doc.Undo() {
				e.try(nil)
			}
		case rl.IsKeyPressed(rl.KeyZ) && shift, rl.IsKeyPressed(rl.KeyY):
			if doc.Redo() {
				e.try(nil)
			}
		case rl.IsKeyPressed(rl.KeyS):
			if doc.Dirty() {
				e.save()
			}
		}
	}
	// The line of buttons at the top stays where it is; the rest of the
	// page scrolls below it.
	x, y := float32(margin), area.Y+4
	right := area.Width - margin

	// The device that plays with this profile now, if any: its presses
	// choose a control. It is the one the page was opened for, whatever
	// profile HIDI has it play with at this moment: a profile that was
	// just made for it is its own a moment later. A page opened for no
	// device shows the first that plays with the profile.
	var device *ipc.Instrument
	var devices []*ipc.Instrument // all that play with it
	if state != nil {
		for i := range state.Instruments {
			in := &state.Instruments[i]
			if in.ProfileFile == doc.Path {
				devices = append(devices, in)
			}
			if e.device != "" && EntryKey(*in) == e.device {
				device = in
			}
		}
	}
	if device == nil && len(devices) > 0 {
		device = devices[0]
	}
	// What the profile's rule makes of that device shows with the rest.
	doc.ShowFor(DeviceControls(device))
	if device != nil {
		now := map[string]bool{}
		var down []control.Code
		for _, b := range device.Buttons {
			if b.Down && b.Part == "" {
				now[b.Name] = true
				if code, err := control.ParseCode(b.Name); err == nil {
					down = append(down, code)
				}
			}
		}
		// Not while a field is typed in: the keys typed are not choices,
		// and the user may have turned choosing by pressing off. What is
		// held is noted all the same, so that it does not choose when
		// either ends.
		choosing := !w.typingAny() && (e.building || !w.shown.NoPressChoice)
		for _, code := range down {
			if choosing && !e.held[code.String()] {
				e.pressed(code, down)
			}
		}
		e.held = now
	}

	back, end := w.button("← Back", x, y)
	if back {
		// The page stays as it is, with what is not saved, for the next
		// time it is opened; a dot on the way to it says so.
		w.edit = nil
		return
	}
	// At the right: taking back, making again, and saving.
	tools := right - 30
	if w.saveButton(doc.Dirty(), tools, y) {
		e.save()
	}
	// Back to the profile as it is saved, with nothing left to take
	// back.
	revertW := w.buttonWidth("Revert")
	tools -= revertW + 8
	if hit, _ := w.dimButton("Revert", doc.Dirty(), tools, y); hit {
		if !doc.Revert() {
			// The file counts again, with its mistakes: there is no
			// profile to show.
			w.profiles.put(doc.Path, "")
			delete(w.docs, doc.Path)
			w.edit = nil
			w.cannotEdit(doc.Path, errors.New("the file is invalid"))
			return
		}
		e.try(nil)
	}
	redoW := w.buttonWidth("Redo")
	tools -= redoW + 8
	if hit, _ := w.dimButton("Redo", doc.CanRedo(), tools, y); hit && doc.Redo() {
		e.try(nil)
	}
	undoW := w.buttonWidth("Undo")
	tools -= undoW + 6
	if hit, _ := w.dimButton("Undo", doc.CanUndo(), tools, y); hit && doc.Undo() {
		e.try(nil)
	}
	// Made anew of what it was made of, as one change that can be taken
	// back; nothing is written until it is saved.
	if e.resetOK && !doc.ReadOnly {
		label := "Reset"
		tools -= w.buttonWidth(label) + 14
		if hit, _ := w.button(label, tools, y); hit {
			if err := doc.Replace(e.reset); err != nil {
				e.try(err)
			} else {
				e.try(nil)
				e.message = "Reset to " + e.resetFrom + ". Not saved yet; use Undo to restore."
			}
		}
	}
	w.text(w.bold, doc.Profile.Name, end+14, y+2, sizeName, col(colText))
	hx := end + 14 + width(w.bold, doc.Profile.Name, sizeName) + 12
	if doc.ReadOnly && doc.Profile.Generate.Any() {
		// A factory profile with a rule: what is shown is made for the
		// device, not written anywhere.
		w.text(w.sans, "(generated)", hx-4, y+5, sizeText, col(colFaint))
		hx += width(w.sans, "(generated)", sizeText) + 8
	}
	if device != nil {
		// The device the page shows the profile for: its controls, what
		// the rule makes of them, and what it does at this moment.
		shown := fit(w.sans, "for "+device.Name, sizeText, max(tools-hx-120, 80))
		w.text(w.sans, shown, hx, y+5, sizeText, col(colAccent))
		hx += width(w.sans, shown, sizeText) + 12
	}
	w.drawPath(doc.Path, hx, y+6, tools-hx-14)

	// The second line of the header, under the buttons: what is to be
	// said, what went wrong or how things stand with saving, in sight
	// wherever the page is scrolled to; and at the right, below the
	// button that saves, whether activity on the device chooses its
	// control here.
	y = area.Y + headerHeight
	const autoLabel = "Auto select on activity"
	autoW := w.chipWidth(autoLabel)
	autoX := right - autoW
	// A way of working rather than a setting of the profile: lit in the
	// quieter green.
	if w.litChip(autoLabel, !w.shown.NoPressChoice, colSubAccent, colText, autoX, y-2) {
		w.shown.NoPressChoice = !w.shown.NoPressChoice
		w.saveShown()
	}
	w.hint(rl.NewRectangle(autoX, y-2, autoW, chipH), "Press a control on the device to select it")
	said := autoX - 12 // where what is said ends
	line := float32(statusH)
	switch {
	case doc.ReadOnly:
		// A factory profile is looked at; a copy of the user's own is
		// what gets changed.
		label := "Customise Default"
		if _, err := os.Stat(filepath.Join(w.opts.Paths.User, filepath.Base(doc.Path))); err == nil {
			label = "Edit custom profile"
		}
		hit, end := w.button(label, x, y-4)
		if hit {
			w.edit = nil
			w.customise(doc.Path, e.device)
			return
		}
		end, below, gone := w.offerOwn(e, devices, end+8, y-4, x, right)
		if gone {
			return
		}
		status := e.message
		if status == "" {
			status = "Factory profiles are read-only. Create a custom copy to make changes."
		}
		w.fitText(w.sans, status, end+12, y, sizeText, said-end-12, col(colUnsaved))
		line += below
	case !OwnProfile(doc.Profile) && len(devices) > 0:
		// A profile for a kind of device, with a device of that kind
		// playing: the device can have one for itself alone.
		end, below, gone := w.offerOwn(e, devices, x, y-4, x, right)
		if gone {
			return
		}
		w.fitText(w.sans, e.status(), end+12, y, sizeText, said-end-12, col(colUnsaved))
		line += below
	default:
		w.fitText(w.sans, e.status(), x, y, sizeText, said-x, col(colUnsaved))
	}

	body := area
	body.Y = y + line
	body.Height = area.Y + area.Height - body.Y
	e.scroll.Target -= w.wheel(body) * 60
	e.scroll.Clamp(e.content - body.Height)
	if e.scroll.Step(w.dt) {
		w.moving = true
	}
	scrolled := float32(int(e.scroll.At))
	if scrolled > 0 {
		// What scrolled away goes under the header.
		rl.DrawRectangle(0, int32(body.Y)-1, int32(area.Width), 1, col(colPanelEdge))
	}
	w.clip(body)
	defer w.unclip()
	y = body.Y - scrolled + 6

	// What an instrument starts with.
	d := doc.Profile.Engine.Defaults
	const defaults = "Default state:"
	w.text(w.sans, defaults, x, y+5, sizeText, col(colText))
	sx := x + width(w.sans, defaults, sizeText) + 16
	for _, field := range []struct {
		label, key string
		value      int
		spec       numberSpec
	}{
		{"octave", "octave", d.Octave, numberSpec{lo: -engine.MaxOctave, hi: engine.MaxOctave, whole: true, plus: true}},
		{"transpose", "transpose", d.Transpose, numberSpec{lo: -engine.MaxTranspose, hi: engine.MaxTranspose, whole: true, plus: true}},
		{"channel", "channel", int(d.Channel) + 1, numberSpec{lo: 1, hi: 16, whole: true}},
		{"velocity", "velocity", int(d.Velocity), numberSpec{lo: 1, hi: 127, whole: true}},
	} {
		// On the next line where the page is too narrow for all four.
		if need := w.stepperWidth(field.label, ""); sx > x && sx+need > right {
			sx, y = x, y+34
		}
		delta, typed, ok, end := w.stepper("profile "+field.key, field.label, float64(field.value), field.spec, sx, y)
		switch {
		case ok:
			e.try(doc.SetDefault(field.key, int(typed)))
		case delta != 0:
			e.try(doc.SetDefault(field.key, field.value+delta))
		}
		sx = end + 22
	}
	if doc.Profile.Match.Type != control.DeviceKeyboard {
		// The dead zone of every axis that names none of its own, in
		// percent: the buttons go by 5, any can be typed.
		if need := w.stepperWidth("dead zone", "%"); sx > x && sx+need > right {
			sx, y = x, y+34
		}
		zone := doc.Profile.Deadzone * 100
		delta, typed, ok, _ := w.stepper("profile deadzone", "dead zone", zone, zoneSpec, sx, y)
		switch {
		case ok:
			e.try(doc.SetDeadzone(typed / 100))
		case delta != 0:
			e.try(doc.SetDeadzone(stepZone(zone, delta) / 100))
		}
	}
	y += 40

	y = w.editLayouts(e, device, x, y, right)

	// The controls: a keyboard as a keyboard, anything else as a list.
	e.overAny, e.marks = false, e.marks[:0]
	now := liveOf(device)
	e.shadow.Follow(doc, e.layout, float64(w.settings.edit.shown.Input.Hysteresis)/100, device)
	if doc.Profile.Match.Type == control.DeviceKeyboard {
		y = w.editKeyboard(e, now, x, y, right-x)
	} else {
		y = w.editControls(e, device, now, x, y, right-x)
	}
	w.drawMarks(e)
	// Above everything else on the page, also what is drawn below.
	defer w.carry(e, device)
	y += 14
	y = w.editChosen(e, device, x, y, right-x)
	y = w.editKnobs(e, device, x, y, right-x)
	y = w.editHelp(e, x, y, right-x)

	e.content = y + scrolled - body.Y + 12
}

// headerHeight is the height of the line of buttons at the top of a
// profile's page, and statusH of the line below it, which say what is to
// be said: neither scrolls.
const (
	headerHeight = 38
	statusH      = 28
)

// status is what the line below the buttons says of a profile that can
// be changed: the message, or else how things stand with saving.
func (e *editor) status() string {
	switch {
	case e.message != "":
		return e.message
	case e.doc.Elsewhere:
		return "Unsaved changes. The file was also modified externally; saving will overwrite it."
	case e.doc.Dirty():
		return "Unsaved changes. HIDI is already using them."
	}
	return ""
}

// save writes the profile and says what came of it.
func (e *editor) save() {
	e.message, e.saved = "", true
	if err := e.doc.Save(); err != nil {
		e.message, e.saved = strings.ReplaceAll(err.Error(), "\n", " "), false
	}
}

// editLayouts draws the layouts: which one is shown, which one an
// instrument starts with, which one the device plays in now, edged white
// as a control the device holds is, and the buttons that add one, remove
// the one shown, and move it in the row the player steps through. The
// layout shown is the one chosen here, whatever the device does.
func (w *window) editLayouts(e *editor, device *ipc.Instrument, x, y, right float32) float32 {
	doc := e.doc
	w.text(w.sans, "layouts", x, y+3, sizeText, col(colFaint))
	start := x + width(w.sans, "layouts", sizeText) + 12
	row := newFlow(start, right, y, chipH+10, 0)
	layouts := doc.Layouts()
	first := doc.DefaultLayout()
	for _, name := range layouts {
		// The name, a box that makes the layout the first one played,
		// and behind the one that is, the word for it.
		note := ""
		if name == first {
			note = "default"
		}
		itemW := w.chipWidth(name) + 6 + 16 + 14
		if note != "" {
			itemW += width(w.sans, note, sizeText-2) + 6
		}
		lx, y := row.put(itemW)
		if w.chip(name, name == e.layout, lx, y) {
			e.layout = name
		}
		if device != nil && device.Layout == name {
			rl.DrawRectangleRoundedLinesEx(rl.NewRectangle(lx, y, w.chipWidth(name), chipH), 0.4, 6, 2, col(colText))
		}
		bx := lx + w.chipWidth(name) + 6
		if w.checkbox(name == first, bx, y+1, 16) && name != first && !doc.ReadOnly {
			e.try(doc.SetDefaultLayout(name))
		}
		if note != "" {
			w.text(w.sans, note, bx+22, y+4, sizeText-2, col(colFaint))
		}
	}
	y = row.y + chipH + 12

	// What can be done with the layout that is shown. Every button
	// takes its place whether it was clicked or not: one drawn where
	// the clicked one is would take the same click.
	lx := start
	at := slices.Index(layouts, e.layout)
	can := !doc.ReadOnly // a factory profile is only looked at
	moveLeft, end := w.dimButton("← Move left", can && at > 0, lx, y)
	moveRight, end := w.dimButton("Move right →", can && at >= 0 && at < len(layouts)-1, end+6, y)
	remove, end := w.dimButton("Remove \""+e.layout+"\"", can && len(layouts) > 1, end+6, y)
	lx = end + 18
	switch {
	case moveLeft:
		e.try(doc.MoveLayout(e.layout, -1))
	case moveRight:
		e.try(doc.MoveLayout(e.layout, 1))
	case remove:
		e.try(doc.RemoveLayout(e.layout))
	}
	if !e.adding {
		if hit, _ := w.dimButton("+ Add a layout", can, lx, y); hit {
			e.adding = true
			e.naming.start(freeLayoutName(doc))
		}
		return y + 38
	}
	// The name of the new layout: there is one to begin with, selected,
	// so that what is typed takes its place. Add and Cancel belong to the
	// field; a click anywhere else drops the new layout, as Escape does.
	name := e.naming.text()
	field := rl.NewRectangle(lx, y, max(width(w.mono, name, sizeMono)+24, 140), 24)
	addAt := rl.NewRectangle(field.X+field.Width+8, y, w.buttonWidth("Add"), 24)
	cancelAt := rl.NewRectangle(addAt.X+addAt.Width+6, y, w.buttonWidth("Cancel"), 24)
	_, ended := w.field(&e.naming, field, &e.newName, fieldLook{rules: fieldRules{most: 32}, with: []rl.Rectangle{addAt, cancelAt}})
	add, _ := w.button("Add", addAt.X, y)
	cancel, _ := w.button("Cancel", cancelAt.X, y)
	switch {
	case add || ended == accepted:
		if add {
			name = e.naming.text()
		} else {
			name = e.newName
		}
		name = strings.TrimSpace(name)
		e.try(doc.AddLayout(name, e.layout))
		if slices.Contains(doc.Layouts(), name) {
			e.layout, e.adding, e.naming.on = name, false, false
		} else if !e.naming.on {
			e.naming.start(name) // refused: typed again, the message says why
		}
	case cancel || ended == cancelled:
		e.adding, e.naming.on = false, false
	}
	return y + 38
}

// pressed takes a control just pressed on the device, while the controls
// in down are down. A combination being put together gets the key, or
// loses it where it had it; else the control is chosen, and a key pressed
// while Ctrl, Shift, Alt or the Windows key is held is chosen with them
// where the profile has that combination. Only "+ Combination" makes one.
func (e *editor) pressed(code control.Code, down []control.Code) {
	if e.building {
		// As a click on it: in, or out again.
		if code.Kind == control.KindKey {
			e.pick(code)
		}
		return
	}
	var with []control.Code
	if code.Kind == control.KindKey && !IsModifier(code) {
		for _, c := range down {
			if IsModifier(c) {
				with = append(with, c)
			}
		}
	}
	at := Combo(code, with)
	if at.With != "" && !slices.Contains(e.doc.Combos(), at) {
		at = Whole(code)
	}
	e.at, e.chosen = at, true
}

// pick adds a key to the combination being put together, or takes it out
// again.
func (e *editor) pick(code control.Code) {
	if i := slices.Index(e.parts, code); i >= 0 {
		e.parts = slices.Delete(e.parts, i, i+1)
		return
	}
	e.parts = append(e.parts, code)
}

// suggested lays the green tint of what is suggested over a button.
func (w *window) suggested(r rl.Rectangle) {
	rl.DrawRectangleRounded(r, 0.35, 6, colA(colAccent, 60))
	rl.DrawRectangleRoundedLinesEx(r, 0.35, 6, 1.5, colA(colAccent, 200))
}
