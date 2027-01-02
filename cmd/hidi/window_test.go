//go:build linux && (amd64 || arm64) && !cgo && !headless

package main

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"math/rand"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/gethiox/HIDI/internal/config"
	"github.com/gethiox/HIDI/internal/control"
	"github.com/gethiox/HIDI/internal/input"
	"github.com/gethiox/HIDI/internal/instrument"
	"github.com/gethiox/HIDI/internal/ipc"
	"github.com/gethiox/HIDI/internal/light"
	"github.com/gethiox/HIDI/internal/logging"
	"github.com/gethiox/HIDI/internal/midi"
	"github.com/gethiox/HIDI/internal/output"
	"github.com/gethiox/HIDI/internal/settings"
	"github.com/gethiox/HIDI/internal/ui/gui"
	"github.com/gethiox/HIDI/internal/update"
)

// The tests below open HIDI's window and use it as a user does: the
// pointer and the keys are those of the display, moved by xdotool. They
// find what to click on by the text on it. The window is connected to all
// of HIDI but the devices and the MIDI ports, which are made up.
//
// They run only where HIDI_WINDOW_TESTS is set, on a display nobody uses:
// scripts/window-test.sh starts one.

// sentNotes is a MIDI device that keeps what it is sent.
type sentNotes struct {
	patientEndpoint
	mu   sync.Mutex
	sent []string
}

func (s *sentNotes) Send(msgs []midi.Message) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, m := range msgs {
		s.sent = append(s.sent, m.String())
	}
	return nil
}

func (s *sentNotes) forget() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.sent = nil
}

func (s *sentNotes) has(what string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return slices.ContainsFunc(s.sent, func(m string) bool { return strings.Contains(m, what) })
}

// desk is HIDI with its window open, and hands to use it with.
type desk struct {
	t       *testing.T
	manager *instrument.Manager
	live    func() string // the settings HIDI goes by
	paths   settings.Paths
	kbd     controlledDevice
	pad     controlledDevice
	synth   sentNotes
	id      string // of the window, for xdotool
	socket  string // the control socket
	opts    gui.Options
	// unsaved is what HIDI keeps that was changed and not saved.
	unsaved func() []ipc.UnsavedProfile
	// slow is how long HIDI takes for a change.
	slow atomic.Int64
	// stop ends HIDI, and shut the window.
	stop, shut func()
	xdo        io.Writer
	xdoOut     *bufio.Reader
	closed     chan error // what the window ended with
	texts      atomic.Pointer[[]gui.Text]
	frames     atomic.Int64
}

func openDesk(t *testing.T, change func(*gui.Options)) *desk {
	t.Helper()
	if os.Getenv("HIDI_WINDOW_TESTS") == "" {
		t.Skip("HIDI_WINDOW_TESTS is not set")
	}
	d := &desk{t: t, closed: make(chan error, 1), shut: func() {}}
	dir := t.TempDir()
	t.Setenv("XDG_STATE_HOME", filepath.Join(dir, "state"))
	files, err := config.BuiltinFiles()
	if err != nil {
		t.Fatal(err)
	}
	d.paths = settings.PathsIn(filepath.Join(dir, "HIDI"))
	if _, err := settings.Prepare(d.paths, files); err != nil {
		t.Fatal(err)
	}
	d.paths = findPlace(d.paths.Root, "", true).paths
	d.socket = filepath.Join(dir, "s")
	d.startHIDI()

	d.opts = gui.Options{Paths: d.paths, Version: "test", Ports: func() ([]output.Port, error) { return []output.Port{{ID: "20:0", Name: "USB Synth"}}, nil },
		Drawn: func(texts []gui.Text) { d.texts.Store(&texts); d.frames.Add(1) }}
	if change != nil {
		change(&d.opts)
	}
	xdo := exec.Command("xdotool", "-")
	xdoIn, err := xdo.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	xdoOut, err := xdo.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	xdo.Stderr = os.Stderr
	if err := xdo.Start(); err != nil {
		t.Fatal(err)
	}
	d.xdo, d.xdoOut = xdoIn, bufio.NewReader(xdoOut)
	t.Cleanup(func() {
		if t.Failed() {
			t.Logf("the window shows:\n%s", d.shown())
		}
		xdoIn.Close()
		xdo.Wait()
		d.shut()
		d.stop()
	})
	d.openWindow()
	return d
}

