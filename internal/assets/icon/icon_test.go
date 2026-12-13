package icon

import (
	"image"
	"image/color"
	"math"
	"testing"
)

func TestRender(t *testing.T) {
	for _, size := range []int{16, 32, 256} {
		img := Render(size, On)
		at := func(x, y float64) color.NRGBA { return img.NRGBAAt(int(x*float64(size)), int(y*float64(size))) }
		// The corners are clear, the square is rounded.
		if at(0, 0).A > 200 || at(0.999, 0.999).A > 200 {
			t.Errorf("size %d: the corners are not clear", size)
		}
		// Left and right: the outer keys, which are of the letter. Low in
		// the middle: what is left of the middle key. High between them:
		// a black key.
		if got := at(0.15, 0.6); got != On[H] {
			t.Errorf("size %d: the left key is %v", size, got)
		}
		if got := at(0.85, 0.6); got != On[H] {
			t.Errorf("size %d: the right key is %v", size, got)
		}
		if got := at(0.5, 0.82); got != On[Rest] {
			t.Errorf("size %d: the lower middle is %v", size, got)
		}
		if size >= 32 {
			if got := at(0.36, 0.3); got != On[Sharp] {
				t.Errorf("size %d: the left black key is %v", size, got)
			}
			// The bar of the letter, between the two black keys' feet.
			if got := at(0.5, 0.53); got != On[H] {
				t.Errorf("size %d: the bar of the letter is %v", size, got)
			}
		}
	}
	// Off there is no letter: the keys are all of one colour.
	if Off[H] != Off[Rest] {
		t.Error("the letter shows while HIDI is off")
	}
	faint := Fade(Render(32, Off), 0.45)
	if a := faint.NRGBAAt(5, 20).A; a == 0 || a > 140 {
		t.Errorf("a faint icon has alpha %d", a)
	}
}

func TestParse(t *testing.T) {
	// A square, relative and absolute, with one curve in it.
	got := parse("m 1,1 h 2 V 3 c 0,0 -1,0 -2,0 z M 10,10 L 11,10 11,11 z")
	if len(got) != 2 || len(got[1]) != 3 {
		t.Fatalf("outlines: %v", got)
	}
	first := got[0]
	if first[0] != (point{1, 1}) || first[1] != (point{3, 1}) || first[2] != (point{3, 3}) || first[len(first)-1] != (point{1, 3}) {
		t.Errorf("the first outline: %v", first)
	}
}

func TestOpenRGB(t *testing.T) {
	// Around the wheel: red at the left, then yellow, green, cyan, blue
	// and magenta, clockwise.
	for angle, want := range map[float64]color.NRGBA{
		0: {255, 0, 0, 255}, 60: {255, 255, 0, 255}, 120: {0, 255, 0, 255},
		180: {0, 255, 255, 255}, 240: {0, 0, 255, 255}, 300: {255, 0, 255, 255}, 360: {255, 0, 0, 255},
	} {
		if got := Hue(angle); got != want {
			t.Errorf("Hue(%v) = %v", angle, got)
		}
	}
	img := OpenRGB(164, RGBColour)
	if got := img.NRGBAAt(20, 82); got.R != 255 || got.G > 5 || got.B > 5 {
		t.Errorf("the left of the ring is %v", got)
	}
	if got := img.NRGBAAt(145, 82); got.R != 0 || got.G < 250 || got.B < 250 {
		t.Errorf("the right of the ring is %v", got)
	}
	// Clear: the hole in the middle, the slice below it down to the
	// rim, and the corners.
	for _, at := range [][2]int{{82, 82}, {82, 130}, {82, 160}, {2, 2}, {161, 161}} {
		if img.NRGBAAt(at[0], at[1]).A != 0 {
			t.Errorf("the sign is drawn at %v", at)
		}
	}
	// Beside the slice the ring goes on.
	if img.NRGBAAt(40, 140).A != 255 || img.NRGBAAt(124, 140).A != 255 {
		t.Error("the ring is missing beside the slice")
	}
	// Grey has no colour in it, yellow one.
	grey := OpenRGB(164, RGBGrey).NRGBAAt(20, 82)
	if grey.R > grey.B || grey.B-grey.R > 40 {
		t.Errorf("the grey ring is %v", grey)
	}
	if got := OpenRGB(164, RGBYellow).NRGBAAt(20, 82); got.R < 200 || got.B > 120 {
		t.Errorf("the yellow ring is %v", got)
	}
	if small := OpenRGB(20, RGBColour); small.Bounds().Dx() != 20 || small.NRGBAAt(2, 10).A == 0 {
		t.Errorf("the small sign: %v", small.Bounds())
	}
}

