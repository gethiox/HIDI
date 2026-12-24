// Package away notices when the user is away from the session HIDI runs
// in: its screen is locked, another session has the screen, or the system
// goes to sleep. HIDI is then off for the time being, so that nothing
// plays from a lock screen and the keyboards are the system's, and it is
// as before when the user is back.
//
// Only what the system itself offers for this is used. On Windows that is
// the session notifications of the terminal services, the power
// broadcasts, and the event that another desktop has the input, which
// tells of the screens of Ctrl+Alt+Del and of the User Account Control.
// On Linux it is systemd-logind (or elogind), over D-Bus: the session's
// LockedHint, which the desktop's screen locker sets where it does, the
// session's Active, which is false while another session has the seat,
// and PrepareForSleep, before which HIDI holds the sleep back until it is
// quiet. Neither X11 nor Wayland tells an ordinary program
// that the screen is locked. Where none of this is to be had, HIDI does
// not notice, and is as it always was.
//
// Whenever any of this changes, input may have gone past HIDI: Windows
// tells no program of the keys typed on the lock screen, the releases of
// keys pressed before it included, and keys may change while the system
// sleeps. The handler is then told to set right what the devices hold.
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
	// Secure: another desktop has the input, one no program of the
	// session can read: the lock screen, the screen of Ctrl+Alt+Del or
	// a prompt of the User Account Control. Windows alone tells of it.
	Secure
	reasons
)

// Reasons is a set of reasons.
type Reasons uint8

// Has reports whether r is among the reasons.
func (rs Reasons) Has(r Reason) bool { return rs&(1<<r) != 0 }

// Only reports whether r is the only reason.
func (rs Reasons) Only(r Reason) bool { return rs == 1<<r }

func (r Reason) String() string {
	switch r {
	case Locked:
		return "screen locked"
	case Elsewhere:
		return "another user session is active"
	case Asleep:
		return "system going to sleep"
	case Secure:
		return "secure desktop active"
	}
	return "away"
}

// Handler is told when the user is away and back.
type Handler struct {
	// Away is called when the user is away for a first reason, Back once
	// no reason holds any more, with every reason that held in between.
	Away func(why Reason)
	Back func(had Reasons)
	// Missed is called whenever a reason begins or ends, after Away and
	// before Back: input may have gone past HIDI, and what the devices
	// report as held is to be set right.
	Missed func()
	// Quiet is called after Away when the system is about to sleep. It
	// returns once HIDI is quiet and its lights are set, or soon anyway:
	// the system waits for it, a few seconds at the most.
	Quiet func()
	// Ending is called when the session ends: its user signs out, or the
	// system shuts down or restarts. The program is ended once it
	// returns, or after a few seconds, so it returns when HIDI has
	// stopped. Windows alone tells of it: elsewhere a program is asked to
	// stop by a signal.
	Ending func()
}

// tracker keeps the reasons that hold and tells the handler when being
// away begins and ends. It belongs to one goroutine.
type tracker struct {
	h   Handler
	log *slog.Logger
	on  [reasons]bool
	had Reasons // what held since being away began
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
	now := t.away()
	if now && !was {
		t.had = 0
		t.log.Info("HIDI suspended: session inactive", "reason", r.String())
		if t.h.Away != nil {
			t.h.Away(r)
		}
	}
	if on {
		t.had |= 1 << r
	}
	if t.h.Missed != nil {
		t.h.Missed()
	}
	if !now && was {
		t.log.Info("session active again")
		if t.h.Back != nil {
			t.h.Back(t.had)
		}
	}
	if on && r == Asleep && t.h.Quiet != nil {
		t.h.Quiet()
	}
}

// setOrMissed is set, and where the reason holds as it did, tells the
// handler that input may have been missed all the same: it was told of a
// change that came and went.
func (t *tracker) setOrMissed(r Reason, on bool) {
	if t.on[r] == on {
		if t.h.Missed != nil {
			t.h.Missed()
		}
		return
	}
	t.set(r, on)
}

// Watch tells h when the user is away and back, until ctx ends. It
// returns at once with an error where the system offers no way to know,
// and HIDI goes on as it always did.
func Watch(ctx context.Context, log *slog.Logger, h Handler) error {
	return watch(ctx, &tracker{h: h, log: log})
}
