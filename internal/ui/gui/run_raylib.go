//go:build (linux || windows) && (amd64 || arm64) && !cgo && !headless

package gui

import (
	"context"
	"errors"
	"fmt"
	"math"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"
	"time"

	rl "github.com/gen2brain/raylib-go/raylib"

	"github.com/gethiox/HIDI/internal/assets/icon"
	"github.com/gethiox/HIDI/internal/blink"
	"github.com/gethiox/HIDI/internal/ipc"
	"github.com/gethiox/HIDI/internal/logging"
	"github.com/gethiox/HIDI/internal/settings"
	"github.com/gethiox/HIDI/internal/ui/tray"
	"github.com/gethiox/HIDI/internal/update"
)

// Measures of the window, in pixels before scaling for a dense display.
const (
	windowW, windowH = 920, 780
	minW, minH       = 600, 380
	margin           = 16
	headerH          = 64
	barH             = 30 // the status bar with the last log line
	filterH          = 34 // the strip with the level filter, when the log is open
	cardTop          = 70 // name and numbers of an instrument
	cardRow          = 32 // a second row of the numbers
	pianoH           = 44
	cardGap          = 12
	keyUnit          = 24 // the most an ordinary key of the drawn keyboard measures
	chipH            = 20
	axisRowH         = 20
	lineH            = 18 // of the log

	// The keyboard shows every MIDI note.
	firstNote, lastNote = 0, 127

	// screenshotDelay is how long the window draws before the picture
	// is taken, so that HIDI's state has arrived.
	screenshotDelay = 1500 * time.Millisecond
)

// The colours of the window.
var (
	colBackground = RGB{0x12, 0x15, 0x1a}
	colPanel      = RGB{0x1b, 0x1f, 0x26}
	colPanelEdge  = RGB{0x2c, 0x32, 0x3d}
	colFaint      = RGB{0x8b, 0x94, 0xa3}
	colOn         = RGB{0x21, 0xa3, 0x5a}
	colOff        = RGB{0x5c, 0x63, 0x6e}
	colAccent     = RGB{0x3d, 0xc9, 0x7b}
	colInput      = RGB{0x3d, 0xc9, 0x7b} // what comes in from the devices: its curve
	colMIDI       = RGB{0xe6, 0xc2, 0x3f} // what goes out as MIDI: its curve
	colKnob       = RGB{0xff, 0xd8, 0x4a} // a controller a knob of HIDI's sends: brighter, and lettered so
	colNeutral    = RGB{0x7a, 0x80, 0x8a} // the mark of where an axis rests: a grey below colIdleDown
	colDeadzone   = RGB{0xe5, 0x4b, 0x4b} // the part of an axis its dead zone reads as rest
	colInputText  = RGB{0xa5, 0xe8, 0xc0} // a number of what comes in, while it is not zero
	colMIDIText   = RGB{0xf2, 0xdc, 0x8c} // a number of what goes out, while it is not zero
	colUnsaved    = RGB{0xf2, 0xc9, 0x4c} // changes that wait to be saved
	colFixed      = RGB{0xf5, 0x8a, 0x3c} // the mark of a control with a fixed MIDI channel
	colInvalid    = RGB{0xe5, 0x5b, 0x5b} // what is typed and cannot be taken
	colIdleDown   = RGB{0x9a, 0xa1, 0xac} // a control that is down while HIDI is off
	colKeyInk     = RGB{0xb9, 0xc0, 0xcc} // the lettering of a key that does something
	colWhiteKey   = RGB{0xdd, 0xe1, 0xe7}
	colBlackKey   = RGB{0x16, 0x19, 0x1e}

	// The name of the profile a device plays with, by whose it is.
	colProfileFactory = colFaint              // as HIDI comes, or made by its rule
	colProfileOwn     = RGB{0xe6, 0xc2, 0x3f} // the user's, for every device of a type
	colProfileDevice  = RGB{0x3d, 0xc9, 0x7b} // the user's, for one model or device
)

type window struct {
	hidi  Controller
	model *Model
	opts  Options
	ctx   context.Context

	kit

	logHeight   float32 // of the open log, 0 when only the bar shows
	savedHeight float32 // what a click on the bar opens the log to
	dragging    bool
	dragMoved   bool
	logScroll   float32 // lines scrolled back from the newest
	cards       glide   // how far the instruments are scrolled
	logo        logoMeter
	toggling    chan struct{}
	// positionAt is when the window last looked where it is.
	positionAt time.Time
	forward    forwarding
	// commands are what the buttons of the cards ask devices to do, in
	// order; see [window.command].
	commands chan deviceCommand

	// active says whether HIDI is on, as of the frame being drawn, and
	// heldAsOne the keyboards Windows keeps from typing as one.
	active    bool
	heldAsOne []string
	// rawMIDI is about the Virtual Raw MIDI ports, if they are in use.
	rawMIDI *ipc.RawMIDI
	// touchpad says that a touchpad which tells where the finger is is
	// connected.
	touchpad bool
	// warned are the kinds of the warnings on the status bar, in the
	// order they came up.
	warned []string
	// dt is the time since the frame before, and drawn when that one
	// was drawn.
	dt    time.Duration
	drawn time.Time
	// arrived is when HIDI's state, as of the frame being drawn, came
	// in.
	arrived time.Time
	// docs are the profiles that were opened for changing, by their
	// files: what was changed in one and not saved is still there when
	// its page is opened again.
	docs map[string]*editor
	// unsavedHeld is what the window knows of the changes HIDI keeps.
	unsavedHeld heldChanges
	// requests are those on their way to HIDI, but for the ones below.
	requests sync.WaitGroup
	// report is the report made from the settings page.
	report reporting
	// profiles hands HIDI the profiles that are changed and not saved, by
	// their files, and tried the settings that are.
	profiles latest[string, string]
	tried    latest[struct{}, string]
	// names says that the controls of game controllers are shown by
	// name, not numbered.
	names bool
	// valueX is how far in the values of the settings begin.
	valueX float32
	// shown says what is drawn of which instrument.
	shown State
	// glow is the picture of a light under a key, cog that of the gear
	// and icons HIDI's icon while off, on, and in the other half of the
	// blinking of learning mode.
	glow rl.Texture2D
	cog  rl.Texture2D
	// socket is the picture of a MIDI socket on the marks of fixed channels.
	socket socketPicture
	icons  [3]rl.Texture2D
	// signs are the logo of OpenRGB in its looks, by icon.RGBLook.
	signs [4]rl.Texture2D
	// version is the version of this HIDI and newest what is known of
	// newer ones.
	version string
	newest  newest

	gear     gear
	settings settingsView
	edit     *editor // the profile being changed, if any
	pace     *pacer
}

func col(c RGB) rl.Color               { return rl.NewColor(c.R, c.G, c.B, 255) }
func colA(c RGB, alpha uint8) rl.Color { return rl.NewColor(c.R, c.G, c.B, alpha) }

// Run opens the window and returns when it is closed or ctx is cancelled.
// It must be called from the program's main goroutine.
func Run(ctx context.Context, hidi Controller, opts Options) error {
	if !hasDisplay() {
		return errors.New("failed to open the window; no desktop is running here")
	}
	// The windowing system wants all its calls from one thread.
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()

	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	model := &Model{}
	model.SetMinLevel(1) // from INFO up

	rl.SetTraceLogLevel(rl.LogError)
	// Drawing waits for the monitor, whatever its refresh rate is. The
	// library that opens the window does not keep the system or the
	// display awake.
	// The window opens hidden, to be shown where it was left, if that is
	// still on a monitor. Minimized, it goes on running, to hear that it is
	// to come forward or that HIDI ends; it draws nothing meanwhile.
	rl.SetConfigFlags(rl.FlagVsyncHint | rl.FlagWindowResizable | rl.FlagWindowHighdpi | rl.FlagMsaa4xHint | rl.FlagWindowHidden | rl.FlagWindowAlwaysRun)
	rl.InitWindow(windowW, windowH, "HIDI")
	if !rl.IsWindowReady() {
		return fmt.Errorf("failed to open the window; a display with OpenGL 3.3 is required")
	}
	// Once the window has gone from the screen, HIDI gets what was done last:
	// the next window asks it for what was not saved.
	var w *window
	defer func() {
		if w != nil {
			w.finishRequests()
		}
	}()
	defer rl.CloseWindow()
	shown := LoadState(opts.Paths.Window())
	remember := remembersPlace(opts.Paths)
	if s := shown.Size; s != nil && remember {
		resize(*s)
	}
	if p := shown.Position; p != nil && remember && OnScreen(*p, screens()) {
		rl.SetWindowPosition(p.X, p.Y)
	}
	rl.ClearWindowState(rl.FlagWindowHidden)
	if shown.Maximized && remember {
		rl.MaximizeWindow()
	}
	rl.SetWindowFocused()
	rl.SetWindowMinSize(minW, minH)
	// The icon of the window, for the title bar and the task bar.
	drawn := icon.Render(64, icon.Program)
	emblem := rl.GenImageColor(64, 64, rl.Blank)
	for y := range 64 {
		for x := range 64 {
			c := drawn.NRGBAAt(x, y)
			rl.ImageDrawPixel(emblem, int32(x), int32(y), rl.NewColor(c.R, c.G, c.B, c.A))
		}
	}
	rl.SetWindowIcon(*emblem)
	rl.UnloadImage(emblem)
	rl.SetExitKey(0) // Escape is a key of the instrument, not a way out

	// HIDI's state is asked for as often as this monitor can show it, and
	// no more often: every state costs both sides some work.
	if opts.SnapshotPace != nil {
		rate := rl.GetMonitorRefreshRate(rl.GetCurrentMonitor())
		if rate <= 0 {
			rate = 60
		}
		if opts.FPS > 0 && opts.FPS < rate {
			rate = opts.FPS
		}
		opts.SnapshotPace(max(time.Second/time.Duration(rate), 2*time.Millisecond))
	}
	go Follow(ctx, hidi, model)

	w = &window{hidi: hidi, model: model, opts: opts, ctx: ctx, toggling: make(chan struct{}, 1), commands: make(chan deviceCommand, 32)}
	go w.sendCommands()
	w.scale, w.onDrawn = 1, opts.Drawn
	w.profiles.hand = func(file, text string) {
		w.request(func(ctx context.Context) { hidi.Preview(ctx, file, text) })
	}
	w.tried.hand = func(_ struct{}, text string) {
		w.request(func(ctx context.Context) { hidi.TrySettings(ctx, text) })
	}
	if opts.Scale >= settings.MinScale && opts.Scale <= settings.MaxScale {
		w.scale = float32(opts.Scale) / 100
	}
	w.wantScale = w.scale
	w.loadFonts()
	defer w.unloadFonts()
	w.glow = loadGlow()
	defer rl.UnloadTexture(w.glow)
	w.cog = loadGear()
	defer rl.UnloadTexture(w.cog)
	defer w.socket.free()
	for i, colours := range []icon.Colours{icon.Off, icon.On, icon.Learning} {
		w.icons[i] = loadIcon(colours)
		defer rl.UnloadTexture(w.icons[i])
	}
	defer w.logo.free()
	for i, look := range []icon.RGBLook{icon.RGBColour, icon.RGBGrey, icon.RGBYellow, icon.RGBMuted} {
		drawn := icon.OpenRGB(96, look)
		w.signs[i] = loadPictureSize(drawn.Bounds().Dx(), drawn.Bounds().Dy(), func(x, y int) rl.Color {
			c := drawn.NRGBAAt(x, y)
			return rl.NewColor(c.R, c.G, c.B, c.A)
		})
		defer rl.UnloadTexture(w.signs[i])
	}
	w.version = opts.Version
	w.newest.check = opts.CheckUpdate
	// The settings the window shows: those of the file and, where a HIDI
	// runs that was handed changes which were not saved, those. The
	// running HIDI is what the settings are about; the file is only where
	// they are kept.
	w.settings.refresh(opts.Paths, opts.Ports, time.Now(), true)
	w.shown = shown
	defer w.notePosition(true) // before the window closes
	ask, cancel := context.WithTimeout(ctx, 500*time.Millisecond)
	if kept, err := askUnsaved(ask, hidi); err == nil {
		w.takeUnsaved(kept)
	}
	cancel()

	w.savedHeight = 220
	if opts.LogHeight > 0 {
		w.logHeight, w.savedHeight = float32(opts.LogHeight), float32(opts.LogHeight)
	}

	pace := newPacer(opts.FPS, opts.BackgroundFPS)
	w.pace = pace
	// What the command line said about the window holds, unless settings
	// are in use that were changed since.
	w.newest.on, w.names = w.settings.edit.shown.Window.CheckUpdates, w.settings.edit.shown.Window.ControlNames
	if w.settings.edit.Dirty() {
		w.useLocal()
	}
	if opts.ShowSettings {
		w.gear.set(true, time.Now())
	}
	if opts.EditProfile != "" {
		w.editProfile(opts.EditProfile, "")
	}
	started := time.Now()
	var seen uint64
	settle := 0
	focused := true
	defer opts.Claim.Closing()
	for !rl.WindowShouldClose() && ctx.Err() == nil {
		pace.frame()
		asked := false
		select {
		case call := <-opts.Claim.Calls():
			w.carryOut(call.WindowRequest)
			call.Done()
			asked = true
		default:
		}
		w.forward.follow()
		w.followHIDI(model.Snapshot() != nil)
		w.notePosition(false)
		// The window is drawn anew only when something it shows may have
		// changed: HIDI's state or log, or something the user did. A
		// window that just sits there costs next to nothing. A few more
		// frames follow every change, since the picture on screen
		// alternates between two buffers.
		version := model.Version()
		// While the settings are open the gear turns, and the page follows
		// the files on disk.
		if asked || version != seen || w.gear.open || w.menu != nil || w.dragging || w.moving || userActive() || rl.IsWindowResized() || rl.IsWindowFocused() != focused {
			seen, focused, settle = version, rl.IsWindowFocused(), 3
		}
		shoot := opts.Screenshot != "" && time.Since(started) > screenshotDelay
		if shoot {
			settle = 1 // the picture is taken of a frame drawn now
		}
		away := rl.IsWindowMinimized() || rl.IsWindowHidden()
		if away {
			settle = 3 // for when it is back
		}
		if settle == 0 || away && !shoot {
			// Nothing to draw: look at the pointer and the keys, and
			// sleep. The sleep is the system's, which costs nothing; the
			// library's own waits by spinning for part of the time. It is
			// short whatever the frame limit, since a click that begins
			// and ends between two looks is not seen.
			pace.idle()
			rl.PollInputEvents()
			w.applyCursor()
			time.Sleep(min(time.Second/time.Duration(pace.target), idlePoll))
			continue
		}
		settle--
		wide, high := w.begin()
		w.draw(wide, high)
		w.end()
		pace.shown(time.Now())
		if shoot {
			rl.TakeScreenshot(opts.Screenshot)
			break
		}
	}
	return nil
}

