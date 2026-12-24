package main

import (
	"context"
	"os"
	"os/signal"
	"syscall"
	"time"
)

// stopWait is how long HIDI may take to stop once it was asked to. The
// slowest part, a MIDI service of Windows that does not answer, is given
// up after ten seconds.
const stopWait = 30 * time.Second

// untilAsked returns a context that ends when the program is asked to
// stop. The first interrupt asks HIDI to stop cleanly; from then on the
// system's own handling is back, so that a second one ends a HIDI that does
// not manage to.
//
// HIDI itself (app) also stops cleanly when its terminal is closed, or
// when the program its output goes to has ended: by themselves both would
// end HIDI on the spot, with notes sounding. They may come several times,
// from the shell and from the system, and never cut the stopping short.
// Nobody may be there any more to end a HIDI that hangs, with keyboards
// that do not type, so it ends itself after stopWait and leaves a report.
func untilAsked(app bool) context.Context {
	ctx, cancel := context.WithCancel(context.Background())
	asked, gone := make(chan os.Signal, 1), make(chan os.Signal, 1)
	signal.Notify(asked, os.Interrupt, syscall.SIGTERM)
	if app {
		signal.Notify(gone, syscall.SIGPIPE)
		// nohup has HIDI ignore that the terminal closes.
		if !signal.Ignored(syscall.SIGHUP) {
			signal.Notify(gone, syscall.SIGHUP)
		}
	}
	go func() {
	wait:
		for {
			select {
			case <-asked:
				break wait
			case s := <-gone:
				// SIGPIPE comes for every connection whose other end is
				// gone, such as that of a window that was closed.
				if s != syscall.SIGPIPE || outputGone() {
					break wait
				}
			}
		}
		cancel()
		signal.Stop(asked)
		if app {
			time.Sleep(stopWait)
			panic("HIDI did not stop in time")
		}
	}()
	return ctx
}
