//go:build !headless && !cgo && (linux || windows) && (amd64 || arm64)

package gui

import (
	"context"
	"errors"
	"slices"
	"time"

	"github.com/gethiox/HIDI/internal/ipc"
	"github.com/gethiox/HIDI/internal/settings"
)

// What is changed in the window and not saved is HIDI's to keep, profiles and
// settings alike: it is in use there, and stays when the window closes. The
// window asks for it once, when it first finds HIDI, and hands over every
// change as it is made. If another HIDI takes the place of that one while the
// window is open, it gets what the window shows as not saved.

// requestTime is how long a request to HIDI may take.
const requestTime = 2 * time.Second

// request makes a request to HIDI. What it is about was done in the window
// already, so it goes on when the window is told to close. Without a HIDI it
// fails at once, and there is nobody it would matter to.
func (w *window) request(what func(context.Context)) {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(w.ctx), requestTime)
	defer cancel()
	what(ctx)
}

// finishRequests waits until HIDI has answered every request, or for a
// moment where it does not. No more can be made then.
func (w *window) finishRequests() {
	close(w.commands)
	done := make(chan struct{})
	go func() {
		w.profiles.wait()
		w.tried.wait()
		w.requests.Wait()
		close(done)
	}()
	select {
	case <-done:
	case <-time.After(requestTime + time.Second):
	}
}

// kept is what HIDI keeps that was not saved.
type kept struct {
	settings string // all of them, empty where HIDI has none
	profiles []ipc.UnsavedProfile
}

// askUnsaved asks HIDI for what was not saved. One that knows no such
// question, of an earlier version, has nothing.
func askUnsaved(ctx context.Context, hidi Controller) (kept, error) {
	var (
		k   kept
		err error
	)
	if k.settings, err = hidi.Settings(ctx); err != nil && !errors.Is(err, ipc.ErrRefused) {
		return kept{}, err
	}
	if k.profiles, err = hidi.Unsaved(ctx); err != nil && !errors.Is(err, ipc.ErrRefused) {
		return kept{}, err
	}
	return k, nil
}

// heldChanges is what the window knows of the changes HIDI keeps.
type heldChanges struct {
	known   bool // HIDI has told
	there   bool // HIDI was there when looked last
	answers chan kept
	asked   time.Time // when it was asked last
}

// takeUnsaved shows what HIDI keeps, but for what was changed in this window
// meanwhile.
func (w *window) takeUnsaved(k kept) {
	w.unsavedHeld.known = true
	if edit := &w.settings.edit; w.settings.exists && k.settings != "" && !edit.Dirty() {
		if s, err := settings.Parse([]byte(k.settings)); err == nil {
			edit.shown = clone(s)
		}
	}
	for _, u := range k.profiles {
		open := w.docs[u.File]
		if open != nil && (open.doc.Dirty() || open.doc.CanUndo() || open.doc.CanRedo()) {
			continue
		}
		doc, err := ResumeProfile(u)
		switch {
		case err != nil:
		case !doc.Dirty():
			w.profiles.put(u.File, "") // the file says the same in other words
		case open == nil:
			w.addDoc(doc)
		default:
			doc.ReadOnly = open.doc.ReadOnly
			open.doc = doc
			if !slices.Contains(doc.Layouts(), open.layout) {
				open.layout = doc.DefaultLayout()
			}
		}
	}
}

// followHIDI asks HIDI for what was not saved if that is not known yet, and
// gives one that was not there a moment ago what the window has: it may have
// been started anew.
func (w *window) followHIDI(there bool) {
	h := &w.unsavedHeld
	came := there && !h.there
	h.there = there
	select {
	case k := <-h.answers:
		if h.known {
			break
		}
		w.takeUnsaved(k)
		if w.settings.edit.Dirty() {
			w.useLocal()
		}
		came = there
	default:
	}
	if !there {
		return
	}
	if !h.known {
		if time.Since(h.asked) > requestTime {
			if h.answers == nil {
				h.answers = make(chan kept, 1)
			}
			h.asked = time.Now()
			w.requests.Go(func() {
				w.request(func(ctx context.Context) {
					k, err := askUnsaved(ctx, w.hidi)
					if err != nil {
						return
					}
					select {
					case h.answers <- k:
						w.model.Touch()
					default:
					}
				})
			})
		}
		return
	}
	if !came {
		return
	}
	for _, e := range w.docs {
		if e.doc.Dirty() {
			w.preview(e.doc)
		}
	}
	if w.settings.edit.Dirty() {
		w.useSettings()
	}
}
