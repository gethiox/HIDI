//go:build (linux || windows) && (amd64 || arm64) && !cgo && !headless

package gui

import (
	"context"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"time"

	rl "github.com/gen2brain/raylib-go/raylib"

	"github.com/gethiox/HIDI/internal/config"
	"github.com/gethiox/HIDI/internal/control"
	"github.com/gethiox/HIDI/internal/ipc"
	"github.com/gethiox/HIDI/internal/light"
	"github.com/gethiox/HIDI/internal/output"
	"github.com/gethiox/HIDI/internal/output/serialmidi"
	"github.com/gethiox/HIDI/internal/settings"
)

// settingsView is what the settings page shows: the settings file and the
// profiles as they are on disk, read anew every so often while the page is
// open, since they may be changed by hand meanwhile.
type settingsView struct {
	loaded time.Time
	exists bool // HIDI's directory is in use
	// edit holds the settings as the file has them and as the sheet
	// shows them; they differ until the user saves.
	edit     pending
	problem  string // what is wrong with the settings file
	profiles []*config.Profile
	broken   []config.Problem
	message  string // the outcome of the last thing the user did here
	scroll   glide
	content  float32 // the height of the page when it was last drawn
	// capture is the toggle combination being taken from the keys the
	// user presses, or nil.
	capture *capture
	// ports are the MIDI ports that exist, and portsErr why they cannot
	// be listed.
	ports    []output.Port
	portsErr string
	// serial are the serial ports that exist.
	serial []string
	// colour is the name of the colour of the lights that is being
	// changed, and slide the slider that is held: 1, 2 or 3 for red,
	// green and blue, 0 for none.
	colour string
	slide  int
	// address is the field the address of the OpenRGB server is typed
	// into.
	address typing
	// receiver is the field the address of a network receiver to add is
	// typed into.
	receiver typing
}

const settingsRefresh = 2 * time.Second

func (v *settingsView) refresh(p settings.Paths, list func() ([]output.Port, error), now time.Time, force bool) {
	if !force && (now.Sub(v.loaded) < settingsRefresh || v.slide != 0) {
		return // a colour that is being changed is not on disk yet
	}
	v.loaded = now
	v.ports, v.portsErr = nil, ""
	if list != nil {
		ports, err := list()
		if err != nil {
			v.portsErr = err.Error()
		}
		for _, port := range ports {
			// HIDI's own instruments are not somewhere to send to.
			if !strings.HasPrefix(port.Name, "HIDI ") {
				v.ports = append(v.ports, port)
			}
		}
	}
	defer func() {
		v.serial = serialmidi.Ports()
		// Another one may be named in the file.
		if port := v.edit.shown.Output.SerialPort; !slices.Contains(v.serial, port) {
			if _, err := os.Stat(port); err == nil {
				v.serial = append([]string{port}, v.serial...)
			}
		}
	}()
	v.exists = p.Root != "" && settings.Managed(p)
	v.problem, v.profiles, v.broken = "", nil, nil
	if !v.exists {
		v.edit.load(settings.Default())
		return
	}
	s, err := settings.Load(p.Settings)
	if err != nil {
		v.problem = err.Error()
	}
	v.edit.load(s)
	v.profiles, v.broken = config.LoadKinds(p.Factory, p.User)
}

// drawGear draws the wheel that opens the settings and handles the click
// on it. It is faint, brighter under the pointer, and turns while the
// settings are open.
func (w *window) drawGear(sw float32) {
	now := time.Now()
	const size = 30
	area := rl.NewRectangle(sw-margin-size, (headerH-size)/2, size, size)
	over := w.hovered(area)
	if over {
		w.setCursor(rl.MouseCursorPointingHand)
	}
	if w.clicked(area) {
		w.gear.set(!w.gear.open, now)
		if w.gear.open {
			w.settings.message, w.settings.capture = "", nil
			w.settings.refresh(w.opts.Paths, w.opts.Ports, now, true)
		}
	}
	angle := float32(w.gear.advance(now))

	ink := colA(colFaint, 110)
	switch {
	case over:
		ink = col(colText)
	case w.gear.open:
		ink = col(colFaint)
	}
	// The gear is a picture, turned; raylib turns clockwise for growing
	// angles.
	picture := w.cog
	rl.DrawTexturePro(picture, rl.NewRectangle(0, 0, float32(picture.Width), float32(picture.Height)),
		rl.NewRectangle(area.X+size/2, area.Y+size/2, size, size), rl.NewVector2(size/2, size/2), angle, ink)
	// Settings that were changed and not saved wait behind it.
	if !w.gear.open && w.settings.exists && w.settings.edit.Dirty() {
		rl.DrawCircleV(rl.NewVector2(area.X+size-2, area.Y+3), 4.5, col(colUnsaved))
	}
}

func (w *window) open(path string) {
	if err := openPath(path); err != nil {
		w.settings.message = fmt.Sprintf("Failed to open %s: %v", path, err)
	} else {
		w.settings.message = ""
	}
}

// set takes a change to the settings. It is in use at once: this window
// follows what is its own, and the running HIDI is given the settings as
// they are shown. Nothing is written; that is what saving is for.
func (w *window) set(s settings.Settings) {
	w.settings.edit.shown = clone(s)
	w.settings.message = ""
	w.useSettings()
}

// useSettings makes the window and the running HIDI behave by the settings as
// the sheet shows them, saved or not.
func (w *window) useSettings() {
	w.useLocal()
	s := w.settings.edit.shown
	// Settings with a mistake in them, an address half typed for one,
	// wait until they are right.
	if len(s.Check()) > 0 {
		return
	}
	w.tried.put(struct{}{}, string(s.Text()))
}

// useLocal makes this window go by the settings that are its own.
func (w *window) useLocal() {
	s := w.settings.edit.shown
	w.pace.limit, w.pace.background = s.Window.FPS, s.Window.BackgroundFPS
	if s.Window.Scale >= settings.MinScale && s.Window.Scale <= settings.MaxScale {
		w.wantScale = float32(s.Window.Scale) / 100
	}
	w.newest.on = s.Window.CheckUpdates
	w.names = s.Window.ControlNames
}

// saveSettings writes the settings as they are shown into the settings
// file, and does nothing else: they are in use since they were changed.
func (w *window) saveSettings() {
	v := &w.settings
	if !v.edit.Dirty() {
		return
	}
	if err := settings.Save(w.opts.Paths.Settings, v.edit.shown); err != nil {
		v.message = strings.ReplaceAll(err.Error(), "\n", " ")
		return
	}
	// Nothing else: the settings are in use already, and saving only
	// keeps them.
	v.message = "Saved."
	v.edit.disk = clone(v.edit.shown)
}