// startHIDI starts HIDI, put together as cmdRun does.
func (d *desk) startHIDI() {
	d.t.Helper()
	t := d.t
	pl := findPlace(d.paths.Root, "", true)
	profiles, _, err := pl.load()
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	logs := logging.New(logging.Options{Output: io.Discard})
	router := output.NewRouter(func() ([]output.Port, error) { return []output.Port{{ID: "20:0", Name: "USB Synth"}}, nil }, output.MatchPorts(nil), nil)
	o, _, ok := parseRunOptions([]string{"--config", d.paths.Root}, io.Discard, true)
	if !ok {
		t.Fatal("no options")
	}
	var changes ipc.Notifier
	d.manager = instrument.NewManager(instrument.Options{
		Profiles: profiles, Logger: logs.Logger("instrument"), Changed: changes.Notify, StartInactive: true, Toggle: o.toggle,
		Grab: grabPolicy(true, true), Allow: allowed(pl.settings.Devices), Playing: playingOf(pl.settings),
		OpenEndpoint: func(name string) (output.Endpoint, error) {
			return router.Add(strings.TrimPrefix(name, instrument.EndpointPrefix), &d.synth), nil
		},
	})
	router.FollowRaw(d.manager.RawWishes, changes.Notify)
	hub := light.NewHub(light.Options{Changed: changes.Notify, Disabled: true})
	loadAll := func() []*config.Profile { all, _, _ := pl.loadAll(); return all }
	tried := &previews{profiles: loadAll(), load: loadAll, use: d.manager.SetProfiles}
	host := controlHost(d.manager, router, logs, &changes, &seenDevices{})
	live := newLiveSettings(o, pl.settings, d.manager, hub, new(atomic.Pointer[string]), router, logs.Logger("config"), func([]control.Code) {}, changes.Notify)
	host.Settings = live.text
	d.live = func() string {
		s, err := settings.Parse([]byte(live.text()))
		if err != nil {
			t.Errorf("the settings in use are wrong: %v", err)
		}
		return fmt.Sprintf("%+v", s)
	}
	host.TrySettings = func(text string) error {
		time.Sleep(time.Duration(d.slow.Load()))
		s, err := settings.Parse([]byte(text))
		if err == nil {
			live.try(s)
		}
		return err
	}
	host.Preview = func(file, text string) error {
		time.Sleep(time.Duration(d.slow.Load()))
		_, err := tried.set(file, text)
		return err
	}
	host.Unsaved = func() []ipc.UnsavedProfile {
		time.Sleep(time.Duration(d.slow.Load()))
		return tried.unsaved()
	}
	d.unsaved = tried.unsaved
	look := make(chan struct{}, 1)
	host.Reload = func() {
		select {
		case look <- struct{}{}:
		default:
		}
	}
	server, err := ipc.Listen(d.socket)
	if err != nil {
		t.Fatal(err)
	}
	var running sync.WaitGroup
	devices := make(chan input.Device)
	running.Go(func() { d.manager.Run(ctx, devices) })
	running.Go(func() { server.Serve(ctx, host) })
	running.Go(func() {
		config.Watch(ctx, d.paths.Profiles, time.Second, look, pl.loadAll, func(p []*config.Profile, _ []config.Problem) { tried.loaded(p) })
	})
	d.kbd = controlledDevice{stillDevice: stillDevice{control.DeviceInfo{Name: "Test Keyboard", Type: control.DeviceKeyboard, Location: "a",
		Hardware: control.HardwareID{Vendor: 1, Product: 1}}, make(chan control.Event, 64), new(sync.Once)}}
	for n := uint16(1); n < 120; n++ {
		d.kbd.has = append(d.kbd.has, control.Input{Code: control.Key(n)})
	}
	d.pad = controlledDevice{stillDevice: stillDevice{control.DeviceInfo{Name: "Test Pad", Type: control.DeviceGamepad, Location: "b",
		Hardware: control.HardwareID{Vendor: 1, Product: 2}}, make(chan control.Event, 64), new(sync.Once)}}
	for _, name := range []string{"BTN_SOUTH", "BTN_EAST", "BTN_NORTH", "BTN_WEST", "BTN_TL", "BTN_TR", "BTN_SELECT", "BTN_START", "ABS_X", "ABS_Y", "ABS_RX", "ABS_RY", "ABS_Z", "ABS_RZ"} {
		code, err := control.ParseCode(name)
		if err != nil {
			t.Fatal(err)
		}
		d.pad.has = append(d.pad.has, control.Input{Code: code})
	}
	devices <- d.kbd
	devices <- d.pad
	d.stop = func() {
		cancel()
		running.Wait()
	}
}

