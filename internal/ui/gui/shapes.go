package gui

import (
	"fmt"
	"math"
	"strconv"
	"strings"

	"github.com/gethiox/HIDI/internal/control"
	"github.com/gethiox/HIDI/internal/engine"
	"github.com/gethiox/HIDI/internal/ipc"
)

// The gear that opens the settings is made the way one is drawn with a
// pair of compasses: a disc, teeth laid on it whose sides slope towards
// their tops, the whole cut to a circle that rounds those tops, and a
// hole taken out of the middle. Measures are parts of the radius.
const (
	gearTeeth    = 6
	gearTip      = 0.97 // the circle the tops of the teeth are cut to
	gearRoot     = 0.70 // the disc the teeth stand on
	gearHole     = 0.32
	gearFootHalf = 0.27 // half the width of a tooth where it stands
	gearTopHalf  = 0.15 // and at its top
)

// inGear reports whether a point is part of the gear; the middle of the
// gear is 0, 0.
func inGear(x, y float64) bool {
	r := math.Hypot(x, y)
	if r > gearTip || r < gearHole {
		return false
	}
	if r <= gearRoot {
		return true
	}
	// The nearest tooth: the angle from its middle line.
	const step = 2 * math.Pi / gearTeeth
	a := math.Atan2(y, x)
	a -= math.Round(a/step) * step
	along, across := r*math.Cos(a), math.Abs(r*math.Sin(a))
	rise := (along - gearRoot) / (gearTip - gearRoot)
	half := gearFootHalf + (gearTopHalf-gearFootHalf)*min(max(rise, 0), 1)
	return across <= half
}

// GearAlpha draws the gear size pixels wide and high and returns how much
// of every pixel it covers, from 0 to 255, row after row.
func GearAlpha(size int) []uint8 { return alphaOf(size, inGear) }

// inSocket reports whether a point is on the picture of a MIDI socket: a
// ring with five holes in a half circle. It reaches from -1 to 1 both ways.
func inSocket(x, y float64) bool {
	// Drawn 11 pixels wide, as at the usual size of the window, the ring is
	// one pixel wide and every hole is one pixel, with others in between.
	const ring, hole, circle, below = 0.82, 0.13, 0.545, 0.18
	if r := math.Hypot(x, y); r > ring {
		return r <= 1
	}
	for i := range 5 {
		sin, cos := math.Sincos(math.Pi * (1 + float64(i)/4))
		if math.Hypot(x-cos*circle, y-sin*circle-below) <= hole {
			return true
		}
	}
	return false
}

// SocketAlpha draws the MIDI socket, as GearAlpha does the gear.
func SocketAlpha(size int) []uint8 { return alphaOf(size, inSocket) }

// alphaOf draws a shape that reaches from -1 to 1 both ways, size pixels
// wide and high, and returns how much of every pixel it covers.
func alphaOf(size int, in func(x, y float64) bool) []uint8 {
	const samples = 4
	out := make([]uint8, size*size)
	for py := range size {
		for px := range size {
			hit := 0
			for sy := range samples {
				for sx := range samples {
					x := (float64(px)+(float64(sx)+0.5)/samples)/float64(size)*2 - 1
					y := (float64(py)+(float64(sy)+0.5)/samples)/float64(size)*2 - 1
					if in(x, y) {
						hit++
					}
				}
			}
			out[py*size+px] = uint8(hit * 255 / (samples * samples))
		}
	}
	return out
}

// floppy is the picture of a floppy disk for the buttons that save: the
// icon raygui calls ICON_FILE_SAVE_CLASSIC, sixteen by sixteen points, a
// bit for each, two rows to a number. raygui is by Ramon Santamaria and
// under the zlib licence.
var floppy = [8]uint32{0x3ffe0000, 0x44226422, 0x400247e2, 0x5ffa4002, 0x57ea500a, 0x500a500a, 0x40025ffa, 0x00007ffe}