// drawOverlay draws the settings as a sheet over the body of the window:
// smaller than it, so that the instruments show around it, and not quite
// opaque, so that they show through. A click beside the sheet closes it.
func (w *window) drawOverlay(state *ipc.Snapshot, body rl.Rectangle) {
	inset := min(max(body.Width*0.05, 14), 60)
	sheet := rl.NewRectangle(body.X+inset, body.Y+6, body.Width-2*inset, body.Height-18)
	if sheet.Height < 60 {
		sheet = rl.NewRectangle(body.X, body.Y, body.Width, body.Height)
	}
	rl.DrawRectangleRec(body, rl.NewColor(0, 0, 0, 70))
	roundness := 20 / min(sheet.Width, sheet.Height)
	rl.DrawRectangleRounded(sheet, roundness, 8, colA(colBar, 238))
	rl.DrawRectangleRoundedLinesEx(sheet, roundness, 8, w.hair(), col(colPanelEdge))
	if rl.IsMouseButtonPressed(rl.MouseButtonLeft) && w.hovered(body) && !w.hovered(sheet) {
		w.gear.set(false, time.Now())
		return
	}
	// Saving has the upper right corner of the sheet, over the page that
	// scrolls below it, which is deaf where the buttons are.
	v := &w.settings
	dirty := v.exists && v.problem == "" && v.edit.Dirty()
	const disk = 32
	button := rl.NewRectangle(sheet.X+sheet.Width-disk-22, sheet.Y+12, disk+12, disk+12)
	drop := rl.NewRectangle(button.X-70, button.Y+8, 62, 28)
	corner := rl.NewRectangle(drop.X-8, sheet.Y, sheet.X+sheet.Width-drop.X+8, button.Height+22)
	w.deaf = w.hovered(corner)
	w.drawSettings(state, rl.NewRectangle(sheet.X+2, sheet.Y+2, sheet.Width-4, sheet.Height-4))
	w.deaf = false

	ink := col(colText)
	if dirty {
		ink = col(colUnsaved)
	}
	rl.DrawRectangleRounded(button, 0.25, 6, colA(colBar, 235))
	if dirty && w.hovered(button) {
		w.setCursor(rl.MouseCursorPointingHand)
		rl.DrawRectangleRounded(button, 0.25, 6, col(colPanelEdge))
	}
	drawFloppy(button.X+6, button.Y+6, disk/16, ink)
	control := ctrlHeld()
	if dirty && (w.clicked(button) || control && rl.IsKeyPressed(rl.KeyS)) {
		w.saveSettings()
	}
	if dirty {
		rl.DrawRectangleRounded(drop, 0.35, 6, colA(colBar, 235))
		if hit, _ := w.button("Revert", drop.X, drop.Y+2); hit {
			v.edit.drop()
			v.message = ""
			w.useSettings()
		}
	}
}

// toggleItem is a setting that is a yes or a no.
type toggleItem struct {
	name, about string
	value       *bool
	// only names the system the setting applies to, as runtime.GOOS
	// has it; empty for every system. Elsewhere the setting is shown
	// faintly and cannot be changed.
	only string
}

// sheet is the settings page while it is drawn: where the next thing
// goes, and the settings as they are shown, which the things drawn change.
type sheet struct {
	*window
	area rl.Rectangle
	// x and right are the edges of what is drawn, and y where the next
	// thing goes.
	x, y, right float32
	// editable says that the settings can be changed: there is a file
	// for them, without mistakes.
	editable bool
	// s are the settings as shown; changed hands them on.
	s *settings.Settings
}

// changed takes the settings over as the sheet has changed them.
func (sh *sheet) changed() { sh.window.set(*sh.s) }

// section begins a group of settings: a line from edge to edge of the
// sheet, and the name of the group.
func (sh *sheet) section(title string) {
	sh.y += 4
	rl.DrawRectangleRec(rl.NewRectangle(sh.area.X, sh.y, sh.area.Width, 1), col(colPanelEdge))
	rl.DrawRectangleRec(rl.NewRectangle(sh.area.X, sh.y+1, sh.area.Width, 34), colA(colPanel, 150))
	sh.text(sh.bold, title, sh.x, sh.y+9, sizeName, col(colText))
	sh.y += 50
}

// row draws the name of a setting and returns where its value goes.
func (sh *sheet) row(name, about string) float32 {
	sh.fitText(sh.sans, name, sh.x, sh.y+2, sizeText, sh.valueX-10, col(colText))
	if about != "" {
		sh.fitText(sh.sans, about, sh.x, sh.y+20, sizeText-2, sh.valueX-10, col(colFaint))
	}
	return sh.x + sh.valueX
}

// switches draws settings that are a yes or a no: two beside each other
// where the sheet is wide enough for that, one below the other where it
// is not.
func (sh *sheet) switches(items ...toggleItem) {
	columns := 1
	if sh.right-sh.x >= 620 {
		columns = 2
	}
	cell := (sh.right - sh.x) / float32(columns)
	for i := 0; i < len(items); i += columns {
		high := float32(32)
		for j := i; j < min(i+columns, len(items)); j++ {
			item := items[j]
			if item.about != "" {
				high = 46
			}
			cx := sh.x + float32(j-i)*cell
			room := cell - 50 - 16
			name, about := fit(sh.sans, item.name, sizeText, room), fit(sh.sans, item.about, sizeText-2, room)
			wide := max(width(sh.sans, name, sizeText), width(sh.sans, about, sizeText-2))
			if item.only != "" && item.only != runtime.GOOS {
				// Not for this system: shown, and not to be changed.
				sh.frozen(rl.NewRectangle(cx, sh.y, 40, 20), *item.value)
				sh.fitText(sh.sans, item.name, cx+50, sh.y+2, sizeText, room, col(colOff))
				if about != "" {
					sh.fitText(sh.sans, item.about, cx+50, sh.y+20, sizeText-2, room, col(colOff))
				}
				continue
			}
			// The words beside a switch take the click too.
			if sh.toggle(rl.NewRectangle(cx, sh.y, 40, 20), *item.value, colOn, rl.NewRectangle(cx, sh.y-2, 50+wide, 24)) && sh.editable {
				*item.value = !*item.value
				sh.changed()
			}
			sh.fitText(sh.sans, item.name, cx+50, sh.y+2, sizeText, room, col(colText))
			if about != "" {
				sh.fitText(sh.sans, item.about, cx+50, sh.y+20, sizeText-2, room, col(colFaint))
			}
		}
		sh.y += high
	}
	sh.y += 6
}

// choices draws a row of buttons of which one is chosen, beginning at
// vx, and reports the one that was clicked.
func (sh *sheet) choices(vx float32, chosen int, values []int, label func(int) string) (int, bool) {
	picked, hit, _ := sh.choicesTo(vx, chosen, values, label)
	return picked, hit
}