// screens returns the room each monitor takes on the desktop.
func screens() []Screen {
	var all []Screen
	for i := range rl.GetMonitorCount() {
		at := rl.GetMonitorPosition(i)
		all = append(all, Screen{int(at.X), int(at.Y), rl.GetMonitorWidth(i), rl.GetMonitorHeight(i)})
	}
	return all
}

// resize makes the hidden window as large as it was, as far as the
// monitor it is on has room. What the window then says it is decides
// whether to ask once more: with the display scaled, the size asked for
// and the size reported can be apart by the scale.
func resize(want Size) {
	m := rl.GetCurrentMonitor()
	want = Size{max(min(want.W, rl.GetMonitorWidth(m)), minW), max(min(want.H, rl.GetMonitorHeight(m)), minH)}
	rl.SetWindowSize(want.W, want.H)
	rl.PollInputEvents()
	got := Size{rl.GetScreenWidth(), rl.GetScreenHeight()}
	if abs(got.W-want.W) > 1 || abs(got.H-want.H) > 1 {
		again := Reask(want, want, got)
		rl.SetWindowSize(again.W, again.H)
		rl.PollInputEvents()
	}
}

func abs(n int) int { return max(n, -n) }

// positionLook is how often the window looks where it is and how large,
// to note it when that changed; asking costs the windowing system a
// little.
const positionLook = time.Second

// notePosition notes where the window is and how large, if that
// changed, for the next time it opens: now, or when it last looked a
// while ago. A window made small to the task bar stands nowhere, and
// one the system does not say the place of, as on Wayland, at the
// corner of the desktop: neither place is noted. A maximized window
// notes only that it is: the place and size it goes back to stay.
func (w *window) notePosition(now bool) {
	if !w.settings.edit.shown.Window.RememberPlace {
		return
	}
	if !now && time.Since(w.positionAt) < positionLook {
		return
	}
	w.positionAt = time.Now()
	if rl.IsWindowMinimized() || rl.IsWindowHidden() {
		return
	}
	was := w.shown
	w.shown.Maximized = rl.IsWindowMaximized()
	if !w.shown.Maximized {
		if at := rl.GetWindowPosition(); at.X != 0 || at.Y != 0 {
			w.shown.Position = &Point{int(at.X), int(at.Y)}
		}
		if s := (Size{rl.GetScreenWidth(), rl.GetScreenHeight()}); s.W > 0 && s.H > 0 {
			w.shown.Size = &s
		}
	}
	if was.Maximized == w.shown.Maximized && samePoint(was.Position, w.shown.Position) && sameSize(was.Size, w.shown.Size) {
		return
	}
	w.saveShown()
}

// remembersPlace reports whether the window opens where it was left, as
// the settings file says; without a file it does.
func remembersPlace(p settings.Paths) bool {
	if p.Root == "" || !settings.Managed(p) {
		return settings.Default().Window.RememberPlace
	}
	s, _ := settings.Load(p.Settings) // the defaults where it is broken
	return s.Window.RememberPlace
}

func samePoint(a, b *Point) bool { return a == nil && b == nil || a != nil && b != nil && *a == *b }
func sameSize(a, b *Size) bool   { return a == nil && b == nil || a != nil && b != nil && *a == *b }

// idlePoll is the longest the idle window goes without looking at the
// pointer.
const idlePoll = 10 * time.Millisecond

// userActive reports whether the user is doing something with the window.
func userActive() bool {
	if d := rl.GetMouseDelta(); d.X != 0 || d.Y != 0 || rl.GetMouseWheelMove() != 0 {
		return true
	}
	for _, button := range []rl.MouseButton{rl.MouseButtonLeft, rl.MouseButtonRight, rl.MouseButtonMiddle} {
		if rl.IsMouseButtonDown(button) || rl.IsMouseButtonReleased(button) {
			return true
		}
	}
	return false
}

// pacer decides how fast the window is drawn. In front it follows the
// monitor it is on, whatever that monitor's refresh rate is: drawing waits
// for the monitor, and where the system does not make it wait, as on a
// display without one, the same rate is kept by sleeping. Behind another
// window the rate may be held lower.
type pacer struct {
	limit      int // 0 for none
	background int // the limit behind another window, 0 for none of its own
	target     int32
	checked    time.Time
	refresh    int32

	// unsynced says that frames were seen not to wait for the monitor;
	// see FrameRate. last is when the frame before was shown, zero after
	// a pause, and fast counts frames in a row that came sooner than a
	// waiting frame could.
	unsynced bool
	last     time.Time
	fast     int
}

func newPacer(limit, background int) *pacer { return &pacer{limit: limit, background: background} }

func (p *pacer) frame() {
	// The window may have been moved to another monitor.
	if now := time.Now(); now.Sub(p.checked) > time.Second {
		p.checked = now
		refresh := int32(rl.GetMonitorRefreshRate(rl.GetCurrentMonitor()))
		if refresh <= 0 {
			refresh = 60
		}
		if refresh != p.refresh {
			p.refresh, p.unsynced, p.fast = refresh, false, 0
		}
	}
	if want := int32(FrameRate(int(p.refresh), FrameLimit(p.limit, p.background, rl.IsWindowFocused()), !p.unsynced)); want != p.target {
		p.target = want
		rl.SetTargetFPS(want)
	}
}

// shown is told of every frame that was shown, and idle of every pause.
// From the time between two frames it learns whether frames wait for the
// monitor: a limited frame that does comes no sooner than the monitor's
// pictures allow.
func (p *pacer) shown(now time.Time) {
	limit := FrameLimit(p.limit, p.background, rl.IsWindowFocused())
	if !p.last.IsZero() && !p.unsynced && limit > 0 && int32(limit) < p.refresh {
		every := time.Second / time.Duration(limit)
		if now.Sub(p.last) < every*8/10 {
			if p.fast++; p.fast >= 20 {
				p.unsynced = true
			}
		} else {
			p.fast = 0
		}
	}
	p.last = now
}

func (p *pacer) idle() { p.last = time.Time{} }

// draw draws the window, which is sw wide and sh high.
func (w *window) draw(sw, sh float32) {
	rl.ClearBackground(col(colBackground))
	state, arrived := w.model.SnapshotAt()
	w.arrived = arrived
	// What moves by itself moves by the time since the last frame. After
	// a pause in which nothing was drawn that is one frame's worth.
	now := time.Now()
	w.dt = min(now.Sub(w.drawn), 250*time.Millisecond)
	w.drawn = now
	w.follow(state)

	// The log takes its height from the bottom; the rest is for the
	// header and the instruments.
	maxLog := sh - headerH - barH - 40
	if w.logHeight > maxLog {
		w.logHeight = max(maxLog, 0)
	}
	logTop := sh - barH - w.logHeight

	w.drawHeader(state, sw)
	w.drawGear(sw)
	// The settings lie over everything else, which stays in view beside
	// and faintly through them, and takes no clicks meanwhile.
	body := rl.NewRectangle(0, headerH, sw, logTop-headerH)
	w.deaf = w.gear.open
	if w.edit != nil {
		w.drawEditor(state, body)
	} else {
		// The main page stays where it is when the log is pulled up: the
		// log lies over its foot, which takes no pointer meanwhile.
		w.deaf = w.gear.open || w.logHeight > 0 && w.mouse().Y >= logTop
		w.drawInstruments(state, rl.NewRectangle(0, headerH, sw, sh-barH-headerH))
	}
	w.deaf = false
	if w.gear.open {
		w.drawOverlay(state, body)
	}
	w.drawLog(rl.NewRectangle(0, logTop, sw, sh-logTop))
}