// openWindow opens the window, which must not be open.
func (d *desk) openWindow() {
	d.t.Helper()
	t := d.t
	claim, err := ipc.ClaimWindow(context.Background(), d.socket, ipc.WindowRequest{})
	if err != nil {
		t.Fatal(err)
	}
	opts := d.opts
	opts.Claim = claim
	window, closeWindow := context.WithCancel(context.Background())
	done := make(chan struct{})
	d.texts.Store(nil)
	d.frames.Store(0)
	go func() {
		defer close(done)
		d.closed <- gui.Run(window, ipc.NewClient(d.socket), opts)
	}()
	d.shut = func() {
		closeWindow()
		<-done
		claim.Close()
		d.shut = func() {}
	}
	d.await("the window", func() bool { return d.frames.Load() > 0 })
	id, err := exec.Command("xdotool", "search", "--sync", "--onlyvisible", "--name", "^HIDI$").Output()
	if err != nil {
		t.Fatalf("finding the window: %v", err)
	}
	d.id = strings.TrimSpace(string(id))
	d.do("windowfocus %s", d.id)
}

// awaitClosed waits until the window, which was told to, has closed. HIDI
// has everything by then.
func (d *desk) awaitClosed() {
	d.t.Helper()
	select {
	case err := <-d.closed:
		if err != nil {
			d.t.Errorf("the window ended with %v", err)
		}
	case <-time.After(10 * time.Second):
		d.t.Fatal("the window does not close")
	}
	d.shut()
}

// do hands commands to xdotool and waits until they are carried out.
func (d *desk) do(format string, args ...any) {
	d.t.Helper()
	fmt.Fprintf(d.xdo, format+"\ngetmouselocation\n", args...)
	if _, err := d.xdoOut.ReadString('\n'); err != nil {
		d.t.Fatalf("xdotool: %v", err)
	}
}

// shown is what the window shows, a text a line.
func (d *desk) shown() string {
	var b strings.Builder
	if texts := d.texts.Load(); texts != nil {
		for _, x := range *texts {
			fmt.Fprintf(&b, "%4.0f %4.0f %q covered=%v\n", x.X, x.Y, x.Text, x.Covered)
		}
	}
	return b.String()
}

func (d *desk) await(what string, cond func() bool) {
	d.t.Helper()
	for deadline := time.Now().Add(8 * time.Second); !cond(); time.Sleep(10 * time.Millisecond) {
		if time.Now().After(deadline) {
			d.t.Fatalf("waited in vain for %s", what)
		}
		select {
		case err := <-d.closed:
			d.t.Fatalf("the window closed: %v", err)
		default:
		}
	}
}

// see returns the nth text of the window that is text, counted from 1, and
// that the pointer reaches.
func (d *desk) see(text string, nth int) (gui.Text, bool) {
	if texts := d.texts.Load(); texts != nil {
		for _, x := range *texts {
			if strings.TrimSpace(x.Text) == text && !x.Covered {
				if nth--; nth == 0 {
					return x, true
				}
			}
		}
	}
	return gui.Text{}, false
}

// awaitText waits until the window shows a text.
func (d *desk) awaitText(text string) {
	d.t.Helper()
	d.await(fmt.Sprintf("the text %q", text), func() bool { _, ok := d.see(text, 1); return ok })
}

// glance waits until the window has taken note of the pointer and the keys:
// what they do makes it draw a few frames. Where they do nothing none may
// come, and a moment has to do.
func (d *desk) glance(since int64) {
	for i := range 50 {
		time.Sleep(10 * time.Millisecond)
		if i >= 3 && d.frames.Load() >= since+3 {
			return
		}
	}
}

// act has xdotool do something, and the window take note of it.
func (d *desk) act(format string, args ...any) {
	d.t.Helper()
	since := d.frames.Load()
	d.do(format, args...)
	d.glance(since)
}