// choicesTo is choices that also says where the row ends. The row holds
// as many of the values as there is room for.
func (sh *sheet) choicesTo(vx float32, chosen int, values []int, label func(int) string) (int, bool, float32) {
	var items []segment
	room := sh.right - vx
	for _, value := range values {
		text := label(value)
		if room -= sh.chipWidth(text); room < 0 {
			break
		}
		items = append(items, segment{label: text, on: chosen == value})
	}
	i, end := sh.segments(items, mainChoice, vx, sh.y)
	if i < 0 || !sh.editable || items[i].on {
		return 0, false, end + 6
	}
	return values[i], true, end + 6
}

// choicesOrTyped is a row of choices with a field behind it, "custom",
// for a number that is not among them: the field shows the number in
// use, and one typed there, within spec, is taken with Enter.
func (sh *sheet) choicesOrTyped(name string, vx float32, value *int, values []int, label func(int) string, spec numberSpec) {
	sh.choicesOrTypedAs(name, vx, value, *value, values, label, spec)
}

// choicesOrTypedAs is choicesOrTyped whose field shows another number than the
// value, for one that stands for something else.
func (sh *sheet) choicesOrTypedAs(name string, vx float32, value *int, shown int, values []int, label func(int) string, spec numberSpec) {
	picked, hit, end := sh.choicesTo(vx, *value, values, label)
	if hit {
		*value = picked
		sh.changed()
	}
	w := sh.window
	ink := colFaint
	if !slices.Contains(values, *value) {
		ink = colText // the number in use is this one
	}
	end += 8
	w.text(w.sans, "custom", end, sh.y+2, sizeText-1, col(ink))
	end += width(w.sans, "custom", sizeText-1) + 8
	if typed, ok, _ := w.numberField("settings "+name, float64(shown), spec, !sh.editable, end, sh.y-2); ok && int(typed) != shown {
		*value = int(typed)
		sh.changed()
	}
}

func percent(n int) string { return fmt.Sprintf("%d%%", n) }

// percentOf writes a part of a whole, from 0 to 1, in hundredths.
func percentOf(part float64) string { return percent(int(math.Round(part * 100))) }

// drawSettings draws the settings page: sections one below the other,
// each under a line across the sheet.
func (w *window) drawSettings(state *ipc.Snapshot, area rl.Rectangle) {
	v := &w.settings
	p := w.opts.Paths
	v.refresh(p, w.opts.Ports, time.Now(), false)

	// The page is as long as it was when last drawn, which is what the
	// scrolling is held to before anything is drawn.
	v.scroll.Target -= w.wheel(area) * 60
	v.scroll.Clamp(v.content - area.Height)
	if v.scroll.Step(w.dt) {
		w.moving = true
	}
	scrolled := float32(int(v.scroll.At))
	w.clip(area)
	defer w.unclip()

	shown := clone(v.edit.shown)
	sh := &sheet{
		window: w, area: area,
		x: area.X + margin, y: area.Y + 12 - scrolled, right: area.X + area.Width - margin,
		editable: v.exists && v.problem == "",
		s:        &shown,
	}
	defer func() { v.content = sh.y + scrolled - area.Y + 14 }()
	// Where the value of a setting begins, beside its name: less far in
	// on a narrow sheet.
	w.valueX = min(300, (sh.right-sh.x)*0.46)

	w.text(w.bold, "Settings", sh.x, sh.y, sizeName, col(colText))
	sh.y += 26
	if p.Root == "" {
		w.text(w.sans, "No settings directory available. Using built-in defaults.", sh.x, sh.y, sizeText, col(colFaint))
		return
	}
	if !v.exists {
		w.text(w.sans, "Settings directory does not exist yet. It is created on first start.", sh.x, sh.y, sizeText, col(colFaint))
		sh.y += 30
	}
	if v.problem != "" {
		for line := range strings.SplitSeq("settings.toml is invalid. Showing defaults:\n"+v.problem, "\n") {
			w.text(w.sans, line, sh.x, sh.y, sizeText, col(AnsiColour(91)))
			sh.y += 18
		}
		sh.y += 8
	}
	// The outcome of the last change has a line of its own that is always
	// there, so that nothing below moves when it appears.
	message := v.message
	if message == "" && v.edit.Dirty() && v.exists {
		message = "Changes are active but not saved."
	}
	w.fitText(w.sans, message, sh.x, sh.y, sizeText, sh.right-sh.x-130, col(AnsiColour(93)))
	sh.y += 28

	sh.general(state)
	sh.windowSettings()
	sh.devices(state)
	sh.midi(state)
	sh.lights(state)
	sh.profiles()
}

// general draws what turns HIDI on and off, and when.
func (sh *sheet) general(state *ipc.Snapshot) {
	w, v := sh.window, &sh.window.settings
	sh.section("General")
	toggleNames := make([]string, len(sh.s.Input.Toggle))
	for i, c := range sh.s.Input.Toggle {
		toggleNames[i] = strings.TrimPrefix(c.String(), "KEY_")
	}
	// The toggle is each profile's own unless one is named here for
	// every device.
	vx := sh.row("Global toggle key", "")
	combination := strings.Join(toggleNames, " + ")
	if combination == "" {
		combination = "per profile"
	}
	if state == nil && v.capture != nil {
		// HIDI went away; what was pressed so far is not a combination.
		v.capture, v.message = nil, "HIDI is not running. Toggle key not changed."
	}
	switch {
	case v.capture != nil:
		// The keys are taken from what the keyboards of the running HIDI
		// report, which is what the combination will be looked for in.
		if v.capture.step(keysDown(state)) {
			sh.s.Input.Toggle = nil
			for _, name := range v.capture.keys {
				if code, err := control.ParseCode(name); err == nil {
					sh.s.Input.Toggle = append(sh.s.Input.Toggle, code)
				}
			}
			v.capture = nil
			sh.changed()
			break
		}
		pressed := "Press the key combination, then release"
		if len(v.capture.keys) > 0 {
			names := make([]string, len(v.capture.keys))
			for i, name := range v.capture.keys {
				names[i] = strings.TrimPrefix(name, "KEY_")
			}
			pressed = strings.Join(names, " + ") + " …"
		}
		w.text(w.mono, pressed, vx, sh.y+3, sizeMono, col(AnsiColour(93)))
		if hit, _ := w.button("Cancel", vx+width(w.mono, pressed, sizeMono)+14, sh.y-2); hit {
			v.capture = nil
		}
	case state == nil:
		w.text(w.mono, combination, vx, sh.y+3, sizeMono, col(colText))
		w.text(w.sans, "HIDI must be running to change this", vx+width(w.mono, combination, sizeMono)+14, sh.y+3, sizeText-2, col(colFaint))
	default:
		w.text(w.mono, combination, vx, sh.y+3, sizeMono, col(colText))
		label := "Set…"
		if len(sh.s.Input.Toggle) > 0 {
			label = "Change…"
		}
		hit, end := w.button(label, vx+width(w.mono, combination, sizeMono)+14, sh.y-2)
		if hit && sh.editable {
			v.capture, v.message = &capture{}, ""
		}
		if len(sh.s.Input.Toggle) > 0 {
			// Back to what the profiles say.
			if hit, _ := w.button("Use profile keys", end+8, sh.y-2); hit && sh.editable {
				sh.s.Input.Toggle = nil
				sh.changed()
			}
		}
	}
	sh.y += 48
	sh.switches(
		toggleItem{"Toggle on tap only", "hold to pass the key to the system", &sh.s.Input.ToggleTap, ""},
		toggleItem{"Turn on at startup", "", &sh.s.Input.StartOn, ""},
		toggleItem{"Stay off after screen lock", "", &sh.s.Input.StayOffAfterLock, ""},
		toggleItem{"Reset pitch bend when turned off", "", &sh.s.Output.ResetPitchBend, ""},
		toggleItem{"Reset controllers when turned off", "", &sh.s.Output.ResetControllers, ""},
	)
}