func (w *window) drawHeader(state *ipc.Snapshot, sw float32) {
	// The icon, in the colours of the state as the icon in the tray has
	// them, and the name.
	const iconSize = 30
	picture, strength := w.icons[0], uint8(255)
	switch {
	case state == nil:
		strength = 115
	case state.Active && state.Learning && blink.Lit(time.Now()):
		picture = w.icons[2]
	case state.Active:
		picture = w.icons[1]
	}
	if state != nil && state.Active && state.Learning {
		w.moving = true // the blinking goes on
	}
	// While keys hold knobs, their values show over the keys of the
	// icon, as in the tray.
	if m := w.logo.watch.Update(state); m.Shows() {
		picture = w.logo.picture(m, picture == w.icons[2])
	}
	rl.DrawTexturePro(picture, rl.NewRectangle(0, 0, float32(picture.Width), float32(picture.Height)),
		rl.NewRectangle(margin, (headerH-iconSize)/2, iconSize, iconSize), rl.NewVector2(0, 0), 0, rl.NewColor(255, 255, 255, strength))
	nameX := float32(margin + iconSize + 10)
	w.text(w.title, "HIDI", nameX, 20, sizeTitle, col(colText))
	x := nameX + width(w.title, "HIDI", sizeTitle) + 18

	if state == nil {
		w.text(w.sans, "HIDI is not running. Start it with \"hidi\".", x, 27, sizeText, col(colFaint))
		return
	}
	// The switch: a pill with a knob, and the state in words.
	pill := rl.NewRectangle(x, 20, 52, 26)
	label := "off"
	if state.Active {
		label = "on"
	}
	if w.toggle(pill, state.Active, colOn, pill) {
		w.switchHIDI()
	}
	w.text(w.bold, label, pill.X+pill.Width+10, 23, sizeName, col(colText))
	// What follows stands where it stands, whichever word is shown.
	hx := pill.X + pill.Width + 10 + max(width(w.bold, "on", sizeName), width(w.bold, "off", sizeName))

	// Learning mode: a smaller switch with a fainter word, yellow while
	// it is on.
	small := rl.NewRectangle(hx+26, 24, 34, 18)
	word := "learning mode"
	area := rl.NewRectangle(small.X, small.Y, small.Width+8+width(w.sans, word, sizeText-1), small.Height)
	ink := colOff
	if state.Learning {
		ink = colUnsaved
	}
	if w.hovered(area) {
		ink = Mix(ink, colText, 0.4)
	}
	if w.toggle(small, state.Learning, colUnsaved, area) {
		w.ask(func(ctx context.Context) { w.hidi.ToggleLearning(ctx) })
	}
	w.text(w.sans, word, small.X+small.Width+8, 26, sizeText-1, col(ink))

	// Of "hidi 2.0.0 (commit) go1.27 linux/amd64", the version and the
	// commit.
	version := state.Version
	if fields := strings.Fields(version); len(fields) >= 3 && fields[0] == "hidi" {
		version = fields[1] + " " + fields[2]
	}
	if r := []rune(version); len(r) > 40 {
		version = string(r[:40])
	}
	// The gear has the corner; the version stands beside it, and before
	// the version what all instruments together take in and send.
	// In a narrow window, or a large size, what does not fit beside the
	// switches is left out, the least needed first.
	leftEnd := area.X + area.Width + 16
	vx := sw - margin - 44 - width(w.mono, version, sizeMono)
	if vx > leftEnd {
		w.text(w.mono, version, vx, 28, sizeMono, col(colFaint))
	} else {
		vx = sw - margin - 44 + 22
	}
	in, out := 0, 0
	for _, instrument := range state.Instruments {
		in, out = in+instrument.InputRate, out+instrument.MIDIRate
	}
	rx := vx - 22
	for _, rate := range []struct {
		label string
		value int
		busy  RGB
	}{{"output", out, colMIDIText}, {"input", in, colInputText}} {
		number := fmt.Sprintf("%5d/s", rate.value)
		if rx-width(w.mono, number, sizeMono)-width(w.sans, rate.label, sizeText)-4 < leftEnd {
			break
		}
		ink := colFaint
		if rate.value > 0 {
			ink = rate.busy
		}
		rx -= width(w.mono, number, sizeMono)
		w.text(w.mono, number, rx, 28, sizeMono, col(ink))
		rx -= width(w.sans, rate.label, sizeText) + 4
		w.text(w.sans, rate.label, rx, 27, sizeText, col(colFaint))
		rx -= 16
	}
}

// follow keeps the window drawing while a curve has something in it:
// the curves run on between two steps.
func (w *window) follow(state *ipc.Snapshot) {
	w.heldAsOne, w.touchpad = nil, false
	if state == nil {
		return
	}
	w.heldAsOne, w.touchpad = state.HeldAsOne, state.Touchpad
	for _, in := range state.Instruments {
		if TrailBusy(in.Trail) {
			w.moving = true
			return
		}
	}
}

// drawTrails draws how much an instrument took in and sent over the last
// seconds, as two curves over the area: what came in green, what went out
// as MIDI yellow. They lie behind what is written there.
//
// A trail gains a value ten times a second. Drawn as it is, it would jump
// one place to the left as often, which looks like a low frame rate. So
// it is drawn moved by the part of a step that has passed since the last
// one, and one value at each end is kept out of view: the oldest leaves,
// and the newest comes in, over a whole step.
func (w *window) drawTrails(in ipc.Instrument, area rl.Rectangle) {
	if in.Trail == nil || len(in.Trail.Input) < 4 || len(in.Trail.MIDI) != len(in.Trail.Input) {
		return
	}
	count := len(in.Trail.Input)
	// How far the time is between two steps: by the age HIDI gave the
	// newest step, and the time since HIDI said so. When a step was
	// first seen here would not do: that is a frame late at the most,
	// and at fifteen frames a second most of a step.
	age := time.Duration(in.Trail.AgeMS*float64(time.Millisecond)) + w.drawn.Sub(w.arrived)
	phase := TrailPhase(age, time.Duration(in.Trail.StepMS)*time.Millisecond)
	// Both curves on one scale, so that they can be compared.
	most := float32(max(slices.Max(in.Trail.Input), slices.Max(in.Trail.MIDI), 20))
	w.clip(area)
	defer w.unclip()
	floor := area.Y + area.Height
	for i, values := range [][]int{in.Trail.Input, in.Trail.MIDI} {
		if slices.Max(values) == 0 {
			continue
		}
		ink := []RGB{colInput, colMIDI}[i]
		at := func(n int) rl.Vector2 {
			return rl.NewVector2(TrailX(n, count, phase, area.X, area.Width), floor-float32(values[n])/most*(area.Height-4))
		}
		for n := 1; n < count; n++ {
			if values[n-1] == 0 && values[n] == 0 {
				continue
			}
			a, b := at(n-1), at(n)
			// The area under the curve, faint, and the curve itself.
			rl.DrawTriangle(a, rl.NewVector2(a.X, floor), b, colA(ink, 22))
			rl.DrawTriangle(b, rl.NewVector2(a.X, floor), rl.NewVector2(b.X, floor), colA(ink, 22))
			rl.DrawLineEx(a, b, 1.5, colA(ink, 120))
		}
	}
}

// switchHIDI asks HIDI to turn on or off.
func (w *window) switchHIDI() {
	w.ask(func(ctx context.Context) { w.hidi.Toggle(ctx) })
}

// reload asks the running HIDI to look at its profile files now, after the
// window wrote or removed one: by itself HIDI notices within a second or
// two, which is long to wait for a click to show.
func (w *window) reload() {
	w.requests.Go(func() { w.request(func(ctx context.Context) { w.hidi.Reload(ctx) }) })
}

// ask asks HIDI for something without making the drawing wait for the
// answer; the new state arrives like every other. One request is on its
// way at a time: a click while one is, a double click for one, does
// nothing.
func (w *window) ask(what func(context.Context)) {
	select {
	case w.toggling <- struct{}{}:
	default:
		return // the last request is still on its way
	}
	w.requests.Go(func() {
		defer func() { <-w.toggling }()
		w.request(what)
	})
}

func (w *window) drawInstruments(state *ipc.Snapshot, area rl.Rectangle) {
	if state == nil || area.Height <= 0 {
		return
	}
	if len(state.Instruments) == 0 {
		w.text(w.sans, "No instruments. Connect a keyboard or a game controller.", margin, area.Y+8, sizeText, col(colFaint))
		return
	}
	w.active, w.rawMIDI = state.Active, state.RawMIDI
	cardW := area.Width - 2*margin
	heights := make([]float32, len(state.Instruments))
	total := float32(margin) - cardGap
	for i, in := range state.Instruments {
		heights[i] = w.cardHeight(in, cardW-2*cardPad)
		total += heights[i] + cardGap
	}
	// The foot of the page, what the colours of the profiles' names say,
	// stays at the bottom edge and never moves: the cards pass over it,
	// and the list scrolls far enough for the last of them to leave all
	// of it in sight.
	total += footH
	w.cards.Target -= w.wheel(area) * 60
	w.cards.Clamp(total - area.Height)
	if w.cards.Step(w.dt) {
		w.moving = true
	}

	w.clip(area)
	defer w.unclip()
	y := area.Y - float32(int(w.cards.At))
	for i, in := range state.Instruments {
		if y+heights[i] >= area.Y && y <= area.Y+area.Height {
			w.drawCard(in, rl.NewRectangle(margin, y, cardW, heights[i]))
		}
		y += heights[i] + cardGap
	}
	w.drawFoot(area, y-cardGap)
}

const cardPad = 14

// footH is the height of the foot of the page of cards.
const footH = 4*lineH + 12

// drawFoot draws the foot of the page of cards, at the bottom of area,
// where it always is: only the part below where the cards end, at
// cardsEnd, shows. What is added to the foot later goes here, and keeps
// within footH.
func (w *window) drawFoot(area rl.Rectangle, cardsEnd float32) {
	bottom := area.Y + area.Height
	top := max(cardsEnd, area.Y)
	if top >= bottom {
		return // the cards cover all of it
	}
	w.clip(rl.NewRectangle(area.X, top, area.Width, bottom-top))
	defer w.unclip()
	w.drawProfileLegend(margin, bottom-footH+4)
}

// profileColour is the colour of the name of the profile a device plays
// with: the user's own for the device's model, the user's own for every
// device of its type, or one as HIDI comes.
func profileColour(in ipc.Instrument) RGB {
	switch {
	case in.ProfileKind == "user" && in.ProfileForDevice:
		return colProfileDevice
	case in.ProfileKind == "user":
		return colProfileOwn
	}
	return colProfileFactory
}

