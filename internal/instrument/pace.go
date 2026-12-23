package instrument

import (
	"maps"
	"slices"
	"sync"
	"time"

	"github.com/gethiox/HIDI/internal/midi"
	"github.com/gethiox/HIDI/internal/output"
)

// A MIDI 1.0 connection carries 31250 bits a second, ten to a byte: about a
// thousand controller messages. One stick that reports a thousand positions
// a second fills it, and whatever is sent beyond it is late, or is dropped
// by the system without a look at what it is, the end of a note as well.
//
// So the signals that follow a position share what the connection carries.
// While there is room each goes out at once. While there is none each waits,
// once, and has its newest value sent when its turn comes. The next turn is
// that of the signal that had the fewest: all of them are passed on equally
// often, however often each reports and in whatever order, one that has less
// to say than its share gets all of it through, and the last position of
// each always arrives. Notes and everything else a press
// or a release causes never wait; they take their room before the signals.
const (
	// byteTime is how long a MIDI 1.0 connection takes for a byte.
	byteTime = 320 * time.Microsecond
	// updateTime is what the update of one signal is taken to need until
	// it is known what was sent.
	updateTime = 3 * byteTime
	// slack is how far the sending may be ahead of the connection. It lets
	// the few signals of one report out together, evens out how late a
	// timer fires, and is the longest a note waits for them in the buffer
	// of a hardware interface.
	slack = 5 * time.Millisecond
	// credit is how many turns a signal that had fewer than the others may
	// catch up on. One that was still can not save up more than that.
	credit = 2
	// forget is how long after a connection fell silent it no longer counts
	// which signal had how many turns.
	forget = time.Second
)

// signal is something of one instrument that has positions to pass on: one
// of its axes, or what moves with time, or the pointer, each of which can
// move several knobs, all of them at each turn.
type signal struct {
	kind signalKind
	axis axisKey
}

type signalKind uint8

const (
	signalAxis signalKind = iota
	signalTime
	signalPointer
)

// pacer shares out the time on the MIDI connections among the signals of
// all instruments. It is safe for concurrent use.
type pacer struct {
	mu sync.Mutex
	// lines are the connections something was sent on lately.
	lines map[*output.Line]*lineState
	// waiting are the signals waiting for their turn, on all connections,
	// in the order they asked.
	waiting []waiter
	timer   *time.Timer
	// at is when the timer fires, zero while it is not running.
	at time.Time
}

// lineState is how it stands with one connection.
type lineState struct {
	// done is when it will have carried what was sent on it.
	done time.Time
	// turns counts the turns each signal had, and level is what the signal
	// served last had: one that asks after a pause begins there, less the
	// credit, and not where it was, or it would have all the turns until
	// it had as many as the others.
	turns map[waiter]int
	level int
}

// had returns how many turns a signal counts as having had.
func (l *lineState) had(w waiter) int { return max(l.turns[w], l.level-credit) }

// waiter is a signal of an instrument.
type waiter struct {
	of     *paced
	signal signal
}

func newPacer() *pacer { return &pacer{lines: map[*output.Line]*lineState{}} }

// paced is the side of one instrument.
type paced struct {
	pacer *pacer
	// own is the instrument's connection while its endpoint names none.
	own *output.Line
	// ready holds a value while turns has something.
	ready chan struct{}

	// What follows is guarded by the pacer's lock. endpoint is where the
	// instrument sends to, turns are the signals whose turn has come, and
	// charged are those that have not finished theirs, with the connection
	// that room is kept on for them until it is known what they send.
	endpoint output.Shared
	turns    []signal
	charged  map[signal]*output.Line
}

// join adds an instrument.
func (p *pacer) join() *paced {
	return &paced{pacer: p, own: output.NewLine(), ready: make(chan struct{}, 1), charged: map[signal]*output.Line{}}
}

// line returns the connection the instrument sends on. The caller holds the
// pacer's lock.
func (i *paced) line() *output.Line {
	if i.endpoint != nil {
		if l := i.endpoint.Line(); l != nil {
			return l
		}
	}
	return i.own
}

// use says where the instrument sends to from now on; nil for nowhere.
func (i *paced) use(e output.Endpoint) {
	shared, _ := e.(output.Shared)
	i.pacer.mu.Lock()
	defer i.pacer.mu.Unlock()
	i.endpoint = shared
}

