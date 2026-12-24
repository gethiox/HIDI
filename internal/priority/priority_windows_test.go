package priority

import (
	"testing"

	"golang.org/x/sys/windows"
)

func TestRaise(t *testing.T) {
	if how := Raise(t.Context()); how == "" {
		t.Fatal("not raised")
	}
	if class, err := windows.GetPriorityClass(windows.CurrentProcess()); err != nil || class != windows.HIGH_PRIORITY_CLASS {
		t.Errorf("the priority class is %#x (%v)", class, err)
	}
}
