// Package away notices when the user is away from the session HIDI runs
// in: its screen is locked, another session has the screen, or the system
// goes to sleep. HIDI is then off for the time being, so that nothing
// plays from a lock screen and the keyboards are the system's, and it is
// as before when the user is back.
//
// Only what the system itself offers for this is used. On Windows that is
// the session notifications of the terminal services and the power
// broadcasts. On Linux it is systemd-logind (or elogind), over D-Bus: the
// session's LockedHint, which the desktop's screen locker sets where it
// does, the session's Active, which is false while another session has
// the seat, and PrepareForSleep, before which HIDI holds the sleep back
// until it is quiet. Neither X11 nor Wayland tells an ordinary program
// that the screen is locked. Where none of this is to be had, HIDI does
// not notice, and is as it always was.
package away

import (
	"context"
	"log/slog"
)

// Reason is one way of being away. Several can hold at once: a locked
// session that goes to sleep.
type Reason int

const (
	// Locked: the session's screen is locked.
	Locked Reason = iota
	// Elsewhere: another session has the screen, or the session's
	// connection to it is gone.
	Elsewhere
	// Asleep: the system goes to sleep, or sleeps.
	Asleep
	reasons
)

func (r Reason) String() string {
	switch r {
	case Locked:
		return "the screen is locked"
	case Elsewhere:
		return "another session has the screen"
	case Asleep:
		return "the system goes to sleep"
	}
	return "away"
}

// Handler is told when the user is away and back.
type Handler struct {
	// Away is called when the user is away for a first reason, Back once
	// no reason holds any more.
	Away func(why Reason)
	Back func()
	// Quiet is called after Away when the system is about to sleep. It
	// returns once HIDI is quiet and its lights are set, or soon anyway:
	// the system waits for it, a few seconds at the most.
	Quiet func()
}

// tracker keeps the reasons that hold and tells the handler when being
// away begins and ends. It belongs to one goroutine.
type tracker struct {
	h   Handler
	log *slog.Logger
	on  [reasons]bool
}

// away reports whether any reason holds.
func (t *tracker) away() bool {
	for _, on := range t.on {
		if on {
			return true
		}
	}
	return false
}

// set says whether a reason holds now.
func (t *tracker) set(r Reason, on bool) {
	if t.on[r] == on {
		if on && r == Asleep && t.h.Quiet != nil {
			t.h.Quiet() // told again: it does no harm to be sure
		}
		return
	}
	was := t.away()
	t.on[r] = on
	switch now := t.away(); {
	case now && !was:
		t.log.Info("HIDI is off while the user is away", "reason", r.String())
		if t.h.Away != nil {
			t.h.Away(r)
		}
	case !now && was:
		t.log.Info("the user is back")
		if t.h.Back != nil {
			t.h.Back()
		}
	}
	if on && r == Asleep && t.h.Quiet != nil {
		t.h.Quiet()
	}
}

// Watch tells h when the user is away and back, until ctx ends. It
// returns at once with an error where the system offers no way to know,
// and HIDI goes on as it always did.
func Watch(ctx context.Context, log *slog.Logger, h Handler) error {
	return watch(ctx, &tracker{h: h, log: log})
}