// legendInk is how strong the text of the legend below the cards is, out
// of 255: it is there to be looked up, and does not ask to be read.
const legendInk = 165

// drawProfileLegend draws, from x, y down, what the colours of the
// profiles' names on the cards say.
func (w *window) drawProfileLegend(x, y float32) {
	w.text(w.sans, "Profile colours:", x, y, sizeText, colA(colFaint, legendInk))
	for i, kind := range []struct {
		label string
		ink   RGB
	}{
		{"factory profile", colProfileFactory},
		{"customised factory profile", colProfileOwn},
		{"customised device profile", colProfileDevice},
	} {
		w.text(w.sans, kind.label, x+14, y+float32(i+1)*lineH, sizeText, colA(kind.ink, legendInk))
	}
}

// cardHeight is the height of an instrument's card: its name and
// numbers, and below them what the user asked to see of it.
func (w *window) cardHeight(in ipc.Instrument, inner float32) float32 {
	h := w.cardLine(in, inner).top()
	if w.isShown(w.shown.ShowInput, EntryKey(in)) {
		h += w.inputHeight(in, inner) + 10
	}
	if w.isShown(w.shown.ShowOutput, EntryKey(in)) {
		h += w.sendsHeight(in, inner) + pianoH + 12
	}
	return h
}

// cardLine is the line of an instrument's state on its card: what the buttons
// step, then what is only shown. Where it does not fit, the labels are
// shortened and the notes left out; where that does not fit either, there is a
// second row, from the layout on.
type cardLine struct {
	steps         []stepField
	fields        []statusField
	short, second bool
}

// switchRoom is what the device's switch takes of a card's lines.
const switchRoom = 36 + 12

// cardLine lays out the line in a card of the inner width.
func (w *window) cardLine(in ipc.Instrument, inner float32) cardLine {
	playing := w.active && !in.Off
	steps := []stepField{
		{statusField{"octave", "oct", fmt.Sprintf("%+3d", in.Octave), nil, false}, "octave_down", "octave_up", 0, playing},
		{statusField{"transpose", "tr", fmt.Sprintf("%+4d", in.Transpose), nil, false}, "transpose_down", "transpose_up", 0, playing},
		{statusField{"channel", "ch", fmt.Sprintf("%2d", in.Channel), nil, false}, "channel_down", "channel_up", 0, playing},
		{statusField{"velocity", "vel", fmt.Sprintf("%3d", in.Velocity), nil, false}, "velocity_down", "velocity_up", 0, playing},
		{statusField{"layout", "", in.Layout, nil, false}, "layout_previous", "layout_next", w.layoutRoom(in), playing && len(in.Layouts) != 1},
	}
	fields := []statusField{
		{"notes", "", fmt.Sprintf("%2d", in.Sounding), nil, true},
		{"input", "in", fmt.Sprintf("%4d/s", in.InputRate), tint(in.InputRate, &colInputText), false},
		{"output", "out", fmt.Sprintf("%4d/s", in.MIDIRate), tint(in.MIDIRate, &colMIDIText), false},
		{"chord", "chord", in.Chord, nil, false},
	}
	room := inner - switchRoom
	line := cardLine{steps: steps, fields: fields}
	line.short = w.stepsWidth(steps, false)+w.statusWidth(fields, false) > room
	// A chord, which comes and goes as it is played, does not change the
	// height of the card.
	line.second = line.short && w.stepsWidth(steps, true)+w.statusWidth(fields[:len(fields)-1], true) > room
	return line
}

func (l cardLine) height() float32 {
	if l.second {
		return 30 + cardRow
	}
	return 30
}

// top is the height of a card's name and numbers.
func (l cardLine) top() float32 { return cardTop - 30 + l.height() }

func (w *window) isShown(list []string, name string) bool {
	return w.opts.ShowAll || slices.Contains(list, name)
}

func (w *window) drawCard(in ipc.Instrument, r rl.Rectangle) {
	rl.DrawRectangleRounded(r, 16/r.Height, 8, col(colPanel))
	// Behind the name and numbers, how busy the instrument was.
	line := w.cardLine(in, r.Width-2*cardPad)
	w.clip(rl.NewRectangle(r.X+1, r.Y+1, r.Width-2, line.top()-2))
	w.drawTrails(in, rl.NewRectangle(r.X, r.Y+6, r.Width, line.top()-12))
	w.unclip()
	rl.DrawRectangleRoundedLinesEx(r, 16/r.Height, 8, w.hair(), col(colPanelEdge))
	x, y := r.X+cardPad, r.Y+12

	// First, the switch of the device alone: on while the device is not
	// turned off by itself, half lit while HIDI is off and the device
	// waits for it.
	lit := colOn
	if !w.active {
		lit = Mix(colOn, colOff, 0.55)
	}
	own := rl.NewRectangle(x, y+1, 36, 20)
	if w.toggle(own, !in.Off, lit, own) {
		id := in.ID
		w.ask(func(ctx context.Context) { w.hidi.ToggleDevice(ctx, id) })
	}
	x += switchRoom

	// In the corner of the card: the way to the instrument's profile,
	// and the switches for what is drawn of the instrument.
	right := r.X + r.Width - cardPad
	if in.ProfileFile != "" {
		label := "Edit profile"
		right -= w.buttonWidth(label)
		if hit, end := w.button(label, right, r.Y+9); hit {
			w.editProfile(in.ProfileFile, EntryKey(in))
		} else if w.unsaved(in.ProfileFile) {
			rl.DrawCircleV(rl.NewVector2(end-2, r.Y+11), 4.5, col(colUnsaved))
		}
		right -= 14
	}
	showInput, showOutput := w.isShown(w.shown.ShowInput, EntryKey(in)), w.isShown(w.shown.ShowOutput, EntryKey(in))
	// What is shown of it: either, both or neither.
	shows := []segment{{label: "input", on: showInput}, {label: "output", on: showOutput}}
	right -= w.segmentsWidth("input", "output")
	switch i, _ := w.segments(shows, mainChoice, right, r.Y+11); i {
	case 0:
		w.shown.ShowInput = flip(w.shown.ShowInput, EntryKey(in))
		w.saveShown()
	case 1:
		w.shown.ShowOutput = flip(w.shown.ShowOutput, EntryKey(in))
		w.saveShown()
	}
	right -= width(w.sans, "show", sizeText) + 8
	w.text(w.sans, "show", right, r.Y+13, sizeText, col(colFaint))
	right -= 8
	if w.rawMIDI != nil {
		// Where programs that read raw MIDI devices find it.
		label := RawPortLabel(in, r.Width < 780)
		right -= w.chipWidth(label)
		w.drawRawPort(in, label, right, r.Y+11)
		right -= 8
	}
	if isKeyboard(in) {
		w.drawSign(in, right-12, r.Y+10)
		right -= 12 + 18
	}
	// The name and what the device is have the room that is left.
	room := right - 14 - x
	name := fit(w.bold, in.Name, sizeName, room)
	w.text(w.bold, name, x, y, sizeName, col(colText))
	if left := room - width(w.bold, name, sizeName) - 12; left > 40 {
		// The profile's name in the colour of whose it is.
		profile := in.Profile
		if in.Generated {
			profile += " (generated)"
		}
		parts := []struct {
			text string
			ink  RGB
		}{{in.Type + " · profile ", colFaint}, {profile, profileColour(in)}}
		ax := x + width(w.bold, name, sizeName) + 12
		at := ax
		for _, part := range parts {
			room := ax + left - at
			if room < 20 {
				break
			}
			shown := fit(w.sans, part.text, sizeText, room)
			w.text(w.sans, shown, at, y+3, sizeText, col(part.ink))
			at += width(w.sans, shown, sizeText)
			if shown != part.text {
				break
			}
		}
		if left -= at - ax + 12; in.Typing && left > 60 {
			// A keyboard HIDI does not take from the system, and why.
			note := fit(w.sans, "typing not blocked: no toggle key", sizeText, left)
			w.text(w.sans, note, at+12, y+3, sizeText, col(colUnsaved))
		}
	}

	// The numbers are set in the fixed-width font with a fixed number of
	// places, so that nothing moves sideways when one of them changes.
	// What can be changed from here is in a frame of its own, with the
	// buttons that step it, which act while the device plays.
	y += 30
	left, end := x, r.X+r.Width-cardPad
	w.clip(rl.NewRectangle(r.X, y-6, r.Width-cardPad+6, line.height()+2))
	for i, s := range line.steps {
		if line.second && i == len(line.steps)-1 {
			x, y = left, y+cardRow // the layout begins the second row
		}
		down, up, after := w.stepGroup(s, line.short, x, y)
		switch {
		case down:
			w.command(in.MIDIName, s.down)
		case up:
			w.command(in.MIDIName, s.up)
		}
		x = after + stepGap
	}
	x += 6
	for _, field := range line.fields {
		label, gap := field.label, float32(16)
		if line.short {
			label, gap = field.short, 10
		}
		if field.value == "" || line.short && field.long {
			continue // no chord remembered; the notes in the short form
		}
		if label != "" {
			w.text(w.sans, label, x, y, sizeText, col(colFaint))
			x += width(w.sans, label, sizeText) + 6
		}
		ink := colText
		if field.busy != nil {
			ink = *field.busy
		}
		// Only a long chord can be wider than what is left.
		value := fit(w.mono, field.value, sizeMono, end-x)
		w.text(w.mono, value, x, y+1, sizeMono, col(ink))
		if value != field.value {
			w.hint(rl.NewRectangle(x, y-2, end-x, 20), field.value)
		}
		x += width(w.mono, value, sizeMono) + gap
	}
	w.unclip()

	// What the device itself reports, then what is played because of it.
	inner := r.Width - 2*cardPad
	y = r.Y + line.top()
	if showInput {
		w.drawInput(in, r.X+cardPad, y, inner)
		y += w.inputHeight(in, inner) + 10
	}
	if showOutput {
		w.drawSends(in, r.X+cardPad, y, inner)
		y += w.sendsHeight(in, inner)
		w.drawPiano(in, rl.NewRectangle(r.X+cardPad, y, inner, pianoH))
	}
}

// statusField is one item of the line of an instrument's state: its
// label, the label of the short form, where an empty one leaves the value
// alone, and the value, tinted where busy says so. long says that the
// short form leaves the item out.
type statusField struct {
	label, short, value string
	busy                *RGB
	long                bool
}

// statusWidth is how wide the fields of the line are, in full or short.
func (w *window) statusWidth(fields []statusField, short bool) float32 {
	total := float32(0)
	for _, f := range fields {
		if f.value == "" || short && f.long {
			continue
		}
		label, gap := f.label, float32(16)
		if short {
			label, gap = f.short, 10
		}
		if label != "" {
			total += width(w.sans, label, sizeText) + 6
		}
		total += width(w.mono, f.value, sizeMono) + gap
	}
	return total
}

// stepField is a field of the line of an instrument's state that the
// card's buttons step, by the commands down and up. room is the width kept
// for the value where that is not as wide as the value itself, and on says
// that the buttons act.
type stepField struct {
	statusField
	down, up string
	room     float32
	on       bool
}