// devices draws what is done with the devices, and which of them play.
func (sh *sheet) devices(state *ipc.Snapshot) {
	w := sh.window
	sh.section("Devices")
	sh.switches(
		toggleItem{"Block keyboard typing", "not applied to keyboards without a toggle key", &sh.s.Input.GrabKeyboards, ""},
		toggleItem{"Exclusive game controller access", "Linux only", &sh.s.Input.GrabGamepads, "linux"},
	)
	sh.y = w.drawDeviceList(state, sh.s, sh.editable, sh.x, sh.y, sh.right)
	// Devices remembered by their model rather than their port, kind by
	// kind: two of one model then share their switch and their lights.
	keyboards := slices.Contains(sh.s.Devices.ByModel, "keyboard")
	gamepads := slices.Contains(sh.s.Devices.ByModel, "gamepad")
	sh.switches(
		toggleItem{"Remember keyboards by model", "", &keyboards, ""},
		toggleItem{"Remember game controllers by model", "", &gamepads, ""},
	)
	var kinds []string
	for _, k := range []struct {
		on   bool
		kind string
	}{{keyboards, "keyboard"}, {gamepads, "gamepad"}} {
		if k.on {
			kinds = append(kinds, k.kind)
		}
	}
	if !slices.Equal(kinds, sh.s.Devices.ByModel) && (len(kinds) > 0 || len(sh.s.Devices.ByModel) > 0) {
		sh.s.Devices.ByModel = kinds
		sh.changed()
	}
	// The numbers of the input: how far an axis has to move in learning
	// mode, the hysteresis of axes that act as buttons, the step of the
	// velocity, and how fast keys move knobs. Typed, and taken with Enter; out of range, a number is
	// red.
	// A slider beside each covers what makes sense to choose; a number
	// beyond that, as far as the setting may go, is typed.
	for _, n := range []struct {
		name, label, about string
		value              *int
		spec               numberSpec
		slide              slideSpec
	}{
		{"learn threshold", "Learning mode threshold", "",
			&sh.s.Input.LearnThreshold, numberSpec{lo: 1, hi: settings.MaxLearnThreshold, whole: true, unit: "%"}, slideSpec{lo: 1, hi: settings.MaxLearnThreshold}},
		{"hysteresis", "Axis button hysteresis", "",
			&sh.s.Input.Hysteresis, numberSpec{lo: 0, hi: 100, whole: true, unit: "%"}, slideSpec{lo: 0, hi: 50}},
		{"velocity step", "Velocity step", "",
			&sh.s.Input.VelocityStep, numberSpec{lo: 1, hi: 127, whole: true}, slideSpec{lo: 1, hi: 64}},
		{"knob step", "Step size", "",
			&sh.s.Knobs.StepSize, numberSpec{lo: 1, hi: settings.MaxKnobStep, whole: true}, slideSpec{lo: 1, hi: 32}},
		{"knob turn time", "Turn time", "time for full range",
			&sh.s.Knobs.TurnTime, numberSpec{lo: settings.MinKnobTime, hi: settings.MaxKnobTime, whole: true, unit: "ms"}, slideSpec{lo: 100, hi: 3000, log: true}},
		{"knob travel", "Pointer travel per turn", "in mouse counts; full touchpad width = 600",
			&sh.s.Knobs.PointerTravel, numberSpec{lo: settings.MinTravel, hi: settings.MaxTravel, whole: true}, slideSpec{lo: 100, hi: 3000, log: true}},
	} {
		if n.name == "knob step" {
			sh.section("Virtual knobs")
		}
		vx := sh.row(n.label, n.about)
		typed, ok, end := w.numberField("settings "+n.name, float64(*n.value), n.spec, !sh.editable, vx, sh.y-2)
		if ok && int(typed) != *n.value {
			*n.value = int(typed)
			sh.changed()
		}
		// Every slider starts in one column, past the widest unit.
		sx := max(end, vx+w.numberWidth()+4+width(w.mono, "ms", sizeMono)) + 24
		if room := min(sh.right-sx-12, 260); room >= 80 {
			if v, ok := w.slider("settings "+n.name, float64(*n.value), n.slide, rl.NewRectangle(sx, sh.y-2, room, 24), sh.editable); ok {
				*n.value = int(v)
				sh.changed()
			}
		}
		sh.y += 46
	}
	sh.switches(
		toggleItem{"Lock pointer while turning", "", &sh.s.Knobs.LockPointer, ""},
		toggleItem{"Anchor pointer at knob ends", "movement past the end must be reversed first", &sh.s.Knobs.AnchorPointer, ""},
		toggleItem{"Right mouse button releases the pointer", "right-click to release the pointer from a virtual knob", &sh.s.Knobs.RightButtonReleases, ""},
	)
}

// network draws whom HIDI sends to over the network: the receivers it
// connects to by itself, which a click removes, a field to add one, and how
// the session stands.
func (sh *sheet) network(state *ipc.Snapshot) {
	w, v := sh.window, &sh.window.settings
	var now *ipc.Network
	if state != nil {
		now = state.Network
	}
	vx := sh.row("Network receivers", "HIDI connects to these; others can connect to HIDI")
	items := newFlow(vx, sh.right, sh.y, chipH+6, 6)
	for i, address := range sh.s.Output.NetworkConnect {
		label := address
		if now != nil && slices.Contains(now.Missing, address) {
			label += " (unavailable)"
		}
		px, py := items.put(w.chipWidth(label))
		if w.chip(label, true, px, py) && sh.editable {
			sh.s.Output.NetworkConnect = slices.Delete(slices.Clone(sh.s.Output.NetworkConnect), i, i+1)
			sh.changed()
			break
		}
	}
	const fieldW = 200
	addW := w.buttonWidth("Add")
	fx, fy := items.put(fieldW + 8 + addW)
	add, _ := w.button("Add", fx+fieldW+8, fy-2)
	typed := ""
	look := fieldLook{hint: "host name or IP address", locked: !sh.editable, valid: func(s string) bool { _, ok := addAddress(nil, s); return ok },
		rules: fieldRules{most: 80, accept: func(c rune) bool { return c > 0x20 && c < 0x7f }},
		with:  []rl.Rectangle{rl.NewRectangle(fx+fieldW+8, fy-2, addW, 24)}}
	if add && v.receiver.on {
		typed, v.receiver.on = v.receiver.text(), false
	} else if _, end := w.field(&v.receiver, rl.NewRectangle(fx, fy-2, fieldW, 24), &typed, look); end != accepted {
		typed = ""
	}
	if list, ok := addAddress(sh.s.Output.NetworkConnect, typed); ok && sh.editable {
		sh.s.Output.NetworkConnect = list
		sh.changed()
	}
	sh.y = max(items.y+chipH+22, sh.y+46)

	text, problem := networkText(now)
	sh.status("Network status", text, problem, 0)
	sh.y += 38
}

