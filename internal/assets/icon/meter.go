package icon

import (
	"image"
	"image/color"
	"math"
)

// While a knob of HIDI's moves, the middle white key of the icon, the "D"
// of the five keys, shows its value as a meter: filled from the bottom
// for a controller, from the middle up or down for the pitch bend, and
// split for an XY knob, X on the left half and Y on the right. A line
// marks the value, so that the bottom and the middle show too.

// Meter is a value the middle key shows.
type Meter struct {
	// XY says that the meter has two values, X on the left half of the
	// key and Y on the right; otherwise the first alone fills the key.
	XY bool
	// Bend says, for each value, that it is a pitch bend: it fills from
	// the middle.
	Bend [2]bool
	// At is where each value stands, from 0 at the bottom to 1 at the
	// top.
	At [2]float64
}

// The colours of a meter: the filled part, the empty part, and the line
// at the value.
var (
	MeterFill  = yellow
	MeterEmpty = color.NRGBA{0x2a, 0x2e, 0x35, 0xff}
	MeterLine  = color.NRGBA{0xff, 0xf4, 0xcc, 0xff}
)

// middle are the paths of the middle white key: what is left of it above
// and below the bar of the letter, and the bar.
var middle = []int{4, 5, 6}

// middleBox is the middle key's extent in the units of the picture: its
// top and bottom, and the line between its halves.
var middleBox = func() (box struct{ top, bottom, split float64 }) {
	box.top, box.bottom = math.Inf(1), math.Inf(-1)
	left, right := math.Inf(1), math.Inf(-1)
	for _, i := range middle {
		for _, o := range shapes[i] {
			for _, p := range o {
				box.top, box.bottom = math.Min(box.top, p.y), math.Max(box.bottom, p.y)
				left, right = math.Min(left, p.x), math.Max(right, p.x)
			}
		}
	}
	box.split = (left + right) / 2
	return box
}()

// middleCover returns how much of every pixel the middle key covers at a
// size, and its rows: the lowest pixel row it covers fully and how many
// it covers so, up its middle.
func middleCover(size int) (cover []float64, bottom, rows int) {
	cover = make([]float64, size*size)
	for _, i := range middle {
		for px, part := range coverage(shapes[i], size) {
			cover[px] += part
		}
	}
	scale := float64(size) / math.Max(viewW, viewH)
	offX := (float64(size) - viewW*scale) / 2
	x := min(max(int(middleBox.split*scale+offX), 0), size-1)
	bottom = -1
	for y := size - 1; y >= 0; y-- {
		if cover[y*size+x] >= 0.9 {
			if bottom < 0 {
				bottom = y
			}
			rows++
		}
	}
	return cover, bottom, max(rows, 1)
}

// MeterRows is how many rows of pixels the middle key has at a size: the
// steps a meter can show there.
func MeterRows(size int) int {
	_, _, rows := middleCover(size)
	return rows
}

// Rounded returns the meter as it shows at a size: each value on a row of
// the key. Two meters that are rounded alike look alike.
func (m Meter) Rounded(size int) Meter {
	return m.rounded(MeterRows(size))
}

func (m Meter) rounded(rows int) Meter {
	for i := range m.At {
		m.At[i] = math.Round(min(max(m.At[i], 0), 1)*float64(rows)) / float64(rows)
	}
	if !m.XY {
		m.At[1], m.Bend[1] = 0, false
	}
	return m
}

// RenderMeter draws the icon size pixels wide and high in the given
// colours, with the meter in its middle key.
func RenderMeter(size int, colours Colours, m Meter) *image.NRGBA {
	img := Render(size, colours)
	cover, bottom, rows := middleCover(size)
	m = m.rounded(rows)
	scale := float64(size) / math.Max(viewW, viewH)
	offX := (float64(size) - viewW*scale) / 2
	split := middleBox.split*scale + offX
	mid := int(math.Round(float64(rows) / 2)) // where a bend rests, as a value rounds
	for py := range size {
		// The row of the meter, counted from the bottom; the edges the
		// key covers only partly are of the row beside them.
		row := min(max(bottom-py, 0), rows-1)
		for px := range size {
			a := math.Min(cover[py*size+px], 1)
			if a <= 0 {
				continue
			}
			i := 0
			if m.XY && float64(px)+0.5 >= split {
				i = 1
			}
			at := int(math.Round(m.At[i] * float64(rows))) // rows below the value
			c := MeterEmpty
			switch {
			case row == min(at, rows-1):
				c = MeterLine
			case m.Bend[i] && row >= min(at, mid) && row < max(at, mid):
				c = MeterFill
			case !m.Bend[i] && row < at:
				c = MeterFill
			}
			over(img, px, py, c, a)
		}
	}
	return img
}

// over lays a colour over one pixel of an image, a part a of it.
func over(img *image.NRGBA, x, y int, c color.NRGBA, a float64) {
	i := img.PixOffset(x, y)
	p := img.Pix[i : i+4 : i+4]
	below := float64(p[3]) / 255
	alpha := a + below*(1-a)
	if alpha <= 0 {
		return
	}
	mix := func(top, under uint8) uint8 {
		return uint8((float64(top)*a+float64(under)*below*(1-a))/alpha + 0.5)
	}
	p[0], p[1], p[2], p[3] = mix(c.R, p[0]), mix(c.G, p[1]), mix(c.B, p[2]), uint8(alpha*255+0.5)
}
