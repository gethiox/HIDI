package away

import (
	"fmt"
	"log/slog"
	"slices"
	"testing"
)

func TestTracker(t *testing.T) {
	var got []string
	tr := &tracker{log: slog.New(slog.DiscardHandler), h: Handler{
		Away:   func(why Reason) { got = append(got, "away: "+why.String()) },
		Back:   func(had Reasons) { got = append(got, fmt.Sprintf("back from %b", had)) },
		Missed: func() { got = append(got, "missed") },
		Quiet:  func() { got = append(got, "quiet") },
	}}
	tr.set(Locked, false) // nothing new
	tr.set(Locked, true)
	tr.set(Asleep, true)  // already away
	tr.set(Asleep, false) // still locked
	tr.set(Locked, false)
	tr.set(Asleep, true) // asleep alone
	tr.set(Asleep, true) // told again: quiet only
	tr.set(Asleep, false)
	tr.set(Elsewhere, true)
	tr.set(Elsewhere, true)
	tr.set(Elsewhere, false)
	tr.set(Secure, true)
	tr.set(Secure, false)
	want := []string{
		"away: " + Locked.String(), "missed", "missed", "quiet", "missed", "missed", "back from 101",
		"away: " + Asleep.String(), "missed", "quiet", "quiet", "missed", "back from 100",
		"away: " + Elsewhere.String(), "missed", "missed", "back from 10",
		"away: " + Secure.String(), "missed", "missed", "back from 1000",
	}
	if !slices.Equal(got, want) {
		t.Errorf("got %q\nwant %q", got, want)
	}
}

func TestReasons(t *testing.T) {
	rs := Reasons(1<<Secure | 1<<Locked)
	if !rs.Has(Secure) || !rs.Has(Locked) || rs.Has(Asleep) || rs.Only(Secure) {
		t.Errorf("%b", rs)
	}
	if !Reasons(1 << Secure).Only(Secure) {
		t.Error("Only")
	}
}

// A change that came and went before it was looked at still tells that
// input may have been missed.
func TestSetOrMissed(t *testing.T) {
	var got []string
	tr := &tracker{log: slog.New(slog.DiscardHandler), h: Handler{
		Away:   func(why Reason) { got = append(got, "away") },
		Back:   func(Reasons) { got = append(got, "back") },
		Missed: func() { got = append(got, "missed") },
	}}
	tr.setOrMissed(Secure, false)
	tr.setOrMissed(Secure, true)
	tr.setOrMissed(Secure, true)
	tr.setOrMissed(Secure, false)
	if want := []string{"missed", "away", "missed", "missed", "missed", "back"}; !slices.Equal(got, want) {
		t.Errorf("got %q, want %q", got, want)
	}
}