// status draws how an output stands, with room left free at the end of the
// line.
func (sh *sheet) status(name, text string, problem bool, free float32) {
	vx := sh.row(name, "")
	ink := col(colFaint)
	if problem {
		ink = col(AnsiColour(91))
	}
	sh.fitText(sh.sans, text, vx, sh.y+2, sizeText, sh.right-vx-free, ink)
}

// bluetooth draws how HIDI stands as a Bluetooth MIDI device, and the button
// that lets a new device pair.
func (sh *sheet) bluetooth(state *ipc.Snapshot) {
	if state == nil || state.Bluetooth == nil {
		return
	}
	w, now := sh.window, state.Bluetooth
	const pair = "Pair new device"
	room := w.buttonWidth(pair)
	text, problem := bluetoothText(now)
	sh.status("Bluetooth status", text, problem, room+12)
	if now.Ready && !now.Pairing {
		if hit, _ := w.button(pair, sh.right-room, sh.y-2); hit {
			w.ask(func(ctx context.Context) { w.hidi.Pair(ctx) })
		}
	}
	sh.y += 38
}

// serial draws what there is to choose about the serial port, while one is
// used, and how it stands.
func (sh *sheet) serial(state *ipc.Snapshot) {
	if !sh.s.Output.SerialMIDI || !serialmidi.Supported {
		return
	}
	w := sh.window
	vx := sh.row("Serial port", "")
	items := newFlow(vx, sh.right, sh.y, chipH+6, 6)
	for _, port := range serialPorts(sh.s.Output.SerialPort, w.settings.serial) {
		label := serialName(port)
		if !slices.Contains(w.settings.serial, port) {
			label += " (unavailable)"
		}
		on := port == sh.s.Output.SerialPort
		label = fit(w.sans, label, sizeText, sh.right-vx-40)
		px, py := items.put(w.chipWidth(label))
		if w.chip(label, on, px, py) && sh.editable && !on {
			sh.s.Output.SerialPort = port
			sh.changed()
		}
	}
	sh.y = max(items.y+chipH+22, sh.y+46)

	vx = sh.row("Serial MIDI version", "2.0: only for a microcontroller that expects it")
	version := 1
	if sh.s.Output.SerialMIDI2 {
		version = 2
	}
	if picked, hit := sh.choices(vx, version, []int{1, 2}, func(n int) string { return fmt.Sprintf("%d.0", n) }); hit {
		sh.s.Output.SerialMIDI2 = picked == 2
		sh.changed()
	}
	sh.y += 46

	inUse := serialmidi.Config{Baud: sh.s.Output.SerialBaud, MIDI2: sh.s.Output.SerialMIDI2}.Speed()
	vx = sh.row("Serial speed", "in baud; MIDI cables require 31250")
	speed := func(n int) string {
		if n == 0 {
			return "automatic"
		}
		return fmt.Sprint(n)
	}
	sh.choicesOrTypedAs("serial speed", vx, &sh.s.Output.SerialBaud, inUse, []int{0, 31250, 115200, 1_000_000}, speed,
		numberSpec{lo: settings.MinSerialBaud, hi: settings.MaxSerialBaud, whole: true})
	sh.y += 46

	if state != nil && state.Serial != nil {
		text, problem := serialText(state.Serial)
		sh.status("Serial status", text, problem, 0)
		sh.y += 38
	}
}

// midi draws where the instruments send: to MIDI devices of their own, to
// the network, to Bluetooth devices, to a serial port, and to the ports that exist, or that the
// settings name though they do not. A click on a port adds or removes it.
func (sh *sheet) midi(state *ipc.Snapshot) {
	w, v := sh.window, &sh.window.settings
	sh.section("MIDI")
	sh.switches(
		toggleItem{"Local MIDI devices", "a MIDI device on this computer for each instrument", &sh.s.Output.LocalMIDI, ""},
		toggleItem{"MIDI 2.0", "full resolution on local devices, for apps that support it", &sh.s.Output.MIDI2, ""},
		toggleItem{"Network MIDI", "RTP-MIDI (AppleMIDI); no password, use in trusted networks", &sh.s.Output.NetworkMIDI, ""},
		toggleItem{"Bluetooth MIDI", "for phones, tablets and computers; Linux only", &sh.s.Output.BluetoothMIDI, "linux"},
		toggleItem{"Serial MIDI", "for a synthesizer or a microcontroller; Linux only", &sh.s.Output.SerialMIDI, "linux"},
	)
	sh.bluetooth(state)
	sh.serial(state)
	sh.network(state)
	vx := sh.row("Extra MIDI outputs", "")
	ports := newFlow(vx, sh.right, sh.y, chipH+6, 6)
	portChip := func(label string, on bool) bool {
		px, py := ports.put(w.chipWidth(label))
		return w.chip(label, on, px, py) && sh.editable
	}
	for _, port := range v.ports {
		if portChip(port.Name, portChosen(sh.s.Output.Connect, port)) {
			var still string
			sh.s.Output.Connect, still = togglePort(sh.s.Output.Connect, port)
			if still != "" {
				// Nothing to change: the entry may select other ports too.
				v.message = fmt.Sprintf("This port is matched by %q in settings.toml. Edit the file to change it.", still)
			} else {
				sh.changed()
			}
		}
	}
	// Without a list nothing can be told to be absent.
	var absent []string
	if v.portsErr == "" {
		absent = absentPorts(sh.s.Output.Connect, v.ports)
	} else {
		absent = sh.s.Output.Connect
	}
	for _, pattern := range absent {
		label := pattern + " (unavailable)"
		if v.portsErr != "" {
			label = pattern
		}
		if portChip(label, true) {
			sh.s.Output.Connect = slices.DeleteFunc(slices.Clone(sh.s.Output.Connect), func(p string) bool { return p == pattern })
			sh.changed()
		}
	}
	py := ports.y
	switch {
	case v.portsErr != "" && !ports.empty():
		// The reason goes below what is chosen.
		py += chipH + 6
		w.fitText(w.sans, v.portsErr, vx, py+3, sizeText-2, sh.right-vx, col(colFaint))
	case !ports.empty():
	case v.portsErr != "":
		w.fitText(w.sans, v.portsErr, vx, sh.y+3, sizeText-2, sh.right-vx, col(colFaint))
	default:
		w.text(w.mono, "no MIDI ports found", vx, sh.y+3, sizeMono, col(colFaint))
	}
	sh.y = max(py+chipH+26, sh.y+46)
	sh.switches(toggleItem{"Virtual raw MIDI ports",
		"for apps that require raw MIDI (e.g. Bitwig); requires snd-virmidi",
		&sh.s.Output.RawMIDI, "linux"})
	if runtime.GOOS != "linux" {
		return
	}
	done := w.grey(!sh.s.Output.RawMIDI)
	vx = sh.row("Raw MIDI port assignment", "manual: select a port on each device card")
	modes := []string{settings.RawAutomatic, settings.RawManual}
	if picked, hit := sh.choices(vx, slices.Index(modes, sh.s.Output.RawMIDIPorts), []int{0, 1}, func(i int) string { return modes[i] }); hit {
		sh.s.Output.RawMIDIPorts = modes[picked]
		sh.changed()
	}
	done(rl.NewRectangle(sh.x, sh.y-2, sh.right-sh.x, 40))
	sh.y += 46
}

