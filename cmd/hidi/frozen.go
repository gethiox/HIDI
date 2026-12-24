package main

import (
	"context"
	"runtime/debug"
	"time"
)

// A HIDI that is asked every frozenCheck whether it still works, and did
// not answer frozenMisses times in a row, has frozen.
const (
	frozenCheck  = 2 * time.Second
	frozenMisses = 6
)

// watchFrozen ends HIDI when it has frozen: answer, which returns once
// every part has given a sign of life, does not return any more. A frozen
// HIDI would keep the keyboards that do not type, with nothing on them to
// turn it off. Ending gives them back, and leaves a report of where every
// part of HIDI stood.
//
// The time is counted in checks and not by the clock, so that a system that
// slept, a program that was stopped or a processor that is busy is no
// reason: this goroutine then stands still as well. It ends with ctx, when
// HIDI stops, which has a limit of its own (stopWait).
func watchFrozen(ctx context.Context, every time.Duration, answer, frozen func()) {
	tick := time.NewTicker(every)
	defer tick.Stop()
	for {
		answered := make(chan struct{})
		go func() {
			answer()
			close(answered)
		}()
		for missed := 0; ; missed++ {
			select {
			case <-ctx.Done():
				return
			case <-tick.C:
			}
			select {
			case <-answered:
			default:
				if missed+1 >= frozenMisses {
					frozen()
					return
				}
				continue
			}
			break
		}
	}
}

// endFrozen ends the program with the stacks of all goroutines in the crash
// report, not only that of the one that found HIDI frozen.
func endFrozen() {
	debug.SetTraceback("all")
	panic("HIDI has frozen")
}