func (d *desk) clickAt(x, y float32) {
	d.t.Helper()
	d.act("mousemove --window %s %d %d", d.id, int(x), int(y))
	d.act("mousedown 1")
	d.act("mouseup 1")
	// Off to where nothing is: a page may be deaf while the pointer rests
	// on what lies over it.
	d.act("mousemove --window %s 480 4", d.id)
}

// click clicks on the middle of a text; nth as for see.
func (d *desk) click(text string, nth int) {
	d.t.Helper()
	d.await(fmt.Sprintf("%q, number %d, to click on", text, nth), func() bool { _, ok := d.see(text, nth); return ok })
	x, _ := d.see(text, nth)
	d.clickAt(x.X+x.Width/2, x.Y+x.Height/2)
}

// flip clicks on the switch to the left of a text.
func (d *desk) flip(text string) {
	d.t.Helper()
	d.awaitText(text)
	x, _ := d.see(text, 1)
	d.clickAt(x.X-30, x.Y+x.Height/2)
}

// scrollTo turns the wheel until the page shows a text: down, and then up.
func (d *desk) scrollTo(text string) {
	d.t.Helper()
	d.do("mousemove --window %s 480 400", d.id)
	for _, button := range []int{5, 4} {
		// Not moved by a few turns in a row, the page is at its end.
		for still := 0; still < 3; still++ {
			if _, ok := d.see(text, 1); ok {
				time.Sleep(500 * time.Millisecond) // until the page has come to rest
				return
			}
			before := d.shown()
			d.act("click --repeat 3 --delay 1 %d", button)
			if d.shown() != before {
				still = 0
			}
		}
	}
	d.t.Fatalf("the page does not show %q", text)
}

func (d *desk) press(key string) {
	d.t.Helper()
	d.act("keydown %s", key)
	d.act("keyup %s", key)
}

func (d *desk) keyboard() ipc.Instrument {
	for _, in := range snapshot(d.manager, nil).Instruments {
		if in.Name == "Test Keyboard" {
			return in
		}
	}
	return ipc.Instrument{}
}

func (d *desk) play(key uint16) {
	d.kbd.events <- control.Event{Code: control.Key(key), Value: 1, Time: time.Now()}
	d.kbd.events <- control.Event{Code: control.Key(key), Time: time.Now()}
}

// plays waits until the key Z plays a note.
func (d *desk) plays(when, note string) {
	d.t.Helper()
	d.await(note+" "+when, func() bool {
		d.synth.forget()
		d.play(keyZ)
		time.Sleep(20 * time.Millisecond)
		return d.synth.has("NoteOn ch=1 note=" + note + " ")
	})
}

const keyZ = 44 // C0 in the factory profile

// The main page turns HIDI on, and changes what an instrument plays.
func TestWindowMain(t *testing.T) {
	d := openDesk(t, nil)
	d.awaitText("Test Pad")
	d.flip("off")
	d.await("HIDI to be on", d.manager.Active)
	d.awaitText("on")
	d.play(keyZ)
	d.await("C0", func() bool { return d.synth.has("NoteOn ch=1 note=C0") && d.synth.has("NoteOff ch=1 note=C0") })

	// The buttons of the first card, in their order: octave, transpose,
	// channel, velocity, layout.
	d.click("+", 1)
	d.await("the octave", func() bool { return d.keyboard().Octave == 1 })
	d.awaitText("+1")
	d.click("+", 3)
	d.await("the channel", func() bool { return d.keyboard().Channel == 2 })
	d.play(keyZ)
	d.await("C1 on the second channel", func() bool { return d.synth.has("NoteOn ch=2 note=C1") })
	d.click("+", 5)
	d.awaitText("Chromatic")
	if got := d.keyboard().Layout; got != "Chromatic" {
		t.Errorf("the layout is %q", got)
	}
	d.flip("on")
	d.await("HIDI to be off", func() bool { return !d.manager.Active() })
}

