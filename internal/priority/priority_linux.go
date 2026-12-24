package priority

import (
	"context"
	"os"
	"strconv"
	"time"

	"golang.org/x/sys/unix"
)

const (
	// realtime is low among the real-time priorities: sound servers and
	// the kernel's own threads come first, HIDI before all the rest.
	realtime = 5
	// nice is the level sound servers use where they get nothing better.
	nice = -11
)

// raise raises every thread, and looks for new ones from time to time: a
// new thread starts as an ordinary one, and with it whatever HIDI starts.
func raise(ctx context.Context) string {
	how, set := "", func(int) error { return nil }
	for _, way := range []struct {
		how string
		set func(tid int) error
	}{
		{"real-time", func(tid int) error {
			return unix.SchedSetAttr(tid, &unix.SchedAttr{Policy: unix.SCHED_RR, Priority: realtime, Flags: unix.SCHED_FLAG_RESET_ON_FORK}, 0)
		}},
		{"nice " + strconv.Itoa(nice), func(tid int) error {
			return unix.SchedSetAttr(tid, &unix.SchedAttr{Policy: unix.SCHED_NORMAL, Nice: nice, Flags: unix.SCHED_FLAG_RESET_ON_FORK}, 0)
		}},
	} {
		if way.set(0) == nil {
			how, set = way.how, way.set
			break
		}
	}
	if how == "" {
		return ""
	}
	raised := map[int]bool{}
	look := func() {
		tasks, err := os.ReadDir("/proc/self/task")
		if err != nil {
			return
		}
		now := make(map[int]bool, len(tasks))
		for _, task := range tasks {
			if tid, err := strconv.Atoi(task.Name()); err == nil {
				now[tid] = raised[tid] || set(tid) == nil
			}
		}
		raised = now
	}
	look()
	go func() {
		for wait := 100 * time.Millisecond; ; wait = min(2*wait, 5*time.Second) {
			select {
			case <-ctx.Done():
				return
			case <-time.After(wait):
				look()
			}
		}
	}()
	return how
}
