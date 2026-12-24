//go:build !windows

package main

import (
	"os"
	"os/exec"

	"golang.org/x/sys/unix"
)

// findConsole does nothing: only on Windows a program can be without
// somewhere to write.
func findConsole(args []string) []string { return args }

// leaveOwnConsole does nothing: only Windows opens a console window for a
// program started from the desktop.
func leaveOwnConsole() bool { return false }

// outputGone reports whether nobody reads what HIDI writes any more: the
// program at the other end of the pipe has ended.
func outputGone() bool {
	out := []unix.PollFd{{Fd: 1}, {Fd: 2}}
	n, err := unix.Poll(out, 0)
	return err == nil && n > 0 && (out[0].Revents|out[1].Revents)&(unix.POLLERR|unix.POLLHUP) != 0
}

// prepareWindow sets up the process of the window: when HIDI ends, it is
// asked to close the way a user would, so that it closes properly.
func prepareWindow(cmd *exec.Cmd) {
	cmd.Cancel = func() error { return cmd.Process.Signal(os.Interrupt) }
}
