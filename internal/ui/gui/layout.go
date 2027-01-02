package gui

import "strings"

// flow sets things of different widths one after the other from left to
// right, and begins a new line when the next one does not fit: the way
// words fill a paragraph.
type flow struct {
	left, right float32 // the edges of the lines
	gap, step   float32 // between two things, and from one line to the next
	x, y        float32 // where the next thing goes
	lines       int     // how many lines have something on them
}

// newFlow begins at left, y.
func newFlow(left, right, y, step, gap float32) *flow {
	return &flow{left: left, right: right, gap: gap, step: step, x: left, y: y}
}

// put returns where a thing that is wide goes, and moves on. The first
// thing of a line goes there however wide it is.
func (f *flow) put(wide float32) (x, y float32) {
	if f.x > f.left && f.x+wide > f.right {
		f.x, f.y = f.left, f.y+f.step
		f.lines++
	}
	if f.lines == 0 {
		f.lines = 1
	}
	x, y = f.x, f.y
	f.x += wide + f.gap
	return x, y
}

// empty reports whether nothing was put yet.
func (f *flow) empty() bool { return f.lines == 0 }

// Wrap breaks a text into lines no wider than room, between words. A
// word wider than room has a line of its own. measure says how wide a
// text is.
func Wrap(text string, room float32, measure func(string) float32) []string {
	var lines []string
	for paragraph := range strings.SplitSeq(text, "\n") {
		line := ""
		for word := range strings.FieldsSeq(paragraph) {
			switch {
			case line == "":
				line = word
			case measure(line+" "+word) <= room:
				line += " " + word
			default:
				lines = append(lines, line)
				line = word
			}
		}
		lines = append(lines, line)
	}
	return lines
}

// WrapAnywhere is [Wrap] for a text with words that may be wider than the
// room, such as a path: those are broken wherever they have to be.
func WrapAnywhere(text string, room float32, measure func(string) float32) []string {
	var lines []string
	for _, line := range Wrap(text, room, measure) {
		for measure(line) > room {
			cut := 0
			for i := range line {
				if i > 0 && measure(line[:i]) > room {
					break
				}
				cut = i
			}
			if cut == 0 {
				break // not even one character fits
			}
			lines = append(lines, line[:cut])
			line = line[cut:]
		}
		lines = append(lines, line)
	}
	return lines
}

// Around returns where a box of the given size goes beside an object, so
// that it covers none of it and stays inside an area of the given size:
// below the object where there is room, above where not, then to its
// right or left. Below and above, it begins at the object's left edge,
// to the right or left at its top, moved back into the area as far as
// needed. Where there is room on no side, it goes below and covers the
// object as little as it can.
func Around(ox, oy, ow, oh, wide, high, areaW, areaH float32) (x, y float32) {
	const gap = 6
	inX := func(x float32) float32 { return max(min(x, areaW-wide), 0) }
	inY := func(y float32) float32 { return max(min(y, areaH-high), 0) }
	switch {
	case oy+oh+gap+high <= areaH:
		return inX(ox), oy + oh + gap
	case oy-gap-high >= 0:
		return inX(ox), oy - gap - high
	case ox+ow+gap+wide <= areaW:
		return ox + ow + gap, inY(oy)
	case ox-gap-wide >= 0:
		return ox - gap - wide, inY(oy)
	}
	return inX(ox), inY(oy + oh + gap)
}
