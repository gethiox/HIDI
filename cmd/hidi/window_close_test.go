//go:build linux && (amd64 || arm64) && !cgo && !headless

package main

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/ebitengine/purego"
	"github.com/gethiox/HIDI/internal/ipc"
	"github.com/gethiox/HIDI/internal/ui/gui"
)

// The tests below close the window, or have it or HIDI end in worse ways,
// while something was changed and not saved. That is HIDI's to keep: it stays
// in use and is there when the window opens again.

const (
	resetSetting = "Reset controllers when turned off"
	unsavedMark  = "unsaved profile"
	changedFile  = "modified externally"
)

// openOwn has a window show the page of a profile of the user's, with the
// key Z chosen, and returns its file.
func openOwn(t *testing.T) (*desk, string) {
	d := openDesk(t, nil)
	d.flip("off")
	d.plays("before", "C0")
	d.click("Edit profile", 1)
	d.click("Customise Default", 1)
	file := filepath.Join(d.paths.User, "keyboard.toml")
	d.await("the copy", func() bool { _, err := os.Stat(file); return err == nil })
	d.chooseZ()
	return d, file
}

func (d *desk) chooseZ() {
	d.t.Helper()
	d.click("Z", 1)
	d.awaitText("KEY_Z")
	d.scrollTo("+12")
}

// close closes the window as its close button does, without waiting for what
// was done last, and waits until it is gone. The window manager sends the
// window a message then; there is none here.
func (d *desk) close() {
	d.t.Helper()
	lib, err := purego.Dlopen("libX11.so.6", purego.RTLD_NOW)
	if err != nil {
		d.t.Fatal(err)
	}
	var (
		open   func(name uintptr) uintptr
		shut   func(display uintptr) int32
		intern func(display uintptr, name string, only int32) uintptr
		send   func(display, window uintptr, propagate int32, mask uintptr, event *xMessage) int32
	)
	purego.RegisterLibFunc(&open, lib, "XOpenDisplay")
	purego.RegisterLibFunc(&shut, lib, "XCloseDisplay")
	purego.RegisterLibFunc(&intern, lib, "XInternAtom")
	purego.RegisterLibFunc(&send, lib, "XSendEvent")
	display := open(0)
	if display == 0 {
		d.t.Fatal("no display")
	}
	window, err := strconv.ParseUint(d.id, 10, 64)
	if err != nil {
		d.t.Fatal(err)
	}
	const clientMessage = 33
	m := &xMessage{kind: clientMessage, window: uintptr(window), format: 32, message: intern(display, "WM_PROTOCOLS", 0)}
	m.data[0] = intern(display, "WM_DELETE_WINDOW", 0)
	send(display, m.window, 0, 0, m)
	shut(display)
	d.awaitClosed()
}

// xMessage is an XClientMessageEvent, and as large as any XEvent.
type xMessage struct {
	kind    int32
	_       uintptr // the number of the request
	_       int32   // whether it was sent by a program
	_       uintptr // the display
	window  uintptr
	message uintptr
	format  int32
	data    [5]uintptr
	_       [12]uintptr
}

func (d *desk) shows(text string) bool { return strings.Contains(d.shown(), text) }

// resume opens the window again and the page of the profile that waits to be
// saved.
func (d *desk) resume() {
	d.t.Helper()
	d.openWindow()
	d.click(unsavedMark, 1)
	d.awaitText("← Back")
}

func (d *desk) waiting(when string, want int) {
	d.t.Helper()
	d.await(when, func() bool { return len(d.unsaved()) == want })
}

func readText(t *testing.T, file string) string {
	t.Helper()
	text, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	return string(text)
}

// A changed profile goes on playing when the window closes, and the next
// window can take it back, change it further and save it.
func TestWindowClosedWithUnsavedProfile(t *testing.T) {
	d, file := openOwn(t)
	copied := readText(t, file)
	d.click("+12", 1)
	d.plays("after the change", "C1")
	d.close()
	d.plays("with the window closed", "C1")
	d.waiting("the change to be kept", 1)
	if readText(t, file) != copied {
		t.Error("the profile was written though it was not saved")
	}

	d.resume()
	if d.shows(changedFile) {
		t.Error("the file is said to have changed")
	}
	d.plays("with the window open again", "C1")
	d.click("Revert", 1)
	d.plays("taken back", "C0")
	d.waiting("nothing to be kept", 0)
	d.close()
	d.plays("closed again", "C0")

	// Changed in one window, further in the next, and saved in a third.
	d.openWindow()
	if d.shows(unsavedMark) {
		t.Error("something waits to be saved though all was taken back")
	}
	d.click("Edit profile", 1)
	d.chooseZ()
	d.click("+12", 1)
	d.close()
	d.resume()
	d.chooseZ()
	d.click("+12", 1)
	d.close()
	d.plays("changed in two windows", "C2")
	d.resume()
	d.press("ctrl+s")
	d.waiting("HIDI to go by the file", 0)
	d.await("the mark to go", func() bool { return !d.shows(unsavedMark) })
	d.plays("saved", "C2")
	d.profilesAreFine()
	d.close()
	d.plays("closed after saving", "C2")
	d.openWindow()
	if d.shows(unsavedMark) {
		t.Error("something waits to be saved after saving")
	}
}