// ask asks for a signal's turn. It reports whether that is now: what the
// signal has is then to be sent, followed by [paced.finish]. Otherwise the
// signal is among those that [paced.take] returns once its turn has come,
// however often it is asked for until then.
func (i *paced) ask(s signal) bool {
	p := i.pacer
	p.mu.Lock()
	defer p.mu.Unlock()
	if _, has := i.charged[s]; has {
		return false // its turn has come, and is about to be taken
	}
	me, line := waiter{i, s}, i.line()
	alone := true
	for _, w := range p.waiting {
		if w == me {
			return false
		}
		alone = alone && w.of.line() != line
	}
	now := time.Now()
	if alone && p.room(line, now) <= 0 {
		p.turn(me, line, now)
		return true
	}
	p.waiting = append(p.waiting, me)
	p.serve(now)
	return false
}

// take returns the signals whose turn has come, in the order it did.
func (i *paced) take() []signal {
	i.pacer.mu.Lock()
	defer i.pacer.mu.Unlock()
	turns := i.turns
	i.turns = nil
	return turns
}

// finish ends the turn of a signal, once what it had is sent, if there was
// anything: the room kept for it is free again, and what was really sent
// was counted by [paced.sent].
func (i *paced) finish(s signal) {
	p := i.pacer
	p.mu.Lock()
	defer p.mu.Unlock()
	line, ok := i.charged[s]
	if !ok {
		return
	}
	delete(i.charged, s)
	p.free(line)
	p.serve(time.Now())
}

// free gives back the room kept for a signal.
func (p *pacer) free(line *output.Line) {
	if l := p.lines[line]; l != nil {
		l.done = l.done.Add(-updateTime)
	}
}

// sent counts messages that the instrument sent.
func (i *paced) sent(msgs []midi.Message) {
	bytes := 0
	var buf [3]byte
	for _, m := range msgs {
		bytes += len(m.AppendBytes(buf[:0]))
	}
	i.pacer.mu.Lock()
	defer i.pacer.mu.Unlock()
	i.pacer.charge(i.line(), time.Now(), time.Duration(bytes)*byteTime)
}

// leave gives up every turn the instrument has or waits for.
func (i *paced) leave() {
	p := i.pacer
	p.mu.Lock()
	defer p.mu.Unlock()
	p.waiting = slices.DeleteFunc(p.waiting, func(w waiter) bool { return w.of == i })
	i.turns = nil
	for _, line := range i.charged {
		p.free(line)
	}
	clear(i.charged)
	for _, l := range p.lines {
		maps.DeleteFunc(l.turns, func(w waiter, _ int) bool { return w.of == i })
	}
	p.serve(time.Now())
}

// room returns how long it takes until a connection has room for a signal,
// zero or less if it has.
func (p *pacer) room(line *output.Line, now time.Time) time.Duration {
	l := p.lines[line]
	if l == nil {
		return 0
	}
	return l.done.Sub(now) - slack
}

// charge counts something sent on a connection.
func (p *pacer) charge(line *output.Line, now time.Time, long time.Duration) *lineState {
	l := p.lines[line]
	if l == nil {
		l = &lineState{turns: map[waiter]int{}}
		p.lines[line] = l
	}
	if l.done.Before(now) {
		l.done = now
	}
	l.done = l.done.Add(long)
	return l
}

// turn gives a signal its turn on a connection, and keeps room for it.
func (p *pacer) turn(w waiter, line *output.Line, now time.Time) {
	l := p.charge(line, now, updateTime)
	had := l.had(w)
	l.level = max(l.level, had)
	l.turns[w] = had + 1
	w.of.charged[w.signal] = line
}

// serve gives their turn to the signals that had the fewest, as far as there
// is room, and has itself called again when there is room for the next.
func (p *pacer) serve(now time.Time) {
	for line, l := range p.lines {
		if now.Sub(l.done) > forget {
			delete(p.lines, line)
		}
	}
	var next time.Duration
	for {
		best, least := -1, 0
		next = 0
		for i, w := range p.waiting {
			line := w.of.line()
			if wait := p.room(line, now); wait > 0 {
				if next == 0 || wait < next {
					next = wait
				}
				continue
			}
			had := 0
			if l := p.lines[line]; l != nil {
				had = l.had(w)
			}
			// Of two that had as many, the one that waits longer.
			if best < 0 || had < least {
				best, least = i, had
			}
		}
		if best < 0 {
			break
		}
		w := p.waiting[best]
		p.waiting = slices.Delete(p.waiting, best, best+1)
		p.turn(w, w.of.line(), now)
		w.of.turns = append(w.of.turns, w.signal)
		select {
		case w.of.ready <- struct{}{}:
		default:
		}
	}
	if next == 0 {
		return
	}
	if at := now.Add(next); p.at.IsZero() || !p.at.After(now) || at.Before(p.at) {
		p.at = at
		if p.timer == nil {
			p.timer = time.AfterFunc(next, p.fire)
		} else {
			p.timer.Reset(next)
		}
	}
}

// fire is what the timer calls.
func (p *pacer) fire() {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.at = time.Time{}
	p.serve(time.Now())
}