// lights draws the settings of the lights.
func (sh *sheet) lights(state *ipc.Snapshot) {
	w := sh.window
	sh.section("Lights")
	sh.y = w.drawLights(state, sh.s, sh.editable, sh.x, sh.y, sh.right)
}

// windowSettings draws the settings of the window, which follows them
// at once.
func (sh *sheet) windowSettings() {
	sh.section("Window")
	sh.switches(
		toggleItem{"Open window at startup", "", &sh.s.Window.ShowAtStart, ""},
		toggleItem{"Remember window position and size", "", &sh.s.Window.RememberPlace, ""},
		toggleItem{"Check for updates", "once a day; never downloads", &sh.s.Window.CheckUpdates, ""},
		toggleItem{"Show control names", "such as BTN_SOUTH and ABS_X", &sh.s.Window.ControlNames, ""},
	)
	// The window itself follows these at once.
	vx := sh.row("Interface scale", "")
	if picked, hit := sh.choices(vx, sh.s.Window.Scale, []int{85, 100, 125, 150, 175, 200}, percent); hit {
		sh.s.Window.Scale = picked
		sh.changed()
	}
	sh.y += 46
	fps := func(n int) string {
		if n == 0 {
			return "none"
		}
		return fmt.Sprintf("%d", n)
	}
	// Any number can be typed as well; 0 is none.
	frames := numberSpec{lo: 0, hi: 1000, whole: true}
	vx = sh.row("Frame rate limit", "")
	sh.choicesOrTyped("fps", vx, &sh.s.Window.FPS, []int{0, 30, 60, 120, 144, 240}, fps, frames)
	sh.y += 46
	vx = sh.row("Background frame rate limit", "")
	sh.choicesOrTyped("background fps", vx, &sh.s.Window.BackgroundFPS, []int{10, 15, 30, 60}, fps, frames)
	sh.y += 46
}

// profiles draws where HIDI keeps things, and every profile, also those
// of devices that are not connected: the user's own first, which come
// before the factory ones where both fit a device.
func (sh *sheet) profiles() {
	w, v := sh.window, &sh.window.settings
	p := w.opts.Paths
	sh.section("Profiles")
	w.text(w.sans, "Configuration folder", sh.x, sh.y+5, sizeText, col(colText))
	bx := sh.x + 130
	if _, err := os.Stat(p.Root); err == nil {
		hit, end := w.button("Open folder", bx, sh.y)
		if hit {
			w.open(p.Root)
		}
		bx = end + 12
	}
	w.drawPath(p.Root, bx, sh.y+6, sh.right-bx)
	sh.y += 44

	// Yours: those that stand in for a factory profile first, then those
	// for single products, each group in the order it comes in.
	var overrides, own, factory []*config.Profile
	mine := map[string]bool{}
	for _, profile := range v.profiles {
		switch {
		case profile.Kind != config.KindUser:
			factory = append(factory, profile)
			continue
		case Overrides(profile, v.profiles):
			overrides = append(overrides, profile)
		default:
			own = append(own, profile)
		}
		mine[filepath.Base(profile.Source)] = true
	}
	gapAfter := len(overrides) - 1 // a little room between the two groups
	if len(overrides) == 0 || len(own) == 0 {
		gapAfter = -1
	}
	own = append(overrides, own...)
	// about writes what is said of a profile after its name, cut off at
	// its end where the sheet is too narrow.
	about := func(profile *config.Profile, from float32, ink RGB) {
		name := fit(w.sans, profile.Name, sizeText, sh.right-from)
		w.fitText(w.sans, profile.Name, from, sh.y+5, sizeText, sh.right-from, col(ink))
		ax := from + width(w.sans, name, sizeText) + 12
		if Overrides(profile, v.profiles) {
			// It takes the place of a factory profile for every
			// device of a kind, which one for a single product
			// does not.
			const mark = "(replaces factory)"
			if ax+width(w.sans, mark, sizeText) < sh.right {
				w.text(w.sans, mark, ax-4, sh.y+5, sizeText, col(colUnsaved))
				ax += width(w.sans, mark, sizeText) + 8
			}
		}
		most := int((sh.right - ax) / width(w.mono, "0", sizeMono))
		if most > 3 {
			w.text(w.mono, CutEnd(profileLine(profile), most), ax, sh.y+6, sizeMono, col(colFaint))
		}
	}

	w.text(w.sans, "Your profiles", sh.x, sh.y, sizeText, col(colText))
	sh.y += 26
	if len(own) == 0 {
		w.text(w.sans, "No custom profiles. Use \"Customise\" to copy a factory profile.", sh.x, sh.y, sizeText, col(colFaint))
		sh.y += 26
	}
	for i, profile := range own {
		if i == gapAfter+1 && gapAfter >= 0 {
			sh.y += 10
		}
		// The switch says whether the profile is used; it is written
		// into the profile at once.
		lit := colOn
		if Overrides(profile, v.profiles) {
			lit = colUnsaved
		}
		if w.pillIn(profile.Enabled, lit, sh.x, sh.y+2) {
			switch {
			case w.unsaved(profile.Source):
				v.message = "This profile has unsaved changes. Save or revert them first."
			default:
				if err := SetProfileEnabled(profile.Source, !profile.Enabled); err != nil {
					v.message = strings.ReplaceAll(err.Error(), "\n", " ")
				} else {
					v.message = ""
					v.refresh(p, w.opts.Ports, time.Now(), true)
					w.reload()
				}
			}
		}
		edit, end := w.button("Edit", sh.x+50, sh.y)
		if edit {
			w.gear.set(false, time.Now()) // the page is under the sheet
			w.editProfile(profile.Source, "")
		} else if w.unsaved(profile.Source) {
			rl.DrawCircleV(rl.NewVector2(end-2, sh.y+2), 4.5, col(colUnsaved))
		}
		hit, end := w.button("Show in folder", end+6, sh.y)
		if hit {
			w.show(profile.Source)
		}
		remove, end := w.button("Delete", end+6, sh.y)
		if remove {
			w.deleteProfile(profile)
		}
		ink := colText
		if !profile.Enabled {
			ink = colOff
		}
		about(profile, end+12, ink)
		sh.y += 32
	}
	sh.y += 10

	w.text(w.sans, "Factory profiles", sh.x, sh.y, sizeText, col(colText))
	sh.y += 26
	if len(factory) == 0 {
		w.text(w.sans, "No factory profiles found. They are created when HIDI starts.", sh.x, sh.y, sizeText, col(colFaint))
		sh.y += 26
	}
	for _, profile := range factory {
		view, end := w.button("View", sh.x, sh.y)
		if view {
			w.gear.set(false, time.Now())
			w.editProfile(profile.Source, "")
		}
		label := "Customise"
		if mine[filepath.Base(profile.Source)] {
			label = "Edit custom profile"
		}
		hit, end := w.button(label, end+6, sh.y)
		if hit {
			w.customise(profile.Source, "")
		}
		about(profile, end+12, colText)
		sh.y += 32
	}
	for _, problem := range v.broken {
		hit, end := w.button("Show in folder", sh.x, sh.y)
		if hit {
			w.show(problem.File)
		}
		w.text(w.sans, filepath.Base(problem.File)+" is invalid:", end+12, sh.y+5, sizeText, col(AnsiColour(91)))
		sh.y += 28
		for line := range strings.SplitSeq(problem.Err.Error(), "\n") {
			w.text(w.mono, line, end+12, sh.y, sizeMono, col(AnsiColour(91)))
			sh.y += 18
		}
		sh.y += 8
	}
}