// Nothing of a card is cut off, and all its buttons can be clicked, however
// narrow the window is.
func TestWindowNarrow(t *testing.T) {
	d := openDesk(t, nil)
	d.flip("off")
	d.await("HIDI to be on", d.manager.Active)
	for _, wide := range []int{920, 840, 760, 680, 600} {
		d.act("windowsize %s %d 780", d.id, wide)
		d.place(wide, 780)
		d.await(fmt.Sprintf("the cards of a window %d wide", wide), func() bool {
			right := float32(0) // where "Edit profile" ends, and so the card's content
			if edit, ok := d.see("Edit profile", 1); ok {
				right = edit.X + edit.Width
			}
			rate, ok := d.see("0/s", 4) // after the two of the page, the last one of the card
			last, all := d.see("+", 5)
			return ok && all && right <= float32(wide) && rate.X+rate.Width <= right && last.X+last.Width <= right
		})
		before := d.keyboard().Layout
		d.click("+", 5)
		d.await("the next layout", func() bool { return d.keyboard().Layout != before })
		d.click("−", 5)
		d.await("the layout before", func() bool { return d.keyboard().Layout == before })
	}
}

// The settings are followed as they are changed, and written when they are
// saved.
func TestWindowSettings(t *testing.T) {
	var looked atomic.Int32
	d := openDesk(t, func(o *gui.Options) {
		o.ShowSettings = true
		o.CheckUpdate = func(context.Context) (update.Result, error) {
			looked.Add(1)
			return update.Result{Current: "v2.0.0", Newest: "v9.0.0", Newer: true}, nil
		}
		if err := (gui.State{Size: &gui.Size{W: 1100, H: 600}}).Save(o.Paths.Window()); err != nil {
			t.Error(err)
		}
	})
	d.place(1100, 600)
	saved := func() string {
		text, err := os.ReadFile(d.paths.Settings)
		if err != nil {
			t.Fatal(err)
		}
		s, err := settings.Parse(text)
		if err != nil {
			t.Fatalf("the window wrote settings that are wrong: %v", err)
		}
		return fmt.Sprintf("%+v", s)
	}
	before := saved()
	const name = "Reset controllers when turned off"
	d.flip(name)
	const unsaved = "Changes are active but not saved."
	d.awaitText(unsaved)
	followed := func() bool { return d.live() != before }
	d.await("HIDI to follow", followed)
	d.click("Revert", 1)
	d.await("HIDI to follow back", func() bool { return !followed() })
	d.flip(name)
	d.awaitText(unsaved)
	if now := saved(); now != before {
		t.Error("the settings were written before they were saved")
	}
	d.press("ctrl+s")
	d.await("the settings to be written", func() bool { return saved() != before })
	if saved() != d.live() {
		t.Error("what was saved is not what HIDI goes by")
	}

	// These are the window's own.
	d.scrollTo("Check for updates")
	if looked.Load() != 0 {
		t.Error("looked for updates without being asked to")
	}
	d.flip("Check for updates")
	d.awaitText("update available: v9.0.0")
	d.flip("Check for updates")
	d.await("no word of updates", func() bool { return !strings.Contains(d.shown(), "update available") })
	d.flip("Show control names")
	d.clickAt(1100-26, 26) // the gear
	d.click("input", 4)    // the second card's switch; the first of each is its rate
	d.awaitText("0 · BTN_SOUTH")
	d.clickAt(1100-26, 26)
	d.scrollTo("Show control names")
	d.flip("Show control names")
	noted := func() gui.Size { return *gui.LoadState(d.paths.Window()).Size }
	d.do("windowsize --sync %s 1080 620", d.id)
	d.await("the new size to be noted", func() bool { return noted() == gui.Size{W: 1080, H: 620} })
	d.flip("Remember window position and size")
	d.do("windowsize --sync %s 1100 610", d.id)
	d.place(1100, 610)
	time.Sleep(1200 * time.Millisecond) // it looks once a second
	d.act("mousemove --window %s 480 6", d.id)
	if got := noted(); got.W != 1080 {
		t.Errorf("%v was noted though it is not to be remembered", got)
	}

	// Larger, everything is further apart.
	d.scrollTo("150%")
	d.awaitText("off")
	small, _ := d.see("off", 1) // beside the switch at the top
	d.click("150%", 1)
	d.await("a larger interface", func() bool { x, ok := d.see("off", 1); return ok && x.Width > small.Width*1.3 })
}

