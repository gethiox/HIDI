package instrument

import (
	"strings"
	"testing"
	"time"

	"github.com/gethiox/HIDI/internal/config"
	"github.com/gethiox/HIDI/internal/control"
	"github.com/gethiox/HIDI/internal/engine"
)

// A key that swells a knob raises it with time, which the session moves on
// by itself while nothing else happens, and lets it back down when let go.
func TestKnobMovesWithTime(t *testing.T) {
	p, err := config.Parse([]byte(`
schema = 1
name = "Knobs"
match = { type = "keyboard" }
defaults = { axis_rate = 500 }

[knobs.expr]
cc = 11

[[layout]]
name = "L"
[layout.bindings]
KEY_A = { knob = "expr", swell = true }
`))
	if err != nil {
		t.Fatal(err)
	}
	r := newRigWith(t, Options{Playing: Playing{Pace: enginePace(100 * time.Millisecond)}}, p)
	kbd := newFakeDevice("Knob Keyboard", control.DeviceKeyboard)
	e := r.plug(kbd)
	keyA := control.Key(30)
	kbd.events <- control.Event{Code: keyA, Value: 1, Time: time.Now()}
	top := "ControlChange ch=1 controller=11 value=127"
	eventually(t, "the swell to reach the top", func() bool {
		sent, _ := e.state()
		return strings.HasSuffix(sent, top)
	})
	sent, _ := e.state()
	if n := strings.Count(sent, ";"); n < 3 {
		t.Errorf("the swell went up in %d steps: %s", n+1, sent)
	}
	kbd.events <- control.Event{Code: keyA, Value: 0, Time: time.Now()}
	eventually(t, "the swell to fall back", func() bool {
		sent, _ := e.state()
		return strings.HasSuffix(sent, "ControlChange ch=1 controller=11 value=0")
	})
}

func enginePace(swell time.Duration) engine.Pace { return engine.Pace{Swell: swell} }