// deleteProfile asks whether a profile of the user's is to be removed,
// and removes its file when the answer is yes.
func (w *window) deleteProfile(profile *config.Profile) {
	file := profile.Source
	question := fmt.Sprintf("Delete profile %q?\n\nThe file %s will be permanently deleted. Affected devices will use the next matching profile.",
		profile.Name, filepath.Base(file))
	w.confirm(question, "Delete", func() {
		if err := os.Remove(file); err != nil {
			w.settings.message = fmt.Sprintf("Failed to delete %s: %v", file, err)
			return
		}
		// What was being changed in it goes with it, also for the
		// running HIDI.
		if e := w.docs[file]; e != nil {
			if w.edit == e {
				w.edit = nil
			}
			delete(w.docs, file)
			w.profiles.put(file, "")
		}
		w.settings.message = ""
		w.settings.refresh(w.opts.Paths, w.opts.Ports, time.Now(), true)
		w.reload()
	})
}

// show shows a file in the file manager.
func (w *window) show(path string) {
	if err := showInFolder(path); err != nil {
		w.settings.message = fmt.Sprintf("Failed to show %s: %v", path, err)
	} else {
		w.settings.message = ""
	}
}

// customise opens the user's own copy of a factory profile for changing,
// making the copy if there is none.
func (w *window) customise(factoryFile, device string) {
	own, made, err := Customise(factoryFile, w.opts.Paths.User)
	if err != nil {
		w.settings.message = strings.ReplaceAll(err.Error(), "\n", " ")
		w.gear.set(true, time.Now())
		return
	}
	w.settings.refresh(w.opts.Paths, w.opts.Ports, time.Now(), true)
	if made {
		w.reload()
	}
	w.gear.set(false, time.Now())
	w.editProfile(own, device)
}

// drawDeviceList draws the choice of the devices that play: the way the
// list is read, and the list itself, of the devices that are connected,
// those HIDI has met before, and those the settings name.
func (w *window) drawDeviceList(state *ipc.Snapshot, s *settings.Settings, editable bool, x, y, right float32) float32 {
	w.text(w.sans, "Active devices", x, y+2, sizeText, col(colText))
	modes := []string{settings.Blacklist, settings.Whitelist}
	items := []segment{
		{label: "all except selected", on: s.Devices.Mode == settings.Blacklist},
		{label: "only selected", on: s.Devices.Mode == settings.Whitelist},
	}
	if i, _ := w.segments(items, mainChoice, x+w.valueX, y); i >= 0 && editable && !items[i].on {
		s.Devices.Mode = modes[i]
		w.set(*s)
	}
	y += 30

	// Connected devices first; what is away, or only named by the
	// settings, stays in view at the end, so that it can be taken off
	// the list.
	var seen []seenDevice
	if state != nil {
		for _, d := range state.Devices {
			seen = append(seen, seenDevice{d.Name, d.Type, d.Connected})
		}
	}
	entries := deviceRows(seen, s.Devices.List)
	vx := x + w.valueX
	if len(entries) == 0 {
		hint := "no devices detected"
		if state == nil {
			hint = "HIDI must be running to list devices"
		}
		w.text(w.mono, hint, vx, y+3, sizeMono, col(colFaint))
		return y + 34
	}
	for _, e := range entries {
		ticked := slices.Contains(s.Devices.List, e.Name)
		ink := colText
		if !e.There {
			ink = colOff
		}
		room := 24 + width(w.sans, e.Name, sizeText) + 10 + width(w.sans, e.About, sizeText-2)
		if w.checkbox(ticked, vx, y, min(room, right-vx)) && editable {
			s.Devices.List = flip(s.Devices.List, e.Name)
			w.set(*s)
		}
		w.text(w.sans, e.Name, vx+24, y+1, sizeText, col(ink))
		w.text(w.sans, e.About, vx+24+width(w.sans, e.Name, sizeText)+10, y+3, sizeText-2, col(colOff))
		y += 24
	}
	return y + 16
}