// valueWidth is the width the value has in its frame.
func (s stepField) valueWidth(w *window) float32 {
	if s.room > 0 {
		return s.room
	}
	return width(w.mono, s.value, sizeMono)
}

// maxLayoutRoom is the most room the name of a layout gets on a card; a
// longer one is cut.
const maxLayoutRoom = 150

// layoutRoom is the width kept for the name of an instrument's layout: that
// of the longest name the profile has, so that the buttons beside it stay
// under the pointer as they are clicked.
func (w *window) layoutRoom(in ipc.Instrument) float32 {
	room := width(w.mono, in.Layout, sizeMono)
	for _, name := range in.Layouts {
		room = max(room, width(w.mono, name, sizeMono))
	}
	return min(room, maxLayoutRoom)
}

// The frame of a stepped field, and its buttons.
const (
	stepGap    = 6  // between two frames
	stepButton = 20 // the side of a button
	stepHigh   = 26 // the height of a frame
)

// stepsWidth is how wide the frames of the stepped fields are together,
// with the room after them.
func (w *window) stepsWidth(steps []stepField, short bool) float32 {
	total := float32(6)
	for _, s := range steps {
		total += w.stepGroupWidth(s, short) + stepGap
	}
	return total
}

func (w *window) stepGroupWidth(s stepField, short bool) float32 {
	return w.stepLabelWidth(s, short) + stepButton + 5 + s.valueWidth(w) + 5 + stepButton + 3
}

// stepLabelWidth is how far the first button is from the frame's edge.
func (w *window) stepLabelWidth(s stepField, short bool) float32 {
	label := s.label
	if short {
		label = s.short
	}
	if label == "" {
		return 3
	}
	return 8 + width(w.sans, label, sizeText) + 6
}

// stepGroup draws a field the buttons step, in its frame at x, with the
// text on the line at y: "label [−] value [+]". The buttons act where the
// field says so and repeat while held. It reports the clicks, and where the
// frame ends.
func (w *window) stepGroup(s stepField, short bool, x, y float32) (down, up bool, right float32) {
	label := s.label
	if short {
		label = s.short
	}
	frame := rl.NewRectangle(x, y-5, w.stepGroupWidth(s, short), stepHigh)
	rl.DrawRectangleRoundedLinesEx(frame, 0.35, 6, w.hair(), col(colPanelEdge))
	w.text(w.sans, label, x+8, y, sizeText, col(colFaint))
	x += w.stepLabelWidth(s, short)
	by := y - 2
	down = w.stepPush("−", rl.NewRectangle(x, by, stepButton, stepButton), s.on)
	x += stepButton + 5
	room := s.valueWidth(w)
	value := fit(w.mono, s.value, sizeMono, room)
	// A value narrower than its room stands in the middle of it.
	w.text(w.mono, value, x+(room-width(w.mono, value, sizeMono))/2, y+1, sizeMono, col(colText))
	if value != s.value {
		w.hint(rl.NewRectangle(x, frame.Y, room, frame.Height), s.value)
	}
	x += room + 5
	up = w.stepPush("+", rl.NewRectangle(x, by, stepButton, stepButton), s.on)
	return down, up, frame.X + frame.Width
}

// stepPush draws one small button of a stepped field, faint and deaf
// where on is false, and reports its clicks, which repeat while it is
// held.
func (w *window) stepPush(glyph string, r rl.Rectangle, on bool) bool {
	gx := r.X + (r.Width-width(w.sans, glyph, sizeText))/2
	if !on {
		w.text(w.sans, glyph, gx, r.Y+2, sizeText, colA(colFaint, 90))
		return false
	}
	fire, lit := w.pushed(pressID{glyph, r.X, r.Y}, r, true)
	over := w.hovered(r)
	switch {
	case lit:
		rl.DrawRectangleRounded(r, 0.35, 6, col(colPushed))
	case over:
		w.setCursor(rl.MouseCursorPointingHand)
		rl.DrawRectangleRounded(r, 0.35, 6, col(colPanelEdge))
	}
	w.text(w.sans, glyph, gx, r.Y+2, sizeText, col(colText))
	return fire
}

// deviceCommand is a command a card's button asks of an instrument, named
// by its MIDI device: the ID may be that of two.
type deviceCommand struct{ instrument, command string }

// command asks HIDI to have an instrument, named by its MIDI device, carry
// out a command. The commands go in the order they were asked for, one after
// another; while too many wait, as when HIDI does not answer, more are
// dropped.
func (w *window) command(instrument, command string) {
	w.requests.Add(1)
	select {
	case w.commands <- deviceCommand{instrument, command}:
	default:
		w.requests.Done()
	}
}

// sendCommands hands the commands the cards ask for to HIDI until there can
// be no more.
func (w *window) sendCommands() {
	for c := range w.commands {
		w.request(func(ctx context.Context) { w.hidi.DeviceCommand(ctx, c.instrument, c.command) })
		w.requests.Done()
	}
}

// drawSign draws the sign of the lights of a keyboard, the logo of
// OpenRGB, with its right edge at right, and turns what is done with the
// lights over when it is clicked: on, off, shown in the window only, and
// on again. On, it is in colour where HIDI lights the keyboard and grey
// where it cannot; off, faded halfway to grey; shown only, yellow. The
// pointer resting on it says what it is now and what a click makes it.
func (w *window) drawSign(in ipc.Instrument, right, y float32) {
	const high = 21
	now, next := LightStates(in)
	look := icon.RGBGrey
	switch {
	case in.LightMode == LightsSimulated:
		look = icon.RGBYellow
	case in.LightMode == LightsOff:
		look = icon.RGBMuted
	case in.Lit:
		look = icon.RGBColour
	}
	picture := w.signs[look]
	wide := high * float32(picture.Width) / float32(picture.Height)
	area := rl.NewRectangle(right-wide, y, wide, high)
	over := w.hovered(area)
	// Whatever it shows, the sign lights up under the pointer, as a
	// button does: a ground behind it, and a grey or turned-off sign
	// comes up from faint.
	strength := uint8(255)
	switch {
	case over:
		pad := float32(3)
		rl.DrawRectangleRounded(rl.NewRectangle(area.X-pad, area.Y-pad, area.Width+2*pad, area.Height+2*pad), 0.4, 6, col(colPanelEdge))
	case look == icon.RGBGrey:
		strength = 170
	case look == icon.RGBMuted:
		strength = 140
	}
	w.hint(area, "current: "+now+"\nnext: "+next)
	if w.clicked(area) {
		id, mode := in.ID, NextLightMode(in)
		// Lights that are only shown are shown on the drawn keyboard, so
		// that is brought into view with them.
		if key := EntryKey(in); mode == LightsSimulated && !slices.Contains(w.shown.ShowInput, key) {
			w.shown.ShowInput = append(slices.Clone(w.shown.ShowInput), key)
			w.saveShown()
		}
		w.ask(func(ctx context.Context) { w.hidi.SetLights(ctx, id, mode) })
	}
	rl.DrawTexturePro(picture, rl.NewRectangle(0, 0, float32(picture.Width), float32(picture.Height)), area, rl.NewVector2(0, 0), 0, rl.NewColor(255, 255, 255, strength))
}

// drawRawPort draws the button of an instrument's Virtual Raw MIDI port,
// lit while it has one, which opens the list to choose it from.
func (w *window) drawRawPort(in ipc.Instrument, label string, x, y float32) {
	r := rl.NewRectangle(x, y, w.chipWidth(label), chipH)
	lit := colSubAccent
	on := in.RawMIDI != ""
	if RawPortMissing(in) {
		on, lit = true, Mix(colUnsaved, colBackground, 0.55)
	}
	w.hint(r, RawPortNote(in, *w.rawMIDI))
	if !w.litChip(label, on, lit, colText, x, y) {
		return
	}
	id, name := in.ID, in.MIDIName
	choices := func() []RawPortChoice {
		s, _ := w.model.SnapshotAt()
		return RawPortChoices(s, name)
	}
	// What a click chooses is what was drawn, whatever came in since.
	var drawn []RawPortChoice
	w.openMenu(r, "Raw MIDI port of "+in.Name, func() []menuItem {
		drawn = choices()
		items := make([]menuItem, len(drawn))
		for i, c := range drawn {
			items[i] = menuItem{label: c.Label, note: c.Note, on: c.On}
		}
		return items
	}, func(i int) {
		port := drawn[i].Port
		w.ask(func(ctx context.Context) { w.hidi.SetRawPort(ctx, id, port) })
	})
}

// tint returns the colour for a rate that is not zero, and nil for one
// that is.
func tint(rate int, colour *RGB) *RGB {
	if rate > 0 {
		return colour
	}
	return nil
}

// unsaved reports whether a profile file has changes in the window that
// were not saved.
func (w *window) unsaved(path string) bool {
	e := w.docs[path]
	return e != nil && e.doc.Dirty()
}

// saveShown notes what is shown of which instrument for the next time the
// window opens, among what HIDI keeps for itself. It is no setting, and
// the settings file is not touched.
func (w *window) saveShown() { w.shown.Save(w.opts.Paths.Window()) }

// drawPiano draws the keyboard of notes, with those that are on lit.
func (w *window) drawPiano(in ipc.Instrument, r rl.Rectangle) {
	on := map[int]bool{}
	for _, n := range in.Notes {
		on[n] = true
	}
	for _, k := range Piano(firstNote, lastNote, r.X, r.Y, r.Width, r.Height) {
		rect := rl.NewRectangle(k.X, k.Y, k.W, k.H)
		switch {
		case on[k.Note]:
			rl.DrawRectangleRec(rect, col(colAccent))
		case k.Black:
			rl.DrawRectangleRec(rect, col(colBlackKey))
		default:
			rl.DrawRectangleRec(rect, col(colWhiteKey))
		}
		if !k.Black {
			rl.DrawRectangleLinesEx(rect, 0.5, col(colPanel))
			if k.Note%12 == 0 && k.W >= 9 {
				// Every C carries its octave; note 60 is C3 in HIDI.
				label := fmt.Sprintf("%d", k.Note/12-2)
				w.text(w.mono, label, k.X+(k.W-width(w.mono, label, 9))/2, k.Y+k.H-11, 9, col(colOff))
			}
		}
	}
}

// A keyboard is drawn as one; every other device as the list of what it
// reported.
func isKeyboard(in ipc.Instrument) bool { return in.Type == "keyboard" }

// An axis is drawn as a line of its own: its name, a bar that fills from
// the left, and its value.
const (
	axisBarMin = 64 // the least width of the bar
	axisBarH   = 8
	axisSize   = 12 // of the lettering
	axisGap    = 22 // between two axes beside each other
	knobNameH  = 15 // the line of the name below a virtual knob, with the room that sets it off from the next
)

// chipRows counts the rows the buttons take when they are set one after
// another across the width.
func (w *window) chipRows(in ipc.Instrument, inner float32) int {
	if len(in.Buttons) == 0 {
		return 0
	}
	row := newFlow(0, inner, 0, 1, 6)
	w.buttonChips(in, row, nil)
	return row.lines
}

