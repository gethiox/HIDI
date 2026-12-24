package main

import (
	"context"
	"os"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/gethiox/HIDI/internal/crashlog"
)

// What does not answer for six checks in a row is frozen; what answers in
// the end, however slow it is each time, is not.
func TestWatchFrozen(t *testing.T) {
	for _, tt := range []struct {
		name  string
		takes time.Duration
		want  bool
	}{
		{"at once", 0, false},
		{"slowly", 11 * time.Second, false},
		{"never", 1000 * time.Hour, true},
	} {
		t.Run(tt.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				ctx, cancel := context.WithTimeout(t.Context(), time.Hour)
				defer cancel()
				start, frozen := time.Now(), time.Duration(0)
				watchFrozen(ctx, frozenCheck, func() { time.Sleep(tt.takes) }, func() { frozen = time.Since(start) })
				time.Sleep(tt.takes) // the last question ends too
				if (frozen > 0) != tt.want {
					t.Errorf("found frozen after %v", frozen)
				}
				if tt.want && frozen != frozenMisses*frozenCheck {
					t.Errorf("found frozen after %v, want %v", frozen, frozenMisses*frozenCheck)
				}
			})
		})
	}
}

// The report of a frozen HIDI has the stack of what is stuck.
func TestEndFrozen(t *testing.T) {
	const crashDir = "HIDI_TEST_FROZEN"
	if dir := os.Getenv(crashDir); dir != "" {
		if _, err := crashlog.Start(dir); err != nil {
			t.Fatal(err)
		}
		watchFrozen(context.Background(), time.Millisecond, stuckForever, endFrozen)
		return
	}
	dir := t.TempDir()
	cmd := hidi(t.Context(), "-test.run=^TestEndFrozen$")
	cmd.Env = append(os.Environ(), crashDir+"="+dir)
	if out, err := cmd.CombinedOutput(); err == nil {
		t.Fatalf("a frozen program went on:\n%s", out)
	}
	report, err := os.ReadFile(crashlog.Path(dir))
	if err != nil || !strings.Contains(string(report), "HIDI has frozen") || !strings.Contains(string(report), "stuckForever") {
		t.Errorf("the report: %v\n%s", err, report)
	}
}

func stuckForever() { time.Sleep(time.Hour) }
