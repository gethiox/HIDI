//go:build (linux || windows) && (amd64 || arm64) && !cgo && !headless

package gui

import (
	"fmt"
	"math"
	"strconv"

	rl "github.com/gen2brain/raylib-go/raylib"
)

// A control that plays on a fixed channel, whatever the instrument's is,
// has a mark over its upper right corner: a MIDI socket and the number of
// the channel, on orange. The dots in such corners mean something else,
// that something is not saved, and are round.

// The measures of a mark. It stands out over the corner by markOut, and
// over its neighbours.
const (
	markHeight = 15
	markWidth  = 15 // without a number
	markOut    = 5
	markSocket = 11
	markText   = sizeMono - 2
)

// channelMark is the mark of a control that is drawn in a frame.
type channelMark struct {
	of      rl.Rectangle // the key or the chip
	channel uint8
}

// mark notes that what is drawn in r gets a mark, if its role has a fixed
// channel. The marks are drawn after all controls, to lie over them.
func (e *editor) mark(role Role, r rl.Rectangle) {
	if role.Fixed() {
		e.marks = append(e.marks, channelMark{r, role.Channel})
	}
}

// drawMarks draws the marks. What they mean shows when the pointer rests
// on the control.
func (w *window) drawMarks(e *editor) {
	for _, m := range e.marks {
		w.drawMark(strconv.Itoa(int(m.channel)), m.of.X+m.of.Width+markOut, m.of.Y-markOut)
		if !e.pressing && !e.building {
			w.hint(m.of, fmt.Sprintf("Fixed MIDI channel: %d", m.channel))
		}
	}
}

// markNumber is how much wider a mark is for its number.
func (w *window) markNumber(number string) float32 {
	if number == "" {
		return 0
	}
	return width(w.mono, number, markText) + 2
}

// drawMark draws a mark with its upper right corner at right and top, and
// returns where. The number may be empty.
func (w *window) drawMark(number string, right, top float32) rl.Rectangle {
	wide := markWidth + w.markNumber(number)
	r := rl.NewRectangle(w.snap(right-wide), w.snap(top), wide, markHeight)
	// A dark edge sets it off against a key of any colour.
	rl.DrawRectangleRounded(r, 0.6, 6, col(colBar))
	rl.DrawRectangleRounded(rl.NewRectangle(r.X+1, r.Y+1, r.Width-2, r.Height-2), 0.6, 6, col(colFixed))
	px := w.px()
	size := int(math.Round(float64(markSocket * px)))
	tex := w.socket.of(size)
	at := rl.NewRectangle(w.snap(r.X+2), w.snap(r.Y+2), float32(size)/px, float32(size)/px)
	rl.DrawTexturePro(tex, rl.NewRectangle(0, 0, float32(size), float32(size)), at, rl.NewVector2(0, 0), 0, col(colBar))
	if number != "" {
		w.text(w.mono, number, at.X+at.Width+1, r.Y+2, markText, col(colBar))
	}
	return r
}

// markRoom is how much wider a chip is for a mark not to cover its text.
func (w *window) markRoom(role Role) float32 {
	if !role.Fixed() {
		return 0
	}
	return markWidth + w.markNumber(strconv.Itoa(int(role.Channel))) - markOut - 5
}

// socketPicture is the picture of a MIDI socket in the size it is drawn
// in: made smaller by the graphics card, its pins would run together.
type socketPicture struct {
	size int
	tex  rl.Texture2D
}

// of returns the picture so many pixels wide and high, white, to be drawn
// in any colour.
func (p *socketPicture) of(size int) rl.Texture2D {
	if p.size != size {
		p.free()
		alpha := SocketAlpha(size)
		p.tex = loadPicture(size, func(x, y int) rl.Color { return rl.NewColor(255, 255, 255, alpha[y*size+x]) })
		p.size = size
	}
	return p.tex
}

func (p *socketPicture) free() {
	if p.size != 0 {
		rl.UnloadTexture(p.tex)
		p.size = 0
	}
}
