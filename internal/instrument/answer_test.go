package instrument

import (
	"sync/atomic"
	"testing"
	"time"

	"github.com/gethiox/HIDI/internal/control"
)

// answers reports whether the manager answers within a moment.
func answers(m *Manager) (within func(time.Duration) bool) {
	done := make(chan struct{})
	go func() { m.Answer(); close(done) }()
	return func(d time.Duration) bool {
		select {
		case <-done:
			return true
		case <-time.After(d):
			return false
		}
	}
}

// A manager answers unless it or an instrument that keeps its keyboard is
// stuck; an instrument whose keyboard types is not waited for.
func TestAnswer(t *testing.T) {
	var changes atomic.Int32
	r := newRigWith(t, Options{Grab: GrabKeyboards, Toggle: toggleKeys, Changed: func() { changes.Add(1) }})
	if !answers(r.manager)(time.Second) {
		t.Fatal("no answer without devices")
	}
	kbd := newFakeDevice("Test Keyboard", control.DeviceKeyboard)
	e := r.plug(kbd)
	eventually(t, "the keyboard to be taken", kbd.isGrabbed)
	if !answers(r.manager)(time.Second) {
		t.Fatal("no answer while playing")
	}
	eventually(t, "the instrument to be at rest", func() bool {
		before := changes.Load()
		time.Sleep(20 * time.Millisecond)
		return changes.Load() == before
	})
	if before := changes.Load(); !answers(r.manager)(time.Second) || changes.Load() != before {
		t.Error("asking changed something, which the window is told of")
	}

	// The instrument hangs in sending a note.
	e.mu.Lock()
	kbd.set(keyZ, 1)
	eventually(t, "the key to be taken", func() bool { return len(kbd.events) == 0 })
	time.Sleep(20 * time.Millisecond)
	stuck := answers(r.manager)
	if stuck(200 * time.Millisecond) {
		t.Error("an answer although the instrument is stuck")
	}
	e.mu.Unlock()
	if !stuck(time.Second) {
		t.Error("no answer once the instrument goes on")
	}

	// The manager's own lock is never given back.
	r.manager.mu.Lock()
	stuck = answers(r.manager)
	if stuck(200 * time.Millisecond) {
		t.Error("an answer although the manager is stuck")
	}
	r.manager.mu.Unlock()
	if !stuck(time.Second) {
		t.Error("no answer once the manager goes on")
	}

	r.manager.SetActive(false)
	eventually(t, "the keyboard to be given back", func() bool { return !kbd.isGrabbed() })
	e.mu.Lock()
	defer e.mu.Unlock()
	if !answers(r.manager)(time.Second) {
		t.Error("an instrument that keeps nothing is waited for")
	}
}
