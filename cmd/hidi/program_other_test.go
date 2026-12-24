//go:build !windows

package main

import (
	"os/exec"
	"os/signal"
	"syscall"
	"testing"
)

func ownGroup(*exec.Cmd) {}

var waysToStop = map[string]func(*testing.T, *program){
	"interrupt":       sends(syscall.SIGINT),
	"terminate":       sends(syscall.SIGTERM),
	"terminal closed": sends(syscall.SIGHUP),
}

func sends(s syscall.Signal) func(*testing.T, *program) {
	return func(t *testing.T, p *program) {
		if signal.Ignored(s) {
			t.Skip("the tests run under nohup, and hidi with them")
		}
		if err := p.cmd.Process.Signal(s); err != nil {
			t.Fatal(err)
		}
	}
}

func (p *program) dump() { p.cmd.Process.Signal(syscall.SIGQUIT) }