// HIDI takes its time: what was changed last before the window closes reaches
// it all the same, and not what was changed before that.
func TestWindowClosedRightAfterAChange(t *testing.T) {
	d, file := openOwn(t)
	d.slow.Store(int64(300 * time.Millisecond))
	d.click("+12", 1)
	d.click("+12", 1)
	d.click("+12", 1)
	d.close()
	d.slow.Store(0)
	d.plays("with the window closed", "C3")
	d.waiting("the change to be kept", 1)

	// The same with a window that is told to end, and settings.
	d.opts.ShowSettings = true
	d.openWindow()
	before := d.live()
	d.slow.Store(int64(300 * time.Millisecond))
	d.flip(resetSetting)
	d.shut()
	<-d.closed
	if d.live() == before {
		t.Error("the setting that was changed last did not reach HIDI")
	}

	// And saving: the file is written, and HIDI lets go of the change.
	d.slow.Store(0)
	d.opts.ShowSettings = false
	d.resume()
	d.slow.Store(int64(300 * time.Millisecond))
	d.press("ctrl+s")
	d.close()
	d.waiting("HIDI to go by the file", 0)
	d.slow.Store(0)
	d.plays("saved right before the window closed", "C3")
	if text := readText(t, file); !strings.Contains(text, "C3") {
		t.Errorf("the saved profile:\n%s", text)
	}
}

// Changed settings are in use, and shown as not saved, by the next window.
func TestWindowClosedWithUnsavedSettings(t *testing.T) {
	d := openDesk(t, func(o *gui.Options) { o.ShowSettings = true })
	saved, before := readText(t, d.paths.Settings), d.live()
	d.flip(resetSetting)
	d.await("HIDI to follow", func() bool { return d.live() != before })
	changed := d.live()
	d.close()
	if d.live() != changed {
		t.Error("the settings went back when the window closed")
	}
	d.openWindow()
	d.awaitText("Changes are active but not saved.")
	d.click("Revert", 1)
	d.await("HIDI to follow back", func() bool { return d.live() == before })
	d.flip(resetSetting)
	d.close()
	d.openWindow()
	d.awaitText("Changes are active but not saved.")
	d.press("ctrl+s")
	d.await("the settings to be written", func() bool { return readText(t, d.paths.Settings) != saved })
	if d.live() != changed {
		t.Error("what was saved is not what was changed")
	}
}

