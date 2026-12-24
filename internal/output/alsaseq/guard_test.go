//go:build linux

package alsaseq

import (
	"fmt"
	"testing"

	"github.com/gethiox/HIDI/internal/midi"
)

// What is marked as sounding is what is still to be ended, also where one
// send ends a note and starts it again.
func TestSounding(t *testing.T) {
	on := func(n midi.Note) midi.Message { return midi.NoteOn(2, n, midi.From7(100)) }
	off := func(n midi.Note) midi.Message { return midi.NoteOff(2, n, 0) }
	cc := func(c, v uint8) midi.Message { return midi.ControlChange(2, c, midi.From7(v)) }
	bend := func(v uint16) midi.Message { return midi.PitchBend(2, midi.From14(v)) }
	for _, tt := range []struct {
		name string
		sent [][]midi.Message
		want []midi.Message
	}{
		{"nothing", nil, nil},
		{"a held note", [][]midi.Message{{on(60)}}, []midi.Message{off(60)}},
		{"a note that ended", [][]midi.Message{{on(60)}, {off(60)}}, nil},
		{"a note played again at once", [][]midi.Message{{on(60)}, {off(60), on(60)}}, []midi.Message{off(60)}},
		{"a note that began and ended at once", [][]midi.Message{{on(60), off(60)}}, nil},
		{"the pedals and the pitch bend", [][]midi.Message{{cc(64, 127), cc(66, 1), cc(1, 90), bend(9000)}}, []midi.Message{cc(64, 0), cc(66, 0), bend(8192)}},
		{"all back", [][]midi.Message{{cc(64, 127), bend(0)}, {cc(64, 0), bend(8192)}}, nil},
	} {
		s := &sounding{mem: make([]byte, soundingSize)}
		for _, msgs := range tt.sent {
			s.before(msgs)
			for _, m := range msgs {
				if m.Kind == midi.KindNoteOn && len(ends(s.mem)) == 0 {
					t.Errorf("%s: a note is sent before it is marked", tt.name)
				}
			}
			s.after(msgs)
		}
		if got := ends(s.mem); fmt.Sprint(got) != fmt.Sprint(tt.want) {
			t.Errorf("%s: %v, want %v", tt.name, got, tt.want)
		}
	}
}
