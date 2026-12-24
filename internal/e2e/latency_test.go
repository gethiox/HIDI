//go:build linux

package e2e

import (
	"os"
	"os/exec"
	"runtime"
	"slices"
	"strconv"
	"testing"
	"time"
	"unsafe"

	"golang.org/x/sys/unix"
)

// TestLatency measures how long a key takes from the kernel to the program
// that listens, on a system that has nothing else to do and on one whose
// every processor is busy.
func TestLatency(t *testing.T) {
	r := start(t, "E2E Latency", nil)
	idle := r.latency(t, "idle")
	for range 2 * runtime.NumCPU() {
		busy := exec.Command("sh", "-c", "while :; do :; done")
		if err := busy.Start(); err != nil {
			t.Fatal(err)
		}
		defer func() {
			busy.Process.Kill()
			busy.Wait()
		}()
	}
	time.Sleep(200 * time.Millisecond)
	loaded := r.latency(t, "busy")
	// An emulated machine is slow, so this is only for what is badly wrong.
	if idle > 100*time.Millisecond || loaded > 100*time.Millisecond {
		t.Errorf("99 of 100 keys took %v at most, and %v on a busy system", idle, loaded)
	}
}

// latency plays notes and returns what 99 of 100 took at most.
func (r *running) latency(t *testing.T, how string) time.Duration {
	t.Helper()
	// The test itself is not to wait for a processor.
	defer realtime(t)()
	r.drain()
	took := make([]time.Duration, 0, 600)
	for range cap(took) / 2 {
		for _, down := range []bool{true, false} {
			time.Sleep(3 * time.Millisecond)
			start := time.Now()
			r.key(keyZ, down)
			select {
			case <-r.received:
			case <-time.After(5 * time.Second):
				t.Fatal("a key was lost")
			}
			took = append(took, time.Since(start))
		}
	}
	slices.Sort(took)
	at := func(share float64) time.Duration {
		return took[int(share*float64(len(took)-1))].Round(time.Microsecond)
	}
	t.Logf("%s: half of the keys took %v at most, 90 %% %v, 99 %% %v, all %v", how, at(0.5), at(0.9), at(0.99), at(1))
	return at(0.99)
}

// realtime puts this process before every ordinary one, until the returned
// func is called.
func realtime(t *testing.T) (end func()) {
	t.Helper()
	schedule := func(policy int, priority int32) {
		tasks, err := os.ReadDir("/proc/self/task")
		if err != nil {
			t.Fatal(err)
		}
		for _, task := range tasks {
			tid, _ := strconv.Atoi(task.Name())
			unix.Syscall(unix.SYS_SCHED_SETSCHEDULER, uintptr(tid), uintptr(policy), uintptr(unsafe.Pointer(&priority)))
		}
	}
	schedule(unix.SCHED_FIFO, 10)
	return func() { schedule(unix.SCHED_NORMAL, 0) }
}