// A report is made from the settings page. The button waits for it, and the
// page says where it is, or what went wrong.
func TestWindowReport(t *testing.T) {
	type answer struct {
		file string
		err  error
	}
	answers := make(chan answer)
	d := openDesk(t, func(o *gui.Options) {
		o.ShowSettings = true
		o.Report = func(context.Context) (string, error) { a := <-answers; return a.file, a.err }
	})
	t.Setenv("PATH", "") // no file manager
	d.scrollTo("Generate report")
	d.click("Generate report", 1)
	d.awaitText("Generating…")
	d.click("Generate report", 1) // does nothing meanwhile
	answers <- answer{err: errors.New("the disk is full")}
	d.awaitText("Failed: the disk is full")
	d.click("Generate report", 1)
	answers <- answer{file: "/tmp/report.txt"}
	d.awaitText("Saved at: /tmp/report.txt")
	select {
	case answers <- answer{}:
		t.Error("a click while a report was made asked for another one")
	case <-time.After(100 * time.Millisecond):
	}
}

// HIDI's window opened once more, as a program of its own, is the window
// that is open: it gets the keyboard back, and shows what was asked for.
func TestWindowOpenedAgain(t *testing.T) {
	d := openDesk(t, nil)
	focus := func() string {
		out, _ := exec.Command("xdotool", "getwindowfocus").Output()
		return strings.TrimSpace(string(out))
	}
	d.await("the keyboard", func() bool { return focus() == d.id })
	out, err := exec.Command("xdotool", "search", "--maxdepth", "0", ".*").Output()
	if err != nil {
		t.Fatal(err)
	}
	root := strings.TrimSpace(string(out))
	again := func(args ...string) {
		t.Helper()
		d.do("windowfocus %s", root)
		d.await("the keyboard to be elsewhere", func() bool { return focus() != d.id })
		out, err := hidi(t.Context(), append([]string{"gui", "--socket", d.socket, "--config", d.paths.Root}, args...)...).CombinedOutput()
		if err != nil || !strings.Contains(string(out), "already open") {
			t.Fatalf("the window opened again: %v\n%s", err, out)
		}
		d.await("the keyboard back", func() bool { return focus() == d.id })
	}
	again()
	again("--settings")
	d.awaitText("Reset controllers when turned off")
}

// place waits until the window has a size.
func (d *desk) place(w, h int) {
	d.t.Helper()
	d.await(fmt.Sprintf("a window of %d by %d", w, h), func() bool {
		out, err := exec.Command("xdotool", "getwindowgeometry", d.id).Output()
		return err == nil && strings.Contains(string(out), fmt.Sprintf("Geometry: %dx%d", w, h))
	})
}

// A profile is copied, a key is given another note, which is played at
// once, undone and done again, and saved.
func TestWindowEditor(t *testing.T) {
	d := openDesk(t, nil)
	d.flip("off")
	plays := d.plays
	plays("before", "C0")
	d.click("Edit profile", 1)
	d.click("Customise Default", 1)
	file := filepath.Join(d.paths.User, "keyboard.toml")
	d.await("the copy", func() bool { _, err := os.Stat(file); return err == nil })
	copied, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	d.click("Z", 1)
	d.awaitText("KEY_Z")
	d.scrollTo("fixed")
	d.click("fixed", 1)
	d.scrollTo("Plays on a fixed MIDI channel.")
	d.scrollTo("Z")
	key, _ := d.see("Z", 1)
	d.act("mousemove --window %s %d %d", d.id, int(key.X)+4, int(key.Y)+8)
	d.awaitText("Fixed MIDI channel: 1")
	d.press("ctrl+z")
	d.await("the mark to go", func() bool {
		_, there := d.see("Fixed MIDI channel: 1", 1)
		return !there
	})
	d.scrollTo("+12")
	d.click("+12", 1)
	plays("after the change", "C1")
	d.press("ctrl+z")
	plays("undone", "C0")
	d.click("Redo", 1)
	plays("done again", "C1")
	if now, err := os.ReadFile(file); err != nil || !bytes.Equal(now, copied) {
		t.Errorf("the profile was written before it was saved (%v)", err)
	}
	d.press("ctrl+s")
	d.await("the profile to be written", func() bool { now, _ := os.ReadFile(file); return !bytes.Equal(now, copied) })
	d.profilesAreFine()
	d.click("← Back", 1)
	d.awaitText("Test Pad")
	plays("saved", "C1")
}

// profilesAreFine checks that the files can be read again.
func (d *desk) profilesAreFine() {
	d.t.Helper()
	pl := findPlace(d.paths.Root, "", false)
	for _, problem := range pl.problems {
		d.t.Error(problem)
	}
	_, problems, err := pl.load()
	if err != nil {
		d.t.Error(err)
	}
	for _, p := range problems {
		text, _ := os.ReadFile(p.File)
		d.t.Errorf("%s: %v\n%s", p.File, p.Err, text)
	}
}