// FloppyPoint reports whether the point in column x of row y of the
// picture is drawn.
func FloppyPoint(x, y int) bool {
	if x < 0 || x > 15 || y < 0 || y > 15 {
		return false
	}
	return floppy[y/2]>>(uint(y%2)*16+uint(x))&1 == 1
}

// CutEnd shortens a text to at most most characters by cutting off its
// end, and CutStart by cutting off its start, which suits a path: its end
// says more. What is cut is marked.
func CutEnd(s string, most int) string {
	r := []rune(s)
	if most < 1 || len(r) <= most {
		return s
	}
	return string(r[:most-1]) + "…"
}

func CutStart(s string, most int) string {
	r := []rune(s)
	if most < 1 || len(r) <= most {
		return s
	}
	return "…" + string(r[len(r)-most+1:])
}

// entryID tells the instruments of a snapshot apart: two devices of one
// name, or the keyboard and the game controller one device is, differ by
// their kind and by where they are plugged in, and those that agree in all
// of it by their order.
type entryID struct {
	name, kind, location string
	twin                 int
}

func idOf(in ipc.Instrument) entryID { return entryID{in.Name, in.Type, in.Location, in.Twin} }

// ButtonLabel is what stands on button i of an instrument, and AxisLabel
// what stands before axis i. Where the device has said what it has, its
// controls are numbered from 0, in an order that is the same whenever a
// device of that kind is plugged in; names adds the names profiles use
// to the numbers. A device that says nothing has only names: its lists
// grow as it is used, and a number would not stay with its button.
//
// Only the controls of the main part are numbered, as profiles number
// them: one of another part, such as the keyboard a game controller also
// is, goes by its part and name, so that no number is shown that a
// profile would take for another control.
func ButtonLabel(in ipc.Instrument, i int, names bool) string {
	b := in.Buttons[i]
	return numbered(in, i, b.Unlisted || b.Part != "", names, controlName(b.Part, b.Name))
}

func AxisLabel(in ipc.Instrument, i int, names bool) string {
	a := in.Axes[i]
	return numbered(in, i, a.Unlisted || a.Part != "", names, controlName(a.Part, strings.TrimPrefix(a.Name, "ABS_")))
}

// numbered is the label of the control at place i of its list. One that
// has no number, because the device did not list it or it is of another
// part, goes by its name. The main part comes first in the lists, so the
// places of its controls are their numbers.
func numbered(in ipc.Instrument, i int, unnumbered, names bool, name string) string {
	switch {
	case !in.Complete || unnumbered:
		return name
	case names:
		return strconv.Itoa(i) + " · " + name
	}
	return strconv.Itoa(i)
}

// ControlNumber returns the number a control of an instrument is shown
// by, given the name of its code: its place among the buttons, or among
// the axes. It reports false for a device that has not said what it has,
// and for a control the device does not have.
func ControlNumber(in *ipc.Instrument, name string) (int, bool) {
	if in == nil || !in.Complete {
		return 0, false
	}
	for i, b := range in.Buttons {
		if b.Name == name && b.Part == "" && !b.Unlisted {
			return i, true
		}
	}
	for i, a := range in.Axes {
		if a.Name == name && a.Part == "" && !a.Unlisted {
			return i, true
		}
	}
	return 0, false
}

// ControllerLabel names a controller an instrument sends, or its pitch
// bend, in a few characters: "cc16", "PB". One that goes out on another
// channel than the instrument's own says which.
func ControllerLabel(c ipc.Controller, channel int) string {
	label := "PB"
	if !c.Bend {
		label = "cc" + strconv.Itoa(c.Number)
	}
	if c.Channel != channel && c.Channel != 0 {
		label += "/" + strconv.Itoa(c.Channel)
	}
	return label
}

