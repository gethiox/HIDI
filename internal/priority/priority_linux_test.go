package priority

import (
	"os/exec"
	"runtime"
	"testing"
	"time"

	"golang.org/x/sys/unix"
)

// Every thread is raised, those of later included, and no program HIDI
// starts.
func TestRaise(t *testing.T) {
	how := Raise(t.Context())
	if how == "" {
		t.Skip("no permission here to raise the priority")
	}
	t.Log("raised to ", how)
	raised := func(pid int) bool {
		a, err := unix.SchedGetAttr(pid, 0)
		if err != nil {
			t.Fatal(err)
		}
		return a.Policy == unix.SCHED_RR || a.Nice < 0
	}
	end := make(chan struct{})
	defer close(end)
	threads := make(chan int)
	for range 5 {
		go func() {
			runtime.LockOSThread()
			threads <- unix.Gettid()
			<-end
		}()
	}
	for range 5 {
		tid := <-threads
		for deadline := time.Now().Add(5 * time.Second); !raised(tid); time.Sleep(10 * time.Millisecond) {
			if time.Now().After(deadline) {
				t.Fatal("a new thread was not raised")
			}
		}
	}
	child := exec.Command("sleep", "10")
	if err := child.Start(); err != nil {
		t.Fatal(err)
	}
	defer child.Wait()
	defer child.Process.Kill()
	if raised(child.Process.Pid) {
		t.Error("a program that was started is raised as well")
	}
}