// drawLights draws the settings of the lights: whether the keys are lit,
// and the colours, of which the one that is clicked can be changed.
func (w *window) drawLights(state *ipc.Snapshot, s *settings.Settings, editable bool, x, y, right float32) float32 {
	v := &w.settings
	w.text(w.sans, "Key lighting (OpenRGB)", x, y+2, sizeText, col(colText))
	w.text(w.sans, "requires the OpenRGB SDK server", x, y+20, sizeText-2, col(colFaint))
	vx := x + w.valueX
	if w.pill(s.Lights.OpenRGB, vx, y) && editable {
		s.Lights.OpenRGB = !s.Lights.OpenRGB
		w.set(*s)
	}
	y += 46

	// Where the server is. The usual place shows faintly while none is
	// named. It can be changed while the lights are off: a HIDI that is
	// talking to a server is not sent elsewhere letter by letter.
	w.text(w.sans, "OpenRGB address", x, y+2, sizeText, col(colText))
	if s.Lights.OpenRGB {
		w.text(w.sans, "disable key lighting to edit", x, y+20, sizeText-2, col(colFaint))
	}
	// What is typed is taken as it is; whether it is an address is
	// said when it is to be used.
	address := s.Lights.Address
	look := fieldLook{hint: settings.DefaultOpenRGBAddress, live: true, locked: !editable || s.Lights.OpenRGB,
		rules: fieldRules{most: 64, accept: func(c rune) bool { return c > 0x20 && c < 0x7f }}}
	fieldW := min(200, right-vx-34)
	if changed, _ := w.field(&v.address, rl.NewRectangle(vx, y-2, fieldW, 24), &address, look); changed {
		s.Lights.Address = address
		w.set(*s)
	}
	w.connectionMark(state, s.Lights.OpenRGB, rl.NewRectangle(vx+fieldW+10, y-2, 24, 24))
	y += 46

	w.text(w.sans, "Key colours", x, y+2, sizeText, col(colText))
	// The colours are changed in what the page holds, and written with
	// everything else when the user saves.
	colours := v.edit.shown.Lights.Colours.Named()
	const cellW = 150
	cols := max(int((right-vx)/cellW), 1)
	for i, n := range colours {
		cx, cy := vx+float32(i%cols)*cellW, y+float32(i/cols)*26
		cell := rl.NewRectangle(cx-4, cy-3, cellW-6, 24)
		w.hot(cell, 0.3)
		if w.clicked(cell) && editable && v.slide == 0 {
			if v.colour == n.Name {
				v.colour = ""
			} else {
				v.colour = n.Name
			}
		}
		if v.colour == n.Name {
			rl.DrawRectangleRounded(cell, 0.3, 4, col(colPanelEdge))
		}
		swatch := rl.NewRectangle(cx, cy, 18, 18)
		rl.DrawRectangleRounded(swatch, 0.3, 4, col(Glow(RGB(*n.Colour))))
		rl.DrawRectangleRoundedLinesEx(swatch, 0.3, 4, w.hair(), col(colOff))
		w.text(w.sans, n.Label, cx+26, cy+1, sizeText, col(colText))
	}
	y += float32((len(colours)+cols-1)/cols)*26 + 8

	for _, n := range colours {
		if n.Name != v.colour {
			continue
		}
		w.text(w.sans, n.About, vx, y+2, sizeText-2, col(colFaint))
		w.text(w.mono, settings.FormatColour(*n.Colour), vx+width(w.sans, n.About, sizeText-2)+12, y+1, sizeMono, col(colText))
		y += 24
		for i, part := range []struct {
			label string
			value *uint8
			ink   RGB
		}{{"R", &n.Colour.R, RGB{0xe0, 0x5a, 0x5a}}, {"G", &n.Colour.G, RGB{0x4c, 0xc2, 0x7a}}, {"B", &n.Colour.B, RGB{0x5a, 0x9b, 0xe0}}} {
			w.text(w.mono, part.label, vx, y+2, sizeMono, col(colFaint))
			track := rl.NewRectangle(vx+20, y+7, 200, 6)
			grip := rl.NewRectangle(track.X-8, y, track.Width+16, 20)
			w.hot(grip, 0.5)
			if w.clicked(grip) && editable {
				v.slide = i + 1
			}
			if v.slide == i+1 {
				if rl.IsMouseButtonDown(rl.MouseButtonLeft) {
					at := (w.mouse().X - track.X) / track.Width
					if to := uint8(min(max(at, 0), 1)*255 + 0.5); to != *part.value {
						// In use at once: the lights follow the slider.
						*part.value = to
						w.useSettings()
					}
				} else {
					v.slide = 0
				}
			}
			at := track.X + track.Width*float32(*part.value)/255
			rl.DrawRectangleRounded(track, 1, 4, col(colPanelEdge))
			rl.DrawRectangleRounded(rl.NewRectangle(track.X, track.Y, at-track.X, track.Height), 1, 4, col(part.ink))
			rl.DrawCircleV(rl.NewVector2(at, track.Y+3), 7, col(colText))
			w.text(w.mono, fmt.Sprintf("%3d", *part.value), track.X+track.Width+16, y+2, sizeMono, col(colText))
			y += 24
		}
		defaults := light.DefaultColours()
		for _, d := range defaults.Named() {
			if d.Name == n.Name && *d.Colour != *n.Colour {
				if hit, _ := w.button("Reset to default", vx, y+2); hit && editable {
					*n.Colour = *d.Colour
					w.useSettings()
				}
				y += 30
			}
		}
		y += 6
	}
	return y + 14
}

// drawPath writes a path, or other text in the fixed-width font, cut off
// at the start when it is too long: the end of a path says more.
func (w *window) drawPath(s string, x, y, room float32) {
	if most := int(room / width(w.mono, "0", sizeMono)); most > 1 {
		s = CutStart(s, most)
	}
	w.text(w.mono, s, x, y, sizeMono, col(colFaint))
}

// connectionMark draws how HIDI stands with the OpenRGB server, as a
// square beside its address: empty while the lights are off or no
// keyboard is to be lit yet, a green tick while HIDI has the server, a
// red cross while it cannot reach it. The pointer on it says which, and
// why the server cannot be reached.
func (w *window) connectionMark(state *ipc.Snapshot, on bool, r rl.Rectangle) {
	how := ""
	if state != nil && on {
		how = state.OpenRGB
	}
	var says string
	switch how {
	case "connected":
		rl.DrawRectangleRounded(r, 0.3, 4, col(colOn))
		// A tick, as a box that is ticked has one.
		rl.DrawLineEx(rl.NewVector2(r.X+6, r.Y+12.5), rl.NewVector2(r.X+10.5, r.Y+17), 2.5, col(colText))
		rl.DrawLineEx(rl.NewVector2(r.X+10.5, r.Y+17), rl.NewVector2(r.X+18, r.Y+7), 2.5, col(colText))
		says = "Connected to the OpenRGB server"
	case "failed":
		rl.DrawRectangleRounded(r, 0.3, 4, col(colDeadzone))
		rl.DrawLineEx(rl.NewVector2(r.X+7, r.Y+7), rl.NewVector2(r.X+17, r.Y+17), 2.5, col(colText))
		rl.DrawLineEx(rl.NewVector2(r.X+17, r.Y+7), rl.NewVector2(r.X+7, r.Y+17), 2.5, col(colText))
		says = "OpenRGB server unavailable. Retrying every few seconds."
		if state.OpenRGBProblem != "" {
			says += "\n" + state.OpenRGBProblem
		}
	default:
		rl.DrawRectangleRoundedLinesEx(r, 0.3, 4, 1.5, col(colOff))
		switch {
		case !on:
			says = "Key lighting is disabled"
		case how == "waiting":
			says = "Connects when a supported keyboard is active"
		}
	}
	w.hint(r, says)
}