// newline makes the next thing start a line of its own, unless the line
// it is on is still empty.
func (f *flow) newline() {
	if f.x > f.left {
		f.x, f.y = f.left, f.y+f.step
		f.lines++
	}
}

// buttonChips sets out the buttons of an instrument, one after another,
// and calls draw, when it is given, for each with where it goes. Those of
// the main part come first; each other part, such as the keyboard a game
// controller also is, starts a line with its name, and its buttons follow
// by their names: profiles number the main part only.
func (w *window) buttonChips(in ipc.Instrument, row *flow, draw func(r rl.Rectangle, label string, down bool)) {
	part := ""
	for i, b := range in.Buttons {
		label := ButtonLabel(in, i, w.names)
		if b.Part != "" {
			if b.Part != part {
				part = b.Part
				row.newline()
				hw := width(w.sans, part, sizeText)
				hx, hy := row.put(hw)
				if draw != nil {
					w.text(w.sans, part, hx, hy+(chipH-sizeText)/2, sizeText, col(colFaint))
				}
			}
			label = strings.TrimPrefix(label, b.Part+":")
		}
		cw := w.chipWidth(label)
		cx, cy := row.put(cw)
		if draw != nil {
			draw(rl.NewRectangle(cx, cy, cw, chipH), label, b.Down)
		}
	}
}

// axisLayout says how the axes of an instrument are set out: how many
// beside each other, how wide each of them, and how wide the names.
func (w *window) axisLayout(in ipc.Instrument, inner float32) (cols int, cell, label float32) {
	for i := range in.Axes {
		label = max(label, width(w.mono, AxisLabel(in, i, w.names), axisSize))
	}
	least := label + 8 + axisBarMin + 8 + width(w.mono, "0.00", axisSize) + axisGap
	cols = max(int((inner+axisGap)/least), 1)
	return cols, (inner + axisGap) / float32(cols), label
}

// sendsLayout says how the controllers an instrument sends are set out,
// as axisLayout does for the axes.
func (w *window) sendsLayout(in ipc.Instrument, inner float32) (cols int, cell, label, value float32) {
	for _, c := range in.Controllers {
		label = max(label, width(w.mono, ControllerLabel(c, in.Channel), axisSize))
	}
	value = width(w.mono, "+100%", axisSize)
	least := label + 8 + axisBarMin + 8 + value + axisGap
	cols = max(int((inner+axisGap)/least), 1)
	return cols, (inner + axisGap) / float32(cols), label, value
}

// sendsHeight is the height the controllers an instrument sends take,
// with the room below them.
func (w *window) sendsHeight(in ipc.Instrument, inner float32) float32 {
	if len(in.Controllers) == 0 {
		return 0
	}
	cols, _, _, _ := w.sendsLayout(in, inner)
	h := float32(6)
	for row := range slices.Chunk(in.Controllers, cols) {
		h += sendsRowHeight(row)
	}
	return h
}

// sendsRowHeight is the height of a row of controllers: with a line below
// the bars where one of them is of a virtual knob with a name.
func sendsRowHeight(row []ipc.Controller) float32 {
	if slices.ContainsFunc(row, func(c ipc.Controller) bool { return c.Label != "" }) {
		return axisRowH + knobNameH
	}
	return axisRowH
}

// drawSends draws what the instrument sends by the position of its
// controls, as MIDI has it: every controller and the pitch bend with a
// bar and the value last sent, in the order of the controls that drive
// them, which is the order of the axes above. What a virtual knob sends
// is drawn as what any control sends, with the name the user gave the
// knob below it.
func (w *window) drawSends(in ipc.Instrument, x, y, inner float32) {
	cols, cell, labelW, valueW := w.sendsLayout(in, inner)
	for row := range slices.Chunk(in.Controllers, cols) {
		for i, c := range row {
			cx := x + float32(i)*cell
			label := ControllerLabel(c, in.Channel)
			w.text(w.mono, label, cx+labelW-width(w.mono, label, axisSize), y+3, axisSize, col(colFaint))
			bar := cell - axisGap - labelW - 16 - valueW
			if c.Label != "" {
				// Centred below the bar, as far as the label and the
				// value beside it reach.
				name := fit(w.sans, c.Label, axisSize, bar+2*(8+min(labelW, valueW)))
				w.text(w.sans, name, cx+labelW+8+(bar-width(w.sans, name, axisSize))/2, y+axisRowH-4, axisSize, col(colFaint))
			}
			c.Knob = "" // no line where a knob stands before it sent
			w.drawLevel(c, cx+labelW+8, y, bar, valueW, colMIDI)
		}
		y += sendsRowHeight(row)
	}
}

// drawLevel draws where a controller stands on a row at x, y: a bar as
// wide as wide, filled to its value, and the value after it, right-aligned in
// valueW. A knob's bar has a line at its level too, which shows at 0 and
// in the middle, and where the knob starts before it sent anything.
func (w *window) drawLevel(c ipc.Controller, x, y, wide, valueW float32, fill RGB) {
	mark := -1.0
	if c.Knob != "" {
		mark = KnobAt(c)
	}
	w.drawLevelMark(c, mark, x, y, wide, valueW, fill)
}

// drawLevelMark draws a controller's level as drawLevel does, with the
// white line at mark, from 0 to 1, or none for a mark below 0.
func (w *window) drawLevelMark(c ipc.Controller, mark float64, x, y, wide, valueW float32, fill RGB) {
	bar := w.drawBar(rl.NewRectangle(x, y+(axisRowH-axisBarH)/2, wide, axisBarH))
	from, to := ControllerLevel(c)
	w.fillBar(bar, from, to, fill)
	if c.Bend {
		// No bend is in the middle: on the pixel edge the fill of a bend
		// either way stops at.
		mid := w.span(bar, 0.5, 0.5).X
		rl.DrawRectangleRec(rl.NewRectangle(mid, bar.Y-2, 1/w.px(), bar.Height+4), col(colOff))
	}
	if mark >= 0 {
		line := w.span(bar, mark, mark)
		rl.DrawRectangleRec(rl.NewRectangle(min(max(line.X-1/w.px(), bar.X), bar.X+bar.Width-2/w.px()), bar.Y-2, 2/w.px(), bar.Height+4), col(colText))
	}
	value := ControllerValue(c)
	w.text(w.mono, value, bar.X+bar.Width+8+valueW-width(w.mono, value, axisSize), y+3, axisSize, col(colText))
}

// inputHeight is the height the raw input of a device takes.
func (w *window) inputHeight(in ipc.Instrument, inner float32) float32 {
	if isKeyboard(in) {
		unit := min(inner/KeyboardUnitsW, keyUnit)
		return unit*KeyboardUnitsH + 24 // and the line of other keys
	}
	if len(in.Buttons) == 0 && len(in.Axes) == 0 {
		return 22
	}
	h := float32(w.chipRows(in, inner)) * (chipH + 6)
	if n := len(in.Axes); n > 0 {
		cols, _, _ := w.axisLayout(in, inner)
		h += float32((n+cols-1)/cols) * axisRowH
	}
	return h
}

// pressed is the colour of a control that is down: the accent while the
// devices play, a grey while they do not.
func (w *window) pressed() RGB {
	if w.active {
		return colAccent
	}
	return colIdleDown
}

// downChip draws a control of the device as a chip with its name over r:
// filled while it is down, an outline while it is not.
func (w *window) downChip(r rl.Rectangle, label string, down bool) {
	if down {
		rl.DrawRectangleRounded(r, 0.4, 6, col(w.pressed()))
		w.text(w.mono, label, r.X+7, r.Y+3, sizeMono, col(colBar))
		return
	}
	rl.DrawRectangleRoundedLinesEx(r, 0.4, 6, w.hair(), col(colPanelEdge))
	w.text(w.mono, label, r.X+7, r.Y+3, sizeMono, col(colFaint))
}

// drawBar draws the ground of a bar over r, with each end on a pixel edge,
// and returns where it is drawn: what fillBar fills.
func (w *window) drawBar(r rl.Rectangle) rl.Rectangle {
	bar := w.span(r, 0, 1)
	rl.DrawRectangleRounded(bar, 1, 4, col(colBar))
	return bar
}

// fillBar fills a bar from the share from of its width to the share to,
// where that is a pixel wide at least, each end on a pixel edge by itself.
func (w *window) fillBar(bar rl.Rectangle, from, to float64, c RGB) {
	if fill := w.span(bar, from, to); fill.Width >= 1 {
		rl.DrawRectangleRounded(fill, 1, 4, col(c))
	}
}

func (w *window) drawInput(in ipc.Instrument, x, y, inner float32) {
	if isKeyboard(in) {
		w.drawKeyboard(in, x, y, inner)
		return
	}
	if len(in.Buttons) == 0 && len(in.Axes) == 0 {
		w.text(w.sans, "Press a button or move a stick to display it.", x, y+2, sizeText, col(colFaint))
		return
	}
	// The buttons, one after another.
	row := newFlow(x, x+inner, y, chipH+6, 6)
	w.buttonChips(in, row, w.downChip)
	cy := row.y
	if !row.empty() {
		cy += chipH + 6
	}
	// The axes: the name, a bar for the position, and the number.
	cols, cell, labelW := w.axisLayout(in, inner)
	valueW := width(w.mono, "0.00", axisSize)
	for i, a := range in.Axes {
		ax := x + float32(i%cols)*cell
		ay := cy + float32(i/cols)*axisRowH
		label := AxisLabel(in, i, w.names)
		w.text(w.mono, label, ax+labelW-width(w.mono, label, axisSize), ay+3, axisSize, col(colFaint))
		bar := w.drawBar(rl.NewRectangle(ax+labelW+8, ay+(axisRowH-axisBarH)/2, cell-axisGap-labelW-16-valueW, axisBarH))
		if a.Known {
			w.fillBar(bar, 0, min(max(a.Value, 0), 1), w.pressed())
		}
		// A mark where the axis rests, as the profile reads it.
		if a.Bound {
			w.neutralMark(bar.X+bar.Width*float32(min(max(a.Rest, 0), 1)), bar.Y)
		}
		// An axis the device listed and has said nothing of stands
		// nowhere that is known.
		shown, ink := fmt.Sprintf("%.2f", a.Value), colText
		if !a.Known {
			shown, ink = "  – ", colFaint
		}
		w.text(w.mono, shown, bar.X+bar.Width+8, ay+3, axisSize, col(ink))
	}
}

