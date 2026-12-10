package away

import (
	"log/slog"
	"slices"
	"testing"
)

func TestTracker(t *testing.T) {
	var got []string
	tr := &tracker{log: slog.New(slog.DiscardHandler), h: Handler{
		Away:  func(why Reason) { got = append(got, "away: "+why.String()) },
		Back:  func() { got = append(got, "back") },
		Quiet: func() { got = append(got, "quiet") },
	}}
	tr.set(Locked, false) // nothing new
	tr.set(Locked, true)
	tr.set(Asleep, true)  // already away: quiet only
	tr.set(Asleep, false) // still locked
	tr.set(Locked, false)
	tr.set(Asleep, true) // asleep alone
	tr.set(Asleep, false)
	tr.set(Elsewhere, true)
	tr.set(Elsewhere, true)
	tr.set(Elsewhere, false)
	want := []string{
		"away: " + Locked.String(), "quiet", "back",
		"away: " + Asleep.String(), "quiet", "back",
		"away: " + Elsewhere.String(), "back",
	}
	if !slices.Equal(got, want) {
		t.Errorf("got %q\nwant %q", got, want)
	}
}