func TestMeter(t *testing.T) {
	for _, size := range []int{16, 22, 32, 64} {
		white, black := MeterRows(size)
		if white < size*3/4 || white > size || black < size/3 || black >= white {
			t.Errorf("size %d: %d rows on the white keys, %d on the black", size, white, black)
		}
		// Pixels are taken for the colour of the bar they are near:
		// the edges of the bars are blended.
		near := func(a, b color.NRGBA) bool {
			d := func(x, y uint8) int { return max(int(x)-int(y), int(y)-int(x)) }
			return d(a.R, b.R)+d(a.G, b.G)+d(a.B, b.B) < 30
		}
		colours := []color.NRGBA{MeterFill, MeterLine, MeterXFill, MeterXLine, MeterYFill, MeterYLine, MeterEmpty}
		scale := float64(size) / math.Max(viewW, viewH)
		offX := (float64(size) - viewW*scale) / 2
		// The column through x in the units of the picture, from the
		// bottom up, as the colours of the bars.
		column := func(img *image.NRGBA, x float64) []color.NRGBA {
			px := int(x*scale + offX)
			var out []color.NRGBA
			for y := size - 1; y >= 0; y-- {
				c := img.NRGBAAt(px, y)
				for _, m := range colours {
					if near(c, m) {
						out = append(out, m)
						break
					}
				}
			}
			return out
		}
		count := func(cs []color.NRGBA, want color.NRGBA) (n int) {
			for _, c := range cs {
				if c == want {
					n++
				}
			}
			return n
		}
		sharpX := (-17.301322-13.586342)/2 + layerX
		sharpY := (-9.3872866-5.672306)/2 + layerX
		// Nothing on: the icon as it is.
		if !RenderMeter(size, On, Meter{}).Rect.Eq(Render(size, On).Rect) ||
			string(RenderMeter(size, On, Meter{}).Pix) != string(Render(size, On).Pix) {
			t.Errorf("size %d: an empty meter changes the icon", size)
		}
		m := Meter{Keys: [3]Level{{On: true}, {On: true, At: 1}, {On: true, Bend: true, At: 0.5}}, X: Level{On: true, At: 1}, Y: Level{On: true}}
		img := RenderMeter(size, On, m)
		// A controller at 0: no fill, the line at the bottom.
		if zero := column(img, keyMiddles[0]); len(zero) < white-2 || zero[0] != MeterLine || count(zero, MeterFill) != 0 {
			t.Errorf("size %d, at 0: %v", size, zero)
		}
		// At the top: all filled but the line at the top.
		if full := column(img, keyMiddles[1]); full[len(full)-1] != MeterLine || count(full, MeterEmpty) != 0 {
			t.Errorf("size %d, at the top: %v", size, full)
		}
		// A pitch bend at rest: nothing filled, the line in the middle.
		if bend := column(img, keyMiddles[2]); count(bend, MeterFill) != 0 || count(bend, MeterLine) == 0 {
			t.Errorf("size %d, a bend at rest: %v", size, bend)
		}
		// X on the left black key, red and full; Y on the right one,
		// green and at 0.
		if x := column(img, sharpX); count(x, MeterXFill) < black-2 || count(x, MeterYFill) != 0 || count(x, MeterFill) != 0 {
			t.Errorf("size %d, X: %v", size, x)
		}
		if y := column(img, sharpY); count(y, MeterYLine) == 0 || count(y, MeterYFill) != 0 || count(y, MeterXFill) != 0 {
			t.Errorf("size %d, Y: %v", size, y)
		}
		// The bars are as wide as the narrow top of the middle key:
		// a white key's own colour shows beside its bar.
		edge := keyMiddles[0] - barWidth/2 - 0.6
		if beside := column(img, edge); count(beside, MeterFill)+count(beside, MeterLine)+count(beside, MeterEmpty) > 1 {
			t.Errorf("size %d, beside the bar: %v", size, beside)
		}
	}
	// Rounding is to the rows of a size, and leaves out what does not
	// show.
	m := Meter{Keys: [3]Level{{On: true, At: 0.51}, {At: 0.9}}}.Rounded(16)
	white, _ := MeterRows(16)
	if m.Keys[1] != (Level{}) || m.Keys[0].At*float64(white) != math.Round(m.Keys[0].At*float64(white)) {
		t.Errorf("rounded: %+v", m)
	}
}
