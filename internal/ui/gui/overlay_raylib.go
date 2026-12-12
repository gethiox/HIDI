//go:build (linux || windows) && (amd64 || arm64) && !cgo && !headless

package gui

import (
	"time"

	rl "github.com/gen2brain/raylib-go/raylib"
)

// What lies over everything else in the window: a note about what the
// pointer rests on, and a question that has to be answered before the
// window does anything else. Both are asked for while the frame is drawn
// and drawn when it ends, on top.

// hintDelay is how long the pointer has to rest on something before the
// note about it shows, and wholeDelay before the whole of a text cut
// short shows.
const (
	hintDelay  = 600 * time.Millisecond
	wholeDelay = 300 * time.Millisecond
)

// hints is what the kit keeps for the notes.
type hints struct {
	// want is the note asked for in the frame being drawn, by what the
	// pointer is on; one with no text if it is on nothing that has one.
	want hintAsk
	// shown is the note the pointer has been resting on, and since when.
	shown hintAsk
	since time.Time
}

// hintAsk is a note about something drawn in r. A whole one is the whole
// of a text that was cut short in r: it is laid over it, in its font, size
// and colour.
type hintAsk struct {
	text  string
	r     rl.Rectangle
	whole bool
	font  rl.Font
	size  float32
	ink   rl.Color
}

// same reports whether two notes are one: the same words about the same
// place.
func (a hintAsk) same(b hintAsk) bool {
	return a.text == b.text && a.r == b.r && a.whole == b.whole
}

// hint says what the note about r is: it shows when the pointer has
// rested on r for a moment, beside r without covering any of it, and
// stays where it is until the pointer leaves r. A widget calls it
// wherever it draws itself; text may run to several lines.
func (k *kit) hint(r rl.Rectangle, text string) {
	if text != "" && k.hovered(r) {
		k.hints.want = hintAsk{text: text, r: r}
	}
}

// fitText draws a line of text at x, y, cut short with "…" where it is
// wider than room; the whole of a line cut short shows over it, in the
// same place, font and size, while the pointer rests on it.
func (k *kit) fitText(font rl.Font, s string, x, y, size, room float32, ink rl.Color) {
	shown := fit(font, s, size, room)
	k.text(font, shown, x, y, size, ink)
	if shown == s {
		return
	}
	r := rl.NewRectangle(x, y, width(font, shown, size), size+4)
	if k.hovered(r) {
		k.hints.want = hintAsk{text: s, r: r, whole: true, font: font, size: size, ink: ink}
	}
}

// drawHint draws the note the frame asked for, once the pointer has
// rested long enough.
func (k *kit) drawHint(now time.Time) {
	h := &k.hints
	want := h.want
	h.want = hintAsk{}
	if want.text == "" {
		h.shown = hintAsk{}
		return
	}
	delay := hintDelay
	if want.whole {
		delay = wholeDelay
	}
	// Another note, or a pointer on its way across: the waiting starts
	// anew. Once shown, the note stays put while the pointer is on its
	// object.
	moved := k.dragged()
	if !want.same(h.shown) || (now.Sub(h.since) < delay && (moved.X != 0 || moved.Y != 0)) {
		h.shown, h.since = want, now
	}
	if now.Sub(h.since) < delay {
		k.moving = true // frames go on until it shows
		return
	}
	if want.whole {
		k.drawWhole(want)
		return
	}
	// As much room around the letters on every side: above the tops of
	// the capitals of the first line, below where the last line stands,
	// and beside the lines.
	const pad, room, lineH, size = 8, 300, 18, sizeText - 1
	lines := Wrap(want.text, room, func(s string) float32 { return width(k.sans, s, size) })
	wide := float32(0)
	for _, line := range lines {
		wide = max(wide, width(k.sans, line, size))
	}
	capTop, baseline := inkLines(k.sans, size)
	wide, high := wide+2*pad, float32(len(lines)-1)*lineH+baseline-capTop+2*pad
	r := want.r
	x, y := Around(r.X, r.Y, r.Width, r.Height, wide, high, k.wide, k.high)
	box := rl.NewRectangle(x, y, wide, high)
	rl.DrawRectangleRounded(box, 0.25, 6, col(colBar))
	rl.DrawRectangleRoundedLinesEx(box, 0.25, 6, k.hair(), col(colFaint))
	for i, line := range lines {
		k.text(k.sans, line, x+pad, y+pad-capTop+float32(i)*lineH, size, col(colText))
	}
}