// drawKeyboard draws a full-size keyboard. Every key has the colour of
// what it does in the layout that is selected, as in the view that
// changes a profile. Where HIDI sets the lights of the keyboard itself,
// every key also glows in the colour of its light, so that the drawing
// shows what the keyboard shows. Keys that are down stand out, and those
// that are not on the drawing are named in a line below it.
func (w *window) drawKeyboard(in ipc.Instrument, x, y, inner float32) {
	drawn := map[string]bool{}
	down := map[string]bool{}
	for _, b := range in.Buttons {
		if b.Down {
			down[controlName(b.Part, b.Name)] = true
		}
	}
	roles := make(map[string]ipc.Key, len(in.Keys))
	for _, k := range in.Keys {
		roles[k.Name] = k
	}
	// glowing says that the keys glow in the colours of their lights:
	// those HIDI sets on the keyboard, or shows in the window only.
	glowing := in.Lit || in.Simulated
	var lights map[string]RGB
	var rest RGB
	if glowing {
		rest = ParseColour(in.LightRest)
		lights = make(map[string]RGB, len(in.Lights))
		for _, l := range in.Lights {
			lights[l.Name] = ParseColour(l.Colour)
		}
	}
	// light is the colour a key glows in; black for none.
	light := func(name string) RGB {
		if !glowing {
			return RGB{}
		}
		if c, own := lights[name]; own {
			return Glow(c)
		}
		return Glow(rest)
	}
	unit := min(inner/KeyboardUnitsW, keyUnit)
	labelSize := min(float32(10), unit*0.42)
	keys := Keyboard()
	rect := func(key KeyCap) rl.Rectangle {
		return rl.NewRectangle(x+key.X*unit+1, y+key.Y*unit+1, key.W*unit-2, key.H*unit-2)
	}
	pressed := w.pressed()

	// The caps first, then the glow of every light, which adds to what
	// is under it as light does, then what stands on the caps.
	for _, key := range keys {
		role := roles[key.Name]
		// What the key does shows at half strength here: the view is of
		// what is pressed, with the roles as a background to it.
		fill := Mix(colBar, KeyColour(role.Role, role.Note, in.Octave, in.Transpose, w.caps()), 0.5)
		if down[key.Name] && !glowing {
			fill = pressed
		}
		rl.DrawRectangleRounded(rect(key), 0.25, 4, col(fill))
	}
	if glowing {
		rl.BeginBlendMode(rl.BlendAdditive)
		src := rl.NewRectangle(0, 0, float32(w.glow.Width), float32(w.glow.Height))
		for _, key := range keys {
			if c := light(key.Name); c != (RGB{}) {
				rl.DrawTexturePro(w.glow, src, rect(key), rl.NewVector2(0, 0), 0, col(c))
			}
		}
		rl.EndBlendMode()
	}
	for _, key := range keys {
		r := rect(key)
		isDown := down[key.Name]
		drawn[key.Name] = true
		ink := colFaint
		switch c := light(key.Name); {
		case glowing && isDown:
			rl.DrawRectangleRoundedLinesEx(r, 0.25, 4, 2, col(pressed))
			fallthrough
		case glowing:
			// Dark letters on a bright light, bright ones on a dim one.
			ink = colText
			if (int(c.R)*299+int(c.G)*587+int(c.B)*114)/1000 > 150 {
				ink = colBar
			}
		case isDown:
			ink = colBar
		case roles[key.Name].Role != "":
			ink = colKeyInk
		}
		if key.Label != "" && unit >= 16 {
			w.text(w.mono, key.Label, r.X+(r.Width-width(w.mono, key.Label, labelSize))/2, r.Y+(r.Height-labelSize)/2, labelSize, col(ink))
		}
	}
	// The keys the device sent that have no place on the drawing, in
	// the order they first came: they stay, lit while they are down, so
	// that nothing comes and goes and nothing moves. The line is there,
	// named, before the first of them comes.
	var others []string
	for _, b := range in.Buttons {
		if name := controlName(b.Part, b.Name); !drawn[name] {
			others = append(others, name)
		}
	}
	oy := y + unit*KeyboardUnitsH + 5
	w.text(w.sans, "other keys", x, oy, sizeText, col(colFaint))
	ox := x + width(w.sans, "other keys", sizeText) + 10
	for _, name := range others {
		cw := w.chipWidth(name)
		if ox+cw > x+inner {
			break
		}
		w.downChip(rl.NewRectangle(ox, oy-2, cw, chipH), name, down[name])
		ox += cw + 6
	}
}

// loadGlow makes the picture of a light under a key: brightest in the
// middle and fading to nothing at the edge, as a blurred dot. It is
// stretched over a key and tinted with the colour of the light.
func loadGlow() rl.Texture2D {
	const size = 64
	img := rl.GenImageColor(size, size, rl.Blank)
	for py := range size {
		for px := range size {
			dx, dy := (float64(px)+0.5)/size*2-1, (float64(py)+0.5)/size*2-1
			// A bell over the whole key, and a small bright core.
			d2 := dx*dx + dy*dy
			level := 0.75*math.Exp(-d2/0.5) + 0.25*math.Exp(-d2/0.03)
			// Nothing at the very edge, so that the rounded corners of
			// the cap stay as they are.
			edge := min(1-math.Abs(dx), 1-math.Abs(dy)) * 8
			level *= min(max(edge, 0), 1)
			v := uint8(min(level, 1)*255 + 0.5)
			rl.ImageDrawPixel(img, int32(px), int32(py), rl.NewColor(v, v, v, 255))
		}
	}
	tex := rl.LoadTextureFromImage(img)
	rl.UnloadImage(img)
	rl.SetTextureFilter(tex, rl.FilterBilinear)
	return tex
}

// loadPicture makes a texture of a picture that is drawn smaller than it
// is, and turned: smoothed, also when it is drawn much smaller.
func loadPicture(size int, at func(x, y int) rl.Color) rl.Texture2D {
	return loadPictureSize(size, size, at)
}

func loadPictureSize(wide, high int, at func(x, y int) rl.Color) rl.Texture2D {
	img := rl.GenImageColor(wide, high, rl.Blank)
	for py := range high {
		for px := range wide {
			rl.ImageDrawPixel(img, int32(px), int32(py), at(px, py))
		}
	}
	tex := rl.LoadTextureFromImage(img)
	rl.UnloadImage(img)
	rl.GenTextureMipmaps(&tex)
	rl.SetTextureFilter(tex, rl.FilterTrilinear)
	return tex
}

// loadGear makes the picture of the gear: white, to be drawn in any
// colour.
func loadGear() rl.Texture2D {
	const size = 128
	alpha := GearAlpha(size)
	return loadPicture(size, func(x, y int) rl.Color { return rl.NewColor(255, 255, 255, alpha[y*size+x]) })
}

// loadIcon makes the picture of HIDI's icon in the given colours.
// logoMeter is the icon of the header with the values of the knobs that
// keys hold over it, as the icon in the tray shows them.
type logoMeter struct {
	watch tray.KnobWatch
	// shown is the meter the picture shows, as it rounds, and learning
	// whether it is in the colours of learning mode.
	shown    icon.Meter
	learning bool
	tex      rl.Texture2D
	has      bool
}

// logoSize is how many pixels wide and high the icon with the meter is
// drawn: as large as the header shows it at twice the size.
const logoSize = 64

// picture returns the icon with the meter over it, drawn anew where it
// shows something else than the last time.
func (l *logoMeter) picture(m icon.Meter, learning bool) rl.Texture2D {
	m = m.Rounded(logoSize)
	if l.has && m == l.shown && learning == l.learning {
		return l.tex
	}
	l.free()
	colours := icon.On
	if learning {
		colours = icon.Learning
	}
	img := icon.RenderMeter(logoSize, colours, m)
	l.tex = loadPicture(logoSize, func(x, y int) rl.Color {
		c := img.NRGBAAt(x, y)
		return rl.NewColor(c.R, c.G, c.B, c.A)
	})
	l.shown, l.learning, l.has = m, learning, true
	return l.tex
}

// free lets go of the picture, if there is one.
func (l *logoMeter) free() {
	if l.has {
		rl.UnloadTexture(l.tex)
		l.has = false
	}
}

func loadIcon(colours icon.Colours) rl.Texture2D {
	const size = 128
	img := icon.Render(size, colours)
	return loadPicture(size, func(x, y int) rl.Color {
		c := img.NRGBAAt(x, y)
		return rl.NewColor(c.R, c.G, c.B, c.A)
	})
}

// newest is what the window knows about newer releases of HIDI.
type newest struct {
	// on says that the user wants the window to ask, and check is what
	// asks; without it nothing is asked.
	on    bool
	check func(context.Context) (update.Result, error)

	mu      sync.Mutex
	asking  bool
	asked   time.Time
	result  *update.Result
	problem string
}

// look asks for the newest release if it is time to: when the window
// has not asked yet, a day after an answer, and an hour after a failure.
func (n *newest) look(ctx context.Context, now time.Time, done func()) {
	if !n.on || n.check == nil {
		return
	}
	n.mu.Lock()
	defer n.mu.Unlock()
	wait := update.Interval
	if n.problem != "" {
		wait = time.Hour
	}
	if n.asking || !n.asked.IsZero() && now.Sub(n.asked) < wait {
		return
	}
	n.asking, n.asked = true, now
	go func() {
		ctx, cancel := context.WithTimeout(ctx, 20*time.Second)
		defer cancel()
		result, err := n.check(ctx)
		n.mu.Lock()
		n.asking, n.problem = false, ""
		if err != nil {
			n.problem = err.Error()
		} else {
			n.result = &result
		}
		n.mu.Unlock()
		done()
	}()
}

// words returns what the corner of the status bar says about releases,
// whether that is news, and the page a click opens.
func (n *newest) words() (label string, news bool, page string) {
	if !n.on || n.check == nil {
		return "", false, ""
	}
	n.mu.Lock()
	defer n.mu.Unlock()
	switch {
	case n.result != nil && n.result.Newer:
		return "update available: " + n.result.Newest, true, n.result.Page
	case n.result != nil && update.Known(n.result.Current):
		return "up to date", false, n.result.Page
	case n.result != nil:
		return "latest release: " + n.result.Newest, false, n.result.Page
	case n.problem != "":
		return "update check failed", false, update.Project + "/releases"
	}
	return "checking for updates", false, update.Project + "/releases"
}

// drawUpdate draws what is known of newer releases at the right end of
// the status bar and returns how much of the bar that takes. A click
// opens the page of the release.
func (w *window) drawUpdate(bar rl.Rectangle, right float32) float32 {
	w.newest.look(w.ctx, time.Now(), w.model.Touch)
	label, news, page := w.newest.words()
	if label == "" {
		return 0
	}
	lw := width(w.sans, label, sizeText-1)
	area := rl.NewRectangle(right-lw-6, bar.Y+4, lw+12, bar.Height-8)
	ink := colA(colFaint, 150)
	if news {
		ink = col(colUnsaved)
	}
	// The pointer stays as it is on the whole bar; the note says what
	// a click does.
	w.hint(area, "Open GitHub releases")
	if w.hovered(area) {
		if !news {
			ink = col(colFaint)
		}
		if rl.IsMouseButtonPressed(rl.MouseButtonLeft) {
			if err := openPath(page); err != nil {
				w.settings.message = fmt.Sprintf("Failed to open %s: %v", page, err)
			}
		}
	}
	w.text(w.sans, label, area.X+6, bar.Y+8, sizeText-1, ink)
	return area.Width + 10
}