// ControllerValue writes the value a controller last sent as MIDI has
// it: 0 to 127, and for the pitch bend how far it is bent, from -100% to
// +100%. Nothing sent yet is a dash.
func ControllerValue(c ipc.Controller) string {
	switch {
	case !c.Known:
		return "–"
	case c.Bend:
		// The way down is one step longer than the way up.
		span := 8191.0
		if c.Value < 0 {
			span = 8192
		}
		return fmt.Sprintf("%+d%%", int(math.Round(float64(c.Value)/span*100)))
	}
	return strconv.Itoa(c.Value)
}

// ControllerLevel says which part of a bar the value of a controller
// fills, as fractions of its width: from its left end for a controller,
// and from the middle to the side it is bent to for the pitch bend.
func ControllerLevel(c ipc.Controller) (from, to float64) {
	switch {
	case !c.Known:
		return 0, 0
	case c.Bend:
		at := (float64(c.Value) + 8192) / 16383
		return min(at, 0.5), max(at, 0.5)
	}
	return 0, float64(c.Value) / 127
}

// KnobAt is where a controller stands, from 0 to 1, as a knob's dial and
// level line show it. A knob says where it stands also before it sent
// anything; any other controller is at the middle while nothing was sent
// of a pitch bend, and at 0.
func KnobAt(c ipc.Controller) float64 {
	switch said := c.Known || c.Knob != ""; {
	case !said && c.Bend:
		return 0.5
	case !said:
		return 0
	case c.Bend:
		return (float64(c.Value) + 8192) / 16383
	}
	return float64(c.Value) / 127
}

// DeviceControls returns the controls an instrument's device said it has,
// as HIDI was given them; none for a device that did not say, and for no
// device.
func DeviceControls(in *ipc.Instrument) []control.Input {
	if in == nil || !in.Complete {
		return nil
	}
	out := make([]control.Input, 0, len(in.Buttons)+len(in.Axes))
	for _, b := range in.Buttons {
		if code, err := control.ParseCode(b.Name); err == nil {
			out = append(out, control.Input{Code: code, Part: b.Part})
		}
	}
	for _, a := range in.Axes {
		if code, err := control.ParseCode(a.Name); err == nil {
			out = append(out, control.Input{Code: code, Part: a.Part, Hat: a.Hat})
		}
	}
	return out
}

// SpotLabel names a control on the page of a profile, or one half of an
// axis. A control the device numbers is shown by its number, which is
// what the rule of a profile goes by; the name profiles write is added
// where names are wanted, and stands alone where there is no number to be
// had: for a key of a keyboard, a control the device does not have, and
// with no device there. A half says which, by a sign behind.
func SpotLabel(device *ipc.Instrument, at Spot, names bool) string {
	if at.With != "" {
		// A combination: its controls joined by "+", each as it is
		// named alone, by its number where it has one and a key without
		// its "KEY_": "LEFTCTRL+Z", "4+0".
		var parts []string
		for _, code := range append(at.Modifiers(), at.Code) {
			part := SpotLabel(device, Whole(code), false)
			parts = append(parts, strings.TrimPrefix(part, "KEY_"))
		}
		return strings.Join(parts, "+")
	}
	name := at.Code.String()
	label := name
	if n, ok := ControlNumber(device, name); ok {
		label = strconv.Itoa(n)
		if names {
			label += " · " + name
		}
	}
	switch at.Half {
	case engine.RangeUpper:
		label += " +"
	case engine.RangeLower:
		label += " −"
	}
	return label
}

// controlName is the name of a control, with the part of the device it is
// on where the device has several.
func controlName(part, name string) string {
	if part != "" {
		return part + ":" + name
	}
	return name
}

// EntryKey names one instrument among those shown, for what the window
// remembers of it: two devices of one name, or the keyboard and the game
// controller one device is, are apart by their kind and by where they are
// plugged in. Devices that agree in all of it, such as the keyboards
// input-remapper makes of two of one model, are counted.
func EntryKey(in ipc.Instrument) string {
	id := idOf(in)
	key := id.name + " | " + id.kind + " | " + id.location
	if id.twin > 0 {
		key += " | " + strconv.Itoa(id.twin+1)
	}
	return key
}