// Whatever is clicked, dragged, turned and typed, at random, while the
// devices play and the window changes its size: the window goes on, and
// what it writes can be read. HIDI_TEST_SECONDS says for how long.
func TestWindowRandom(t *testing.T) {
	d := openDesk(t, nil)
	// Nothing outside is to be opened: no file manager and no browser.
	t.Setenv("PATH", "")
	seed := time.Now().UnixNano()
	rng := rand.New(rand.NewSource(seed))
	t.Logf("seed %d", seed)
	wide, high := 1000, 800
	keys := []string{"Escape", "Return", "Tab", "BackSpace", "Delete", "ctrl+z", "ctrl+y", "ctrl+s", "ctrl+a", "ctrl+c", "ctrl+v", "Left", "Right", "Home", "End", "a", "7", "period", "minus", "space"}
	var last []string // what was done last, for the report
	defer func() {
		if t.Failed() {
			t.Logf("done last: %s", strings.Join(last[max(0, len(last)-25):], "; "))
		}
	}()
	steps := 0
	for end := time.Now().Add(testTime(5 * time.Second)); time.Now().Before(end); steps++ {
		var what string
		x, y := rng.Intn(wide), rng.Intn(high)
		// Mostly at a text: that is where something happens.
		if texts := d.texts.Load(); len(*texts) > 0 && rng.Intn(4) > 0 {
			at := (*texts)[rng.Intn(len(*texts))]
			x, y, what = int(at.X+at.Width/2), int(at.Y+at.Height/2), at.Text
			if rng.Intn(4) == 0 {
				x = max(0, int(at.X)-30) // a switch
			}
		}
		d.do("mousemove --window %s %d %d", d.id, x, y)
		time.Sleep(15 * time.Millisecond)
		switch n := rng.Intn(20); {
		case n < 11:
			d.do("mousedown 1")
			time.Sleep(20 * time.Millisecond)
			d.do("mouseup 1")
			last = append(last, fmt.Sprintf("click %d,%d %q", x, y, what))
		case n < 13:
			d.do("mousedown 1")
			d.do("mousemove_relative -- %d %d", rng.Intn(200)-100, rng.Intn(100)-50)
			time.Sleep(20 * time.Millisecond)
			d.do("mouseup 1")
			last = append(last, fmt.Sprintf("drag %d,%d %q", x, y, what))
		case n < 15:
			d.do("click --repeat %d --delay 1 %d", 1+rng.Intn(8), 4+rng.Intn(2))
			last = append(last, "wheel")
		case n < 18:
			key := keys[rng.Intn(len(keys))]
			d.do("keydown %s", key)
			time.Sleep(15 * time.Millisecond)
			d.do("keyup %s", key)
			last = append(last, "key "+key)
		case n < 19 && rng.Intn(4) == 0:
			wide, high = 500+rng.Intn(1000), 400+rng.Intn(550)
			d.do("windowsize %s %d %d", d.id, wide, high)
			last = append(last, fmt.Sprintf("size %dx%d", wide, high))
		default:
			d.play(uint16(1 + rng.Intn(110)))
			axis := d.pad.has[8+rng.Intn(6)].Code
			d.pad.events <- control.Event{Code: axis, Value: rng.Float64(), Time: time.Now()}
		}
		select {
		case err := <-d.closed:
			t.Fatalf("the window closed: %v", err)
		default:
		}
	}
	t.Logf("%d steps", steps)
	if steps < 20 {
		t.Errorf("only %d steps: the window is stuck, or slow", steps)
	}
	// It still answers.
	frames := d.frames.Load()
	d.do("mousemove --window %s 100 100", d.id)
	d.await("another frame", func() bool { d.do("mousemove_relative 1 1"); return d.frames.Load() > frames+3 })
	d.profilesAreFine()
}

// testTime is how long a test goes on that has no end of its own: usual,
// or as many seconds as HIDI_TEST_SECONDS says.
func testTime(usual time.Duration) time.Duration {
	if n, err := strconv.Atoi(os.Getenv("HIDI_TEST_SECONDS")); err == nil {
		return time.Duration(n) * time.Second
	}
	return usual
}