// warning is one of the warnings on the right of the status bar: a few
// words, all of it when the pointer rests on them, what a click on it
// does, if anything, and what a right click that hides it for good does,
// for one that may be hidden.
type warning struct {
	// kind tells the warning apart from the others whatever its label
	// says at the moment.
	kind         string
	label, about string
	click, hide  func()
}

// warnings returns the warnings of the status bar, from the right in the
// order they came up: one that comes up joins the others on their left,
// and they stay where they are. They are what is changed and not saved,
// which no click hides, and the keyboards that Windows holds as one.
func (w *window) warnings() []warning {
	out := w.warningsNow()
	w.warned = slices.DeleteFunc(w.warned, func(kind string) bool {
		return !slices.ContainsFunc(out, func(warn warning) bool { return warn.kind == kind })
	})
	for _, warn := range out {
		if !slices.Contains(w.warned, warn.kind) {
			w.warned = append(w.warned, warn.kind)
		}
	}
	slices.SortStableFunc(out, func(a, b warning) int {
		return slices.Index(w.warned, a.kind) - slices.Index(w.warned, b.kind)
	})
	return out
}

// warningsNow returns the warnings of the status bar, in no order of
// their coming up.
func (w *window) warningsNow() []warning {
	var out []warning
	if w.settings.edit.Dirty() {
		out = append(out, warning{
			kind:  "settings",
			label: "unsaved settings",
			about: "Settings have unsaved changes, which will be lost when HIDI restarts.\n\nClick to open settings, then save or revert.",
			click: func() { w.gear.set(true, time.Now()) },
		})
	}
	var unsaved []string
	for path := range w.docs {
		if w.unsaved(path) {
			unsaved = append(unsaved, path)
		}
	}
	if len(unsaved) > 0 {
		slices.Sort(unsaved)
		label := "unsaved profile"
		if len(unsaved) > 1 {
			label = fmt.Sprintf("%d unsaved profiles", len(unsaved))
		}
		names := make([]string, len(unsaved))
		for i, path := range unsaved {
			names[i] = filepath.Base(path)
		}
		first := unsaved[0]
		out = append(out, warning{
			kind:  "profiles",
			label: label,
			about: "Unsaved profile changes: " + strings.Join(names, ", ") + ". They will be lost when HIDI restarts.\n\nClick to open " + names[0] + ", then save or revert.",
			click: func() { w.editProfile(first, "") },
		})
	}
	if len(w.heldAsOne) >= 2 && !w.shown.HeldAsOneSeen {
		out = append(out, warning{
			kind:  "held as one",
			label: fmt.Sprintf("%d keyboards treated as one", len(w.heldAsOne)),
			about: "Windows cannot distinguish keyboards while typing is blocked, so all keys " +
				"play on the last used keyboard. Turn off \"Block keyboard typing\" to use " +
				"them separately.\n\nRight-click to hide permanently.",
			hide: func() {
				w.shown.HeldAsOneSeen = true
				w.saveShown()
			},
		})
	}
	return out
}

// warningChips returns where the warnings stand on the bar, from right
// on to the left, and where the leftmost begins; at right where there are
// none.
func (w *window) warningChips(bar rl.Rectangle, right float32, warnings []warning) (chips []rl.Rectangle, left float32) {
	left = right
	for i, warn := range warnings {
		if i > 0 {
			left -= 8
		}
		cw := width(w.sans, warn.label, sizeText-1) + 32
		left -= cw
		chips = append(chips, rl.NewRectangle(left, bar.Y+(barH-22)/2, cw, 22))
	}
	return chips, left
}

// drawWarnings draws the warnings of the status bar, each of which says
// all of it when the pointer rests on it.
func (w *window) drawWarnings(warnings []warning, chips []rl.Rectangle) {
	for i, warn := range warnings {
		chip := chips[i]
		rl.DrawRectangleRounded(chip, 0.5, 8, col(Mix(colBar, colUnsaved, 0.14)))
		rl.DrawRectangleRoundedLinesEx(chip, 0.5, 8, w.hair(), col(colUnsaved))
		rl.DrawCircle(int32(chip.X+12), int32(chip.Y+chip.Height/2), 7, col(colUnsaved))
		w.text(w.bold, "!", chip.X+10, chip.Y+3, sizeText, col(colBar))
		w.text(w.sans, warn.label, chip.X+24, chip.Y+3, sizeText-1, col(colUnsaved))
		w.hint(chip, warn.about)
		if warn.click != nil && w.hovered(chip) {
			w.setCursor(rl.MouseCursorPointingHand)
		}
		switch {
		case warn.click != nil && w.clicked(chip):
			warn.click()
		case warn.hide != nil && w.hovered(chip) && rl.IsMouseButtonPressed(rl.MouseButtonRight):
			warn.hide()
		}
	}
}

// drawLog draws the status bar with the last line of the log and, above
// it, the log itself as far as it is pulled up.
func (w *window) drawLog(area rl.Rectangle) {
	lines := w.model.Log()
	bar := rl.NewRectangle(area.X, area.Y, area.Width, barH)
	open := w.logHeight > 0

	// Pulling the bar up and down changes the height of the log; a click
	// on it opens and closes the log. The pointer stays as it is.
	// What is known of newer releases has the right end of the bar, and
	// the warnings stand left of it, each new one on the left of the
	// others; a click there is not a pull at the bar.
	end := bar.X + bar.Width - margin
	right := end
	if label, _, _ := w.newest.words(); label != "" {
		right -= width(w.sans, label, sizeText-1) + 12 + 10
	}
	warnings := w.warnings()
	chips, warnLeft := w.warningChips(bar, right, warnings)
	cornerX := warnLeft
	if len(chips) > 0 {
		cornerX -= 10
	}
	corner := rl.NewRectangle(cornerX, bar.Y, bar.X+bar.Width-cornerX, bar.Height)
	if w.clicked(bar) && !rl.CheckCollisionPointRec(w.mouse(), corner) {
		w.dragging, w.dragMoved = true, false
	}
	if w.dragging {
		if delta := w.dragged().Y; delta != 0 {
			w.dragMoved = true
			w.logHeight = max(w.logHeight-delta, 0)
		}
		if rl.IsMouseButtonReleased(rl.MouseButtonLeft) {
			w.dragging = false
			switch {
			case !w.dragMoved && open:
				w.savedHeight, w.logHeight = w.logHeight, 0
			case !w.dragMoved:
				w.logHeight = w.savedHeight
			case w.logHeight < filterH+2*lineH:
				w.logHeight = 0 // too little to read: closed
			default:
				w.savedHeight = w.logHeight
			}
		}
	}

	rl.DrawRectangleRec(area, col(colBar))
	rl.DrawRectangleRec(rl.NewRectangle(area.X, area.Y, area.Width, 1), col(colPanelEdge))

	// The bar always says the same: the last line up to its message,
	// without what follows it, in its colours but faint, so that it
	// informs without drawing the eye, and what is known of newer
	// releases. The whole line is in the log above.
	w.drawUpdate(bar, end)
	w.drawWarnings(warnings, chips)
	taken := end - cornerX
	if n := len(lines); n > 0 {
		last := lines[n-1].Brief
		if last == "" {
			last = lines[n-1].Text // from a HIDI that does not say
		}
		w.drawLine(last, margin, area.Y+9, area.Width-2*margin-taken, 120)
	} else {
		w.text(w.mono, "log is empty", margin, area.Y+9, sizeMono, colA(colFaint, 120))
	}
	if !open {
		return
	}

	// Below the bar, the choice of what is shown, and then the log.
	strip := rl.NewRectangle(area.X, area.Y+barH, area.Width, filterH)
	body := rl.NewRectangle(area.X, strip.Y+filterH, area.Width, area.Height-barH-filterH)
	if body.Height <= 0 {
		return
	}
	rl.DrawRectangleRec(rl.NewRectangle(area.X, strip.Y, area.Width, 1), colA(colPanelEdge, 120))
	w.drawFilter(strip)
	visible := int(body.Height / lineH)
	w.logScroll += w.wheel(body) * 3
	w.logScroll = min(max(w.logScroll, 0), float32(max(len(lines)-visible, 0)))

	w.clip(body)
	defer w.unclip()
	// The newest line sits at the bottom.
	last := len(lines) - int(w.logScroll)
	y := body.Y + body.Height - lineH - 4
	for i := last - 1; i >= 0 && y > body.Y-lineH; i-- {
		w.drawLine(lines[i].Text, margin, y, body.Width-2*margin, 255)
		y -= lineH
	}
	if len(lines) == 0 {
		w.text(w.mono, "no entries at this level", margin, body.Y+8, sizeMono, col(colFaint))
	}
}

// filterButtons returns where the buttons of the level filter are.
func (w *window) filterButtons(bar rl.Rectangle) []rl.Rectangle {
	var out []rl.Rectangle
	x := bar.X + bar.Width - margin
	for _, Level := range slices.Backward(Levels) {
		bw := width(w.mono, Level, sizeMono) + 16
		x -= bw
		out = append([]rl.Rectangle{rl.NewRectangle(x, bar.Y+7, bw, 20)}, out...)
		x -= 6
	}
	return out
}

// drawFilter draws the choice of the least severe level to show: the
// chosen level and those above it are lit.
func (w *window) drawFilter(bar rl.Rectangle) {
	w.text(w.sans, "Log", margin, bar.Y+9, sizeText, col(colFaint))
	chosen := w.model.MinLevel()
	levelColours := []RGB{AnsiColour(90), AnsiColour(32), AnsiColour(33), AnsiColour(91)}
	buttons := w.filterButtons(bar)
	label := "level"
	w.text(w.sans, label, buttons[0].X-width(w.sans, label, sizeText)-10, bar.Y+9, sizeText, col(colFaint))
	for i, b := range buttons {
		if w.clicked(b) {
			w.model.SetMinLevel(i)
			w.logScroll = 0
			chosen = i
		}
		if i >= chosen {
			rl.DrawRectangleRounded(b, 0.4, 6, colA(levelColours[i], 50))
			w.text(w.mono, Levels[i], b.X+8, b.Y+3, sizeMono, col(levelColours[i]))
		} else {
			rl.DrawRectangleRoundedLinesEx(b, 0.4, 6, w.hair(), col(colPanelEdge))
			w.text(w.mono, Levels[i], b.X+8, b.Y+3, sizeMono, col(colOff))
		}
	}
}

// drawLine draws a log line in the colours HIDI gave it, cut off at the
// width there is.
func (w *window) drawLine(line string, x, y, maxW float32, alpha uint8) {
	// Every character of the fixed-width font is as wide as this one.
	charW := width(w.mono, "0", sizeMono)
	room := int(maxW / charW)
	for _, span := range logging.Spans(line) {
		if room <= 0 {
			return
		}
		s := []rune(span.Text)
		if len(s) > room {
			s = append(s[:max(room-1, 0)], '…')
		}
		w.text(w.mono, string(s), x, y, sizeMono, colA(AnsiColour(span.Fg.Code), alpha))
		x += float32(len(s)) * charW
		room -= len(s)
	}
}
