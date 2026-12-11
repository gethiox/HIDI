package icon

import (
	"image"
	"image/color"
	"math"
	"sync"
)

// While keys hold knobs of HIDI's, the icon shows their values as bars
// laid over it. Each of the three white keys can carry one value in a bar
// as wide as the narrow top of the middle key, from the top of the keys
// to their bottom. The two black keys carry the X and the Y of one XY
// knob, each filling its key. A bar fills from the bottom for a
// controller and from the middle up or down for the pitch bend; a line
// marks the value, so that the bottom and the middle show too.

// Level is the value one bar shows.
type Level struct {
	// On says that the bar shows; the key is as the icon has it
	// otherwise.
	On bool
	// Bend says that the value is a pitch bend: it fills from the
	// middle.
	Bend bool
	// At is where the value stands, from 0 at the bottom to 1 at the
	// top.
	At float64
}

// Meter is what the bars show.
type Meter struct {
	// Keys are the values on the white keys, from the left.
	Keys [3]Level
	// X and Y are those on the black keys, the left and the right one.
	X, Y Level
}

// The colours of the bars: the filled part and the line at the value of
// the white keys', of the left black key's and of the right one's, and
// the empty part of all.
var (
	MeterFill  = yellow
	MeterLine  = color.NRGBA{0xff, 0xf4, 0xcc, 0xff}
	MeterXFill = color.NRGBA{0xe0, 0x4a, 0x3c, 0xff}
	MeterXLine = color.NRGBA{0xff, 0xc9, 0xc2, 0xff}
	MeterYFill = color.NRGBA{0x2f, 0x7d, 0xf0, 0xff} // blue: green is the icon's own while HIDI is on
	MeterYLine = color.NRGBA{0xc4, 0xdb, 0xff, 0xff}
	MeterEmpty = color.NRGBA{0x2a, 0x2e, 0x35, 0xff}
)

// The keys' extent in the units of the picture: the top and bottom of
// the white keys, the narrow tops of the white keys, from the left, and
// the index of the black keys among the paths.
const (
	keysTop, keysBottom = 62.680833 + layerY, 84.498874 + layerY
	barWidth            = 13.112057 - 9.860103 // the middle key's top
)

var (
	// keyMiddles are the middles of the white keys' narrow tops.
	keyMiddles = [3]float64{
		(-22.849277-17.774138)/2 + layerX,
		(-13.112057-9.860103)/2 + layerX,
		(-5.1985113-0.10032728)/2 + layerX,
	}
	// sharps are the paths of the black keys, left and right.
	sharps = [2]int{2, 1}
)

// bar is where one bar lies at a size: how much of every pixel it
// covers, the lowest pixel row it covers fully and how many it covers
// so, up its middle.
type bar struct {
	cover        []float64
	bottom, rows int
}

// bars are the bars at a size: those of the white keys, then X and Y.
type bars [5]bar

var (
	barsMu sync.Mutex
	barsAt = map[int]*bars{}
)

// barsOf returns the bars at a size, worked out once.
func barsOf(size int) *bars {
	barsMu.Lock()
	defer barsMu.Unlock()
	if b := barsAt[size]; b != nil {
		return b
	}
	b := new(bars)
	for i, x := range keyMiddles {
		l, r := x-barWidth/2, x+barWidth/2
		b[i] = barOf([]outline{{{l, keysTop}, {r, keysTop}, {r, keysBottom}, {l, keysBottom}}}, size)
	}
	for i, p := range sharps {
		b[3+i] = barOf(shapes[p], size)
	}
	if len(barsAt) > 64 {
		clear(barsAt)
	}
	barsAt[size] = b
	return b
}

func barOf(shape []outline, size int) bar {
	b := bar{cover: coverage(shape, size), bottom: -1}
	left, right := math.Inf(1), math.Inf(-1)
	for _, o := range shape {
		for _, p := range o {
			left, right = math.Min(left, p.x), math.Max(right, p.x)
		}
	}
	scale := float64(size) / math.Max(viewW, viewH)
	offX := (float64(size) - viewW*scale) / 2
	x := min(max(int((left+right)/2*scale+offX), 0), size-1)
	for y := size - 1; y >= 0; y-- {
		if b.cover[y*size+x] >= 0.9 {
			if b.bottom < 0 {
				b.bottom = y
			}
			b.rows++
		}
	}
	b.rows = max(b.rows, 1)
	return b
}

// MeterRows is how many rows of pixels a white key's bar has at a size,
// and a black key's: the steps they can show there.
func MeterRows(size int) (white, black int) {
	b := barsOf(size)
	return b[0].rows, b[3].rows
}

// Shows reports whether any bar of the meter shows.
func (m Meter) Shows() bool {
	for _, l := range m.levels() {
		if l.On {
			return true
		}
	}
	return false
}

// levels lists the levels of a meter in the order of [bars].
func (m *Meter) levels() [5]*Level {
	return [5]*Level{&m.Keys[0], &m.Keys[1], &m.Keys[2], &m.X, &m.Y}
}

// Rounded returns the meter as it shows at a size: each value on a row of
// its bar, and nothing of a bar that does not show. Two meters that are
// rounded alike look alike.
func (m Meter) Rounded(size int) Meter {
	b := barsOf(size)
	for i, l := range m.levels() {
		if !l.On {
			*l = Level{}
			continue
		}
		l.At = math.Round(min(max(l.At, 0), 1)*float64(b[i].rows)) / float64(b[i].rows)
	}
	return m
}

// RenderMeter draws the icon size pixels wide and high in the given
// colours, with the meter's bars over it.
func RenderMeter(size int, colours Colours, m Meter) *image.NRGBA {
	img := Render(size, colours)
	m = m.Rounded(size)
	b := barsOf(size)
	fills := [5][2]color.NRGBA{
		{MeterFill, MeterLine}, {MeterFill, MeterLine}, {MeterFill, MeterLine},
		{MeterXFill, MeterXLine}, {MeterYFill, MeterYLine},
	}
	for i, l := range m.levels() {
		if l.On {
			b[i].draw(img, size, *l, fills[i][0], fills[i][1])
		}
	}
	return img
}

// draw lays the bar over an image, showing a level in the colours of its
// filled part and of its line.
func (b bar) draw(img *image.NRGBA, size int, l Level, fill, line color.NRGBA) {
	rows := b.rows
	at := int(math.Round(l.At * float64(rows))) // rows below the value
	mid := int(math.Round(float64(rows) / 2))   // where a bend rests, as a value rounds
	for py := range size {
		// The row of the bar, counted from the bottom; the edges the
		// bar covers only partly are of the row beside them.
		row := min(max(b.bottom-py, 0), rows-1)
		c := MeterEmpty
		switch {
		case row == min(at, rows-1):
			c = line
		case l.Bend && row >= min(at, mid) && row < max(at, mid):
			c = fill
		case !l.Bend && row < at:
			c = fill
		}
		for px := range size {
			if a := math.Min(b.cover[py*size+px], 1); a > 0 {
				over(img, px, py, c, a)
			}
		}
	}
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
