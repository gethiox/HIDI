package instrument

import (
	"log/slog"
	"testing"

	"github.com/gethiox/HIDI/internal/engine"
)

// What one step changes of the status reaches it at once: a snapshot
// never holds the new channel with the controllers of the old.
func TestStageWritesAtOnce(t *testing.T) {
	changes := 0
	r := &runner{log: slog.New(slog.DiscardHandler), changed: func() { changes++ }}
	snap := func() Status {
		r.mu.Lock()
		defer r.mu.Unlock()
		return r.status
	}

	end := r.begin()
	inner := r.begin() // a step within a step ends with the outer one
	now := engine.State{Channel: 3}
	r.stage.state = &now
	r.flush()
	inner()
	sent := []engine.Sent{{Controller: 74, Channel: 3}}
	r.stage.controllers = &sent
	r.stage.roles, r.stage.keys = true, []engine.KeyRole{{}}
	r.flush()
	if s := snap(); s.State.Channel != 0 || s.Controllers != nil || s.Keys != nil || changes != 0 {
		t.Fatalf("written before the step ended: %+v, %d changes", s, changes)
	}
	if got := r.controllers(); len(got) != 1 {
		t.Errorf("the controllers to come: %v", got)
	}
	end()
	if s := snap(); s.State.Channel != 3 || len(s.Controllers) != 1 || len(s.Keys) != 1 || changes != 1 {
		t.Fatalf("after the step: %+v, %d changes", s, changes)
	}

	// Outside a step, a change is written as it comes.
	now.Channel = 5
	r.stage.state = &now
	r.flush()
	if snap().State.Channel != 5 || changes != 2 {
		t.Errorf("outside a step: %+v, %d changes", snap().State, changes)
	}
	// A new status drops what was gathered for the old.
	end = r.begin()
	r.stage.state = &engine.State{Channel: 9}
	r.setStatus(Status{}, false)
	end()
	if snap().State.Channel != 0 {
		t.Errorf("gathered for an old status: %+v", snap().State)
	}
}
