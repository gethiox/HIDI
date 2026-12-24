// Package priority has the system run HIDI before ordinary programs, so
// that a key sounds at once also while something else keeps every processor
// busy. HIDI has little to do for a key, and nothing at all between two.
//
// On Linux a program is put before the others only with permission: the
// real-time priority or the nice level its user may have, which is what
// distributions give to those who make music, often by the group audio or
// realtime. Without it HIDI runs as any other program. RealtimeKit, which
// gives out real-time priority on request, is not asked: it has few
// threads to give for all programs of a user, those of the sound server
// among them, and HIDI has to raise all of its own, since Go may run any
// part of it on any thread.
//
// On Windows a program may raise itself.
package priority

import "context"

// Raise puts HIDI before ordinary programs until ctx ends, as far as the
// system lets it, and says how: empty if not at all. Programs that HIDI
// starts are ordinary ones.
func Raise(ctx context.Context) string { return raise(ctx) }
