//go:build (linux || windows) && (amd64 || arm64) && !cgo && !headless

package gui

import rl "github.com/gen2brain/raylib-go/raylib"

// segment is one choice of a row of choices drawn as one object.
type segment struct {
	label string
	// on says that it is chosen; off that it cannot be chosen as things
	// are: it is faint, and deaf to the pointer.
	on, off bool
	// hint is the note shown while the pointer rests on it, if any, also
	// on one that is off.
	hint string
}

// choiceStyle is how a row of choices lights what is chosen: as a main
// choice, or as a detail of one beside it, in a quieter green.
type choiceStyle int

const (
	mainChoice choiceStyle = iota
	detailChoice
)

// segmentsWidth is how wide segments draws a row of these choices.
func (k *kit) segmentsWidth(labels ...string) float32 {
	var w float32
	for _, l := range labels {
		w += k.chipWidth(l)
	}
	return w
}

// segmentLabels gives the labels of a row of choices.
func segmentLabels(items []segment) []string {
	out := make([]string, len(items))
	for i, s := range items {
		out[i] = s.label
	}
	return out
}

// segments draws a row of choices as one object at x, y: a frame of the
// shape of a chip around all of them, a thin line between one and the
// next, and the chosen ones lit. One or several may be on: the caller
// says which, so the same row serves a choice of one and a choice of
// many. It reports the choice clicked, -1 for none, and where the row
// ends.
func (k *kit) segments(items []segment, style choiceStyle, x, y float32) (clicked int, end float32) {
	lit, ink := colAccent, colBar
	if style == detailChoice {
		lit, ink = colSubAccent, colText
	}
	clicked = -1
	whole := rl.NewRectangle(x, y, k.segmentsWidth(segmentLabels(items)...), chipH)
	const round = 0.4
	sx := x
	for i, s := range items {
		w := k.chipWidth(s.label)
		r := rl.NewRectangle(sx, y, w, chipH)
		over := !s.off && k.hovered(r)
		fill := rl.Color{}
		switch {
		case s.on && over:
			fill = col(Mix(lit, colText, 0.3))
		case s.on:
			fill = col(lit)
		case over:
			fill = col(colPanelEdge)
		}
		if fill.A != 0 {
			k.fillSegment(r, i == 0, i == len(items)-1, round, fill)
		}
		if over {
			k.setCursor(rl.MouseCursorPointingHand)
		}
		text := colFaint
		switch {
		case s.off:
			text = colOff
		case s.on:
			text = ink
		case over:
			text = colText
		}
		k.text(k.mono, s.label, sx+7, y+3, sizeMono, col(text))
		// Also over one that cannot be chosen: it may say why.
		k.hint(r, s.hint)
		if !s.off && k.clicked(r) {
			clicked = i
		}
		sx += w
	}
	// The lines between the choices, over the fills, and the frame.
	sx = x
	for i, s := range items[:max(len(items)-1, 0)] {
		sx += k.chipWidth(s.label)
		line := col(colPanelEdge)
		if s.on && items[i+1].on {
			line = col(colBackground)
		}
		rl.DrawRectangleRec(rl.NewRectangle(sx-k.hair()/2, y+1, k.hair(), chipH-2), line)
	}
	rl.DrawRectangleRoundedLinesEx(whole, round, 6, k.hair(), col(colPanelEdge))
	return clicked, x + whole.Width
}

// fillSegment fills one choice of a row: rounded on the outer side of the
// first and the last, square where it meets the next.
func (k *kit) fillSegment(r rl.Rectangle, first, last bool, round float32, c rl.Color) {
	switch {
	case first && last:
		rl.DrawRectangleRounded(r, round, 6, c)
	case first:
		rl.DrawRectangleRounded(r, round, 6, c)
		rl.DrawRectangleRec(rl.NewRectangle(r.X+r.Width/2, r.Y, r.Width/2, r.Height), c)
	case last:
		rl.DrawRectangleRounded(r, round, 6, c)
		rl.DrawRectangleRec(rl.NewRectangle(r.X, r.Y, r.Width/2, r.Height), c)
	default:
		rl.DrawRectangleRec(r, c)
	}
}