// The file is changed while no window is open: the change that was not saved
// stays in use, and the next window warns.
func TestWindowUnsavedProfileAndItsFile(t *testing.T) {
	d, file := openOwn(t)
	copied := readText(t, file)
	d.click("+12", 1)
	d.plays("after the change", "C1")
	d.close()
	write := func(text string) {
		t.Helper()
		if err := os.WriteFile(file, []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
		ipc.NewClient(d.socket).Reload(t.Context())
		time.Sleep(200 * time.Millisecond) // until HIDI has looked
	}
	other := strings.Replace(copied, "name = ", "# by another hand\nname = ", 1)
	write(other)
	d.plays("though the file changed", "C1")
	d.resume()
	d.await("the warning", func() bool { return d.shows(changedFile) })
	d.click("Revert", 1)
	d.plays("as the file is", "C0")
	if readText(t, file) != other {
		t.Error("taking back changed the file")
	}

	// A file with mistakes: saving mends it, and taking back leaves it.
	d.chooseZ()
	d.click("+12", 1)
	d.plays("changed again", "C1")
	d.close()
	write("no profile")
	d.plays("though the file is broken", "C1")
	d.resume()
	d.await("the warning", func() bool { return d.shows(changedFile) })
	d.press("ctrl+s")
	d.waiting("HIDI to go by the file", 0)
	d.profilesAreFine()
	d.plays("saved over the broken file", "C1")
	d.chooseZ()
	d.click("+12", 1)
	d.plays("changed once more", "C2")
	d.close()
	write("no profile")
	d.resume()
	d.click("Revert", 1)
	d.await("word of the broken file", func() bool { return d.shows("keyboard.toml cannot be edited here: the file is invalid") })
	d.waiting("HIDI to go by the file", 0)
	d.plays("as the factory profile is", "C0")
	if readText(t, file) != "no profile" {
		t.Error("taking back changed the broken file")
	}

	// Deleted: there is nothing to save any more.
	d.close()
	write(copied)
	d.openWindow()
	d.click("Edit profile", 1)
	d.chooseZ()
	d.click("+12", 1)
	d.plays("changed for the last time", "C1")
	d.close()
	if err := os.Remove(file); err != nil {
		t.Fatal(err)
	}
	d.waiting("the change to go with its file", 0)
	d.plays("without the file", "C0")
	d.openWindow()
	if d.shows(unsavedMark) {
		t.Error("a deleted profile waits to be saved")
	}
}

// HIDI ends and starts again. An open window hands over what was not saved;
// without one it is gone.
func TestWindowSurvivesHIDI(t *testing.T) {
	d, _ := openOwn(t)
	before := d.live()
	d.click("+12", 1)
	d.clickAt(920-26, 26) // the gear
	d.flip(resetSetting)
	d.await("HIDI to follow", func() bool { return d.live() != before })
	changed := d.live()

	restart := func() {
		d.stop()
		d.startHIDI()
		d.manager.SetActive(true)
	}
	restart()
	d.plays("in the new HIDI", "C1")
	d.await("the new HIDI to have the settings", func() bool { return d.live() == changed })

	// Changed while no HIDI runs.
	d.stop()
	d.await("the window to notice", func() bool { return d.shows("not running") })
	d.flip(resetSetting)
	d.clickAt(920-26, 26)
	d.chooseZ()
	d.click("+12", 1)
	d.startHIDI()
	d.manager.SetActive(true)
	d.plays("changed while no HIDI ran", "C2")
	d.await("the new HIDI to have the saved settings", func() bool { return d.live() == before })

	// With the window closed, nobody is there to hand anything over.
	d.close()
	restart()
	d.plays("after both ended", "C0")
	d.openWindow()
	if d.shows(unsavedMark) {
		t.Error("something waits to be saved though HIDI has ended")
	}
}

// A HIDI that is slow to answer, or not there when the window opens: what it
// keeps is shown once it tells.
func TestWindowWaitsForUnsaved(t *testing.T) {
	d, _ := openOwn(t)
	d.click("+12", 1)
	d.plays("after the change", "C1")
	d.close()
	d.slow.Store(int64(time.Second))
	d.openWindow()
	d.awaitText(unsavedMark)
	d.slow.Store(0)
	d.click(unsavedMark, 1)
	d.chooseZ()
	d.click("+12", 1)
	d.plays("changed further", "C2")
	d.close()

	d.stop()
	d.openWindow()
	d.await("the window to notice", func() bool { return d.shows("not running") })
	d.startHIDI()
	d.manager.SetActive(true)
	d.click("Edit profile", 1)
	d.chooseZ()
	d.click("+12", 1)
	d.plays("changed in a window that was there first", "C1")
}

// A window in a program of its own is ended in every way a program can be: what
// was changed until then is kept.
func TestWindowKilled(t *testing.T) {
	d := openDesk(t, func(o *gui.Options) {
		if err := (gui.State{Size: &gui.Size{W: 1100, H: 860}}).Save(o.Paths.Window()); err != nil {
			t.Error(err)
		}
		own, _, err := gui.Customise(filepath.Join(o.Paths.Factory, "keyboard.toml"), o.Paths.User)
		if err != nil {
			t.Fatal(err)
		}
		o.EditProfile = own
	})
	d.manager.SetActive(true)
	// Where to click is seen here; of the other program only a picture is.
	d.click("Z", 1)
	d.awaitText("+12")
	key, _ := d.see("Z", 1)
	up, _ := d.see("+12", 1)
	d.close()
	click := func(at gui.Text) {
		d.do("mousemove --window %s %d %d", d.id, int(at.X)+4, int(at.Y)+8)
		time.Sleep(50 * time.Millisecond)
		d.do("mousedown 1")
		time.Sleep(50 * time.Millisecond) // held for long, a button repeats
		d.do("mouseup 1")
		time.Sleep(100 * time.Millisecond)
	}
	for i, how := range []syscall.Signal{syscall.SIGTERM, syscall.SIGHUP, syscall.SIGINT, syscall.SIGKILL} {
		program := hidi(t.Context(), "gui", "--socket", d.socket, "--config", d.paths.Root, "--edit", d.opts.EditProfile)
		program.Stderr = os.Stderr
		if err := program.Start(); err != nil {
			t.Fatal(err)
		}
		id, err := exec.Command("xdotool", "search", "--sync", "--onlyvisible", "--name", "^HIDI$").Output()
		if err != nil {
			t.Fatal(err)
		}
		d.id = strings.TrimSpace(string(id))
		d.do("windowfocus %s", d.id)
		time.Sleep(700 * time.Millisecond) // until it has drawn its page
		click(key)
		d.slow.Store(int64(200 * time.Millisecond))
		if how == syscall.SIGKILL {
			d.slow.Store(0) // no time for a last word
		}
		click(up)
		program.Process.Signal(how)
		program.Wait()
		d.slow.Store(0)
		d.plays("after "+how.String(), fmt.Sprintf("C%d", i+1))
	}
	d.opts.EditProfile = ""
	d.resume()
	d.click("Revert", 1)
	d.plays("taken back", "C0")
}