// inkLines returns where, below the top of a line of text drawn in font
// at size, the capitals begin and where the line stands: the top and the
// foot of an H.
func inkLines(font rl.Font, size float32) (capTop, baseline float32) {
	if font.BaseSize == 0 {
		return 0, size
	}
	scale := size / float32(font.BaseSize)
	g := rl.GetGlyphInfo(font, 'H')
	rec := rl.GetGlyphAtlasRec(font, 'H')
	return float32(g.OffsetY) * scale, (float32(g.OffsetY) + rec.Height) * scale
}

// drawWhole lays the whole of a text cut short over where it was cut: on
// the same line, in the same font, size and colour, on a ground of its
// own that goes on to the right, and onto more lines below where the
// window is too narrow for one.
func (k *kit) drawWhole(a hintAsk) {
	const padX, padY = 6, 3
	room := max(k.wide-a.r.X-padX-4, 80)
	lines := Wrap(a.text, room, func(s string) float32 { return width(a.font, s, a.size) })
	lineH := a.size + 4
	wide := float32(0)
	for _, line := range lines {
		wide = max(wide, width(a.font, line, a.size))
	}
	x, y := a.r.X, a.r.Y
	high := float32(len(lines)) * lineH
	if y+high+padY > k.high {
		y = max(k.high-high-padY, padY) // the last line stays in the window
	}
	box := rl.NewRectangle(x-padX, y-padY, wide+2*padX, high+2*padY)
	rl.DrawRectangleRounded(box, 6/box.Height, 6, col(colBar))
	rl.DrawRectangleRoundedLinesEx(box, 6/box.Height, 6, k.hair(), col(colPanelEdge))
	for i, line := range lines {
		k.text(a.font, line, x, y+float32(i)*lineH, a.size, a.ink)
	}
}

// question is something the window asks before it goes on.
type question struct {
	text string
	// yes is what the button says that does it, and do what it does.
	yes string
	do  func()
	// fresh says that the question was asked in the frame being drawn:
	// the click that asked it is not an answer.
	fresh bool
}

// confirm asks a question over everything else in the window. Until it is
// answered nothing else in the window takes the pointer. The button that
// says yes does do; "Cancel", a click beside the question, and Escape do
// nothing.
func (k *kit) confirm(text, yes string, do func()) {
	k.asking = &question{text: text, yes: yes, do: do, fresh: true}
}

// drawQuestion draws the question that waits for an answer, if any, and
// takes the answer.
func (k *kit) drawQuestion() {
	q := k.asking
	if q == nil {
		return
	}
	// The question itself takes the pointer, from the frame after it
	// was asked.
	k.deaf, k.blocked = q.fresh, false
	defer func() { k.deaf, k.blocked = false, k.asking != nil }()
	q.fresh = false

	all := rl.NewRectangle(0, 0, k.wide, k.high)
	rl.DrawRectangleRec(all, rl.NewColor(0, 0, 0, 150))
	const pad, lineH = 20, 20
	room := min(420, k.wide-2*pad-32)
	lines := Wrap(q.text, room, func(s string) float32 { return width(k.sans, s, sizeText) })
	wide, high := room+2*pad, float32(len(lines))*lineH+2*pad+40
	box := rl.NewRectangle((k.wide-wide)/2, (k.high-high)/2, wide, high)
	rl.DrawRectangleRounded(box, 0.08, 8, col(colPanel))
	rl.DrawRectangleRoundedLinesEx(box, 0.08, 8, k.hair(), col(colFaint))
	for i, line := range lines {
		k.text(k.sans, line, box.X+pad, box.Y+pad+float32(i)*lineH, sizeText, col(colText))
	}
	by := box.Y + box.Height - pad - 24
	cancelW := k.buttonWidth("Cancel")
	yesW := k.buttonWidth(q.yes)
	cancel, _ := k.button("Cancel", box.X+box.Width-pad-cancelW, by)
	yes, _ := k.button(q.yes, box.X+box.Width-pad-cancelW-8-yesW, by)
	switch {
	case yes:
		k.asking = nil
		q.do()
	case cancel, rl.IsKeyPressed(rl.KeyEscape), rl.IsMouseButtonPressed(rl.MouseButtonLeft) && k.hovered(all) && !k.hovered(box):
		k.asking = nil
	}
}
