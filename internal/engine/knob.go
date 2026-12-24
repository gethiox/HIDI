package engine

import (
	"errors"
	"fmt"
	"math"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/gethiox/HIDI/internal/midi"
)

// MaxGlide is the longest glide a binding or a knob may have.
const MaxGlide = 10 * time.Second

// Knob is a control HIDI keeps for the instrument: a controller or the
// pitch bend whose position the engine holds, and which keys move, for
// players without a knob or a wheel of their own. An XY knob holds two such
// positions that move together, as a pad's two axes do.
//
// A knob belongs to the profile, not to a layout: its position stays when
// the layout or the channel changes. Its bindings ([KnobAction]) say how
// a key moves it.
type Knob struct {
	// Name identifies the knob in the profile's bindings: letters, digits
	// and "_". It stays as it is whatever the user calls the knob.
	Name string
	// Label is what the user calls the knob, for display alone; empty
	// where it has only its Name. See [Knob.Title].
	Label string
	// X is what the knob sends, and Y the second value of an XY knob.
	X, Y KnobAxis
	// XY says that the knob has two values, X and Y.
	XY bool
	// PointerInput is how the pointer moves the knob while a key grips
	// it: by how far it moves, or where a finger is on a touchpad.
	PointerInput PointerInput
}

// PointerInput is how the pointer moves a knob that a key grips for it:
// "relative" or "absolute" in a profile, as the window names them.
type PointerInput uint8

const (
	// PointerRelative moves the knob by how far the finger moves, as a
	// mouse moves it by how far it moves.
	PointerRelative PointerInput = iota
	// PointerAbsolute puts the values of an XY knob where the finger is on
	// a touchpad that tells where; a mouse does not move the knob, nor
	// does a touchpad that tells only how far the finger moves.
	PointerAbsolute
	pointerInputCount
)

var pointerInputNames = [pointerInputCount]string{PointerRelative: "relative", PointerAbsolute: "absolute"}

// String returns the name of the pointer input in profiles.
func (m PointerInput) String() string {
	if m < pointerInputCount {
		return pointerInputNames[m]
	}
	return fmt.Sprintf("PointerInput(%d)", uint8(m))
}

// ParsePointerInput reads the name of a pointer input.
func ParsePointerInput(name string) (PointerInput, error) {
	for m := range pointerInputCount {
		if pointerInputNames[m] == name {
			return m, nil
		}
	}
	return 0, fmt.Errorf("unknown pointer input %q; use relative or absolute", name)
}

// KnobAxis is one value of a knob.
type KnobAxis struct {
	// PitchBend says that the value is the pitch bend; otherwise it is
	// the controller numbered Controller.
	PitchBend  bool
	Controller uint8
	// ChannelOffset is added to the instrument's current channel,
	// wrapping around after channel 16.
	ChannelOffset uint8
	// Channel, 1 to 16, is a channel of its own instead: see
	// [ChannelFor].
	Channel uint8
	// Rest is where the value starts and where it returns to, from 0 to
	// 1: a pitch bend rests in the middle, which is no bend.
	Rest float64
	// Release says what the value does when nothing holds the knob any
	// longer: the last key that held it is let go, a toggled grip is
	// turned off, the pointer is given back, or, for a knob a touchpad
	// places, the finger is lifted. [ReleaseStay] (also for the zero
	// value) or [ReleaseReturn].
	Release Release
	// Glide is how long a move of the value takes: it goes there evenly
	// instead of at once. Zero moves at once.
	Glide time.Duration
	// Encoding makes the value endless, as an encoder is: it sends how
	// far it turned rather than where it stands. Zero sends where it
	// stands.
	Encoding Encoding
}

// Endless reports whether the value sends its turns rather than its place.
func (a *KnobAxis) Endless() bool { return a.Encoding != EncodingNone }

// Release says what a knob does when nothing holds it any longer.
type Release uint8

const (
	// ReleaseUnset leaves it to the knob, for a binding; for a knob it
	// means ReleaseStay.
	ReleaseUnset Release = iota
	// ReleaseStay keeps the knob where it was let go.
	ReleaseStay
	// ReleaseReturn returns it to its rest, gliding there if it glides.
	ReleaseReturn
)

// String returns the name of the release in profiles.
func (r Release) String() string {
	switch r {
	case ReleaseUnset:
		return ""
	case ReleaseStay:
		return "stays"
	case ReleaseReturn:
		return "returns"
	}
	return fmt.Sprintf("Release(%d)", uint8(r))
}

// Encoding is how an endless knob sends its turns: as a change of a
// controller, in one of the ways programs read relative controllers.
// Each message says how many steps the knob turned, up to 63 either way.
type Encoding uint8

const (
	// EncodingNone sends where the knob stands, as any controller does.
	EncodingNone Encoding = iota
	// EncodingOffset sends 64 plus the change: 65 is one step up, 63 one
	// step down ("binary offset").
	EncodingOffset
	// EncodingTwos sends the change in two's complement: 1 is one step
	// up, 127 one step down.
	EncodingTwos
	// EncodingSigned sends the size of the change with the direction in
	// the highest bit: 1 is one step up, 65 one step down ("signed bit").
	EncodingSigned

	encodingCount
)

var encodingNames = [encodingCount]string{EncodingNone: "", EncodingOffset: "offset", EncodingTwos: "twos", EncodingSigned: "signed"}

// String returns the name of the encoding in profiles.
func (e Encoding) String() string {
	if e < encodingCount {
		return encodingNames[e]
	}
	return fmt.Sprintf("Encoding(%d)", uint8(e))
}

// ParseEncoding reads the name of an encoding of endless knobs.
func ParseEncoding(name string) (Encoding, error) {
	for e := EncodingOffset; e < encodingCount; e++ {
		if encodingNames[e] == name {
			return e, nil
		}
	}
	return 0, fmt.Errorf("unknown encoding %q; use offset, twos or signed", name)
}

// encode writes a change of steps, from -63 to 63, as the encoding says.
func (e Encoding) encode(steps int) uint8 {
	switch e {
	case EncodingTwos:
		return uint8(steps) & 0x7F
	case EncodingSigned:
		if steps < 0 {
			return 0x40 | uint8(-steps)
		}
		return uint8(steps)
	}
	return uint8(64 + steps)
}

// KnobRole is what a key bound to a knob does with it.
type KnobRole uint8

const (
	// KnobGrip holds the knob for the pointer, which turns it while the
	// key is down.
	KnobGrip KnobRole = iota
	// KnobStep moves the knob a step each time the key is pressed.
	KnobStep
	// KnobTurn moves the knob on while the key is held, faster the longer
	// it is.
	KnobTurn
	// KnobSet moves the knob to a value when the key is pressed.
	KnobSet

	knobRoleCount
)

var knobRoleNames = [knobRoleCount]string{KnobGrip: "grip", KnobStep: "step", KnobTurn: "turn", KnobSet: "set"}

// moves says that a key of the role moves the knob one way: up or down,
// left or right.
func (r KnobRole) moves() bool { return r == KnobStep || r == KnobTurn }

func (r KnobRole) String() string {
	if r < knobRoleCount {
		return knobRoleNames[r]
	}
	return fmt.Sprintf("KnobRole(%d)", uint8(r))
}

// Direction is the way a stepping or turning key moves a knob: up or down,
// and for the X value of an XY knob left or right.
type Direction uint8

const (
	DirectionUp Direction = iota
	DirectionDown
	DirectionLeft
	DirectionRight

	directionCount
)

var directionNames = [directionCount]string{DirectionUp: "up", DirectionDown: "down", DirectionLeft: "left", DirectionRight: "right"}

func (d Direction) String() string {
	if d < directionCount {
		return directionNames[d]
	}
	return fmt.Sprintf("Direction(%d)", uint8(d))
}

// ParseDirection reads the name of a direction.
func ParseDirection(name string) (Direction, error) {
	for d := range directionCount {
		if directionNames[d] == name {
			return d, nil
		}
	}
	return 0, fmt.Errorf("unknown direction %q; use up, down, left or right", name)
}

// axis returns which value of a knob the direction moves, and which way.
func (d Direction) axis() (axis int, sign float64) {
	switch d {
	case DirectionDown:
		return 1, -1
	case DirectionLeft:
		return 0, -1
	case DirectionRight:
		return 0, 1
	}
	return 1, 1
}

// KnobAction moves a knob of the profile.
type KnobAction struct {
	// Knob is the name of the knob.
	Knob string
	// Role is what the key does with it.
	Role KnobRole
	// Direction is the way a stepping or turning key moves it.
	Direction Direction
	// Set is where a setting key puts it, from 0 to 1: X and Y of an XY
	// knob, the first alone of any other.
	Set [2]float64
	// Release says what letting go of the key does where it is the last
	// that holds the knob; ReleaseUnset leaves it to the knob.
	Release Release
	// Toggle, for a gripping key, takes the pointer at one press and
	// gives it back at the next, instead of while the key is held.
	Toggle bool
	// Glide, where OwnGlide says so, is the glide of the moves this key
	// makes, instead of the knob's.
	Glide    time.Duration
	OwnGlide bool
}

// Title is what a knob is called in the window: its name, and behind it
// what the user calls it, if anything: vknob1: "Filter".
func (k *Knob) Title() string { return Title(k.Name, k.Label) }

// Title puts the name the user gives something, if any, behind the one it
// goes by.
func Title(name, label string) string {
	if label == "" {
		return name
	}
	return name + `: "` + label + `"`
}

// MaxKnobLabel is the most characters of [Knob.Label] and [Binding.Label].
const MaxKnobLabel = 32

// ValidKnobLabel reports whether a text may be what the user calls a
// knob, or what an axis sends, which the empty text may: one line that can
// be shown, without blanks around it.
func ValidKnobLabel(label string) bool {
	if !utf8.ValidString(label) || utf8.RuneCountInString(label) > MaxKnobLabel || strings.TrimSpace(label) != label {
		return false
	}
	return !strings.ContainsFunc(label, func(r rune) bool { return !unicode.IsPrint(r) })
}

// ValidKnobName reports whether a name may name a knob.
func ValidKnobName(name string) bool {
	if name == "" {
		return false
	}
	for _, r := range name {
		if !(r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || r == '_') {
			return false
		}
	}
	return true
}

func (k *Knob) validate() error {
	var errs []error
	if !ValidKnobName(k.Name) {
		errs = append(errs, errors.New("invalid knob ID; only letters, digits and _ are allowed"))
	}
	if !ValidKnobLabel(k.Label) {
		errs = append(errs, fmt.Errorf("knob name must be a single line of up to %d characters, without leading or trailing spaces, not %q", MaxKnobLabel, k.Label))
	}
	axes := []KnobAxis{k.X}
	if k.XY {
		axes = append(axes, k.Y)
	}
	switch {
	case k.PointerInput >= pointerInputCount:
		errs = append(errs, fmt.Errorf("invalid pointer input %d", k.PointerInput))
	case k.PointerInput == PointerAbsolute && (!k.XY || k.AnyEndless()):
		errs = append(errs, errors.New("absolute pointer input requires an XY knob without endless output"))
	}
	for _, a := range axes {
		switch {
		case a.Controller > 127 || !validChannel(a.Channel, a.ChannelOffset):
			errs = append(errs, fmt.Errorf("value %+v is out of range", a))
		case !(a.Rest >= 0 && a.Rest <= 1):
			errs = append(errs, fmt.Errorf("rest %v is outside 0 to 1", a.Rest))
		case a.PitchBend && a.Endless():
			errs = append(errs, errors.New("a pitch bend cannot be endless"))
		case a.Release > ReleaseReturn:
			errs = append(errs, fmt.Errorf("invalid release %d", a.Release))
		case a.Glide < 0 || a.Glide > MaxGlide:
			errs = append(errs, fmt.Errorf("glide %v is outside 0 to %v", a.Glide, MaxGlide))
		case a.Encoding >= encodingCount:
			errs = append(errs, fmt.Errorf("invalid encoding %d", a.Encoding))
		case a.Endless() && (a.Release == ReleaseReturn || a.Glide != 0):
			errs = append(errs, errors.New("endless output does not support on_release or glide"))
		}
	}
	return errors.Join(errs...)
}

// AnyEndless reports whether a value of the knob is endless, and
// AllEndless whether every one is.
func (k *Knob) AnyEndless() bool { return k.X.Endless() || k.XY && k.Y.Endless() }
func (k *Knob) AllEndless() bool { return k.X.Endless() && (!k.XY || k.Y.Endless()) }

// Axis returns one value of the knob: X for 0, Y for 1.
func (k *Knob) Axis(i int) *KnobAxis {
	if i == 1 {
		return &k.Y
	}
	return &k.X
}

func (a KnobAction) validate() error {
	switch {
	case a.Role >= knobRoleCount:
		return fmt.Errorf("invalid knob role %d", a.Role)
	case a.Direction >= directionCount:
		return fmt.Errorf("invalid direction %d", a.Direction)
	case a.Release > ReleaseReturn:
		return fmt.Errorf("invalid release %d", a.Release)
	case a.Toggle && a.Role != KnobGrip:
		return errors.New("toggle is only supported for grip")
	case a.Glide < 0 || a.Glide > MaxGlide:
		return fmt.Errorf("glide %v is outside 0 to %v", a.Glide, MaxGlide)
	case !(a.Set[0] >= 0 && a.Set[0] <= 1 && a.Set[1] >= 0 && a.Set[1] <= 1):
		return fmt.Errorf("set %v is outside 0 to 1", a.Set)
	}
	return nil
}

// validateKnob checks a binding of a knob against the knobs of the
// profile.
func (b *Binding) validateKnob(knobs map[string]*Knob) error {
	a, ok := b.Action.(KnobAction)
	if !ok {
		return nil
	}
	k := knobs[a.Knob]
	switch {
	case k == nil:
		return fmt.Errorf("%v: unknown knob %q", b.Source.Code, a.Knob)
	case a.Role.moves() && !k.XY && (a.Direction == DirectionLeft || a.Direction == DirectionRight):
		return fmt.Errorf("%v: left and right require an XY knob; %q has a single value", b.Source.Code, a.Knob)
	case k.AnyEndless() && a.Role == KnobSet:
		return fmt.Errorf("%v: set is not supported for endless knob %q", b.Source.Code, a.Knob)
	case k.AllEndless() && (a.Release == ReleaseReturn || a.Glide != 0):
		return fmt.Errorf("%v: glide and on_release are not supported for endless knob %q", b.Source.Code, a.Knob)
	}
	return nil
}

// Pace is how fast keys move knobs.
type Pace struct {
	// Step is how far a press of a stepping key moves a knob, as a part
	// of its travel.
	Step float64
	// Turn is how long a held turning key takes for the whole travel,
	// at the same speed all the way.
	Turn time.Duration
	// Anchored keeps what the pointer moves a knob past an end, while it
	// grips it: moving back, the pointer takes that back first, and the
	// knob turns again only from where it reached the end. Otherwise a
	// knob turns back at once, however far the pointer went past.
	Anchored bool
}

// DefaultPace is how fast keys move knobs unless [Engine.SetPace] says
// otherwise: a step is 8 steps of a controller, a sixteenth of the
// travel; a turning key takes a second for the travel.
var DefaultPace = Pace{Step: 8.0 / 127, Turn: time.Second}

// maxTick is the longest time one step of the movement covers: a session
// that was held up does not jump a knob a long way at once.
const maxTick = 100 * time.Millisecond

// SetPace sets how fast keys move knobs. A part that is not above zero
// keeps its default.
func (e *Engine) SetPace(p Pace) {
	d := DefaultPace
	if p.Step > 0 && p.Step <= 1 {
		d.Step = p.Step
	}
	if p.Turn > 0 {
		d.Turn = p.Turn
	}
	d.Anchored = p.Anchored
	e.pace = d
}

// Gripped reports whether a key holds a knob for the pointer: the pointer's
// movement is then for [Engine.Turn].
func (e *Engine) Gripped() bool {
	movement, position := e.GripNeeds()
	return movement || position
}

// GripNeeds says what the knobs held for the pointer take: movement, of a
// mouse or a touchpad, and the place of a finger on a touchpad.
func (e *Engine) GripNeeds() (movement, position bool) {
	for _, k := range e.knobOrder {
		switch {
		case k.grips == 0:
		case k.def.PointerInput == PointerAbsolute:
			position = true
		default:
			movement = true
		}
	}
	return movement, position
}

// GripOn reports, of a key that toggles a grip on a knob, whether the grip
// is on.
func (e *Engine) GripOn(a KnobAction) bool {
	k := e.knobs[a.Knob]
	return k != nil && k.toggled
}

// LetGoOfPointer ends every grip of a knob for the pointer, as the right
// mouse button does: a toggled grip is off, and a key that grips does not
// grip again until it is pressed again. A knob nothing holds any longer
// does what it does then ([KnobAxis.Release]).
func (e *Engine) LetGoOfPointer(now time.Time, out []midi.Message) []midi.Message {
	if !now.IsZero() {
		e.now = now
	}
	out = e.advance(e.now, out)
	for _, st := range e.stateOrder {
		if !st.pressed || st.dropped || st.latched == nil {
			continue
		}
		a, ok := st.latched.Action.(KnobAction)
		if !ok || a.Role != KnobGrip || a.Toggle {
			continue
		}
		if k := e.knobs[a.Knob]; k != nil && k.grips > 0 {
			st.dropped = true
			e.holds++
			out = e.letGo(k, a, true, out)
		}
	}
	for _, k := range e.knobOrder {
		if k.toggled {
			k.toggled = false
			e.holds++
			out = e.letGo(k, k.toggledBy, true, out)
		}
	}
	return out
}

// KnobHolds counts the presses and releases of the keys that hold knobs
// so far: when it changes, a knob may be held or let go of though nothing
// was sent, as [Engine.Controllers] tells.
func (e *Engine) KnobHolds() uint64 { return e.holds }

// Turn moves the knobs that keys hold for the pointer by dx and dy, as
// parts of their whole travel: right and up are the positive ways. A knob
// of one value follows dy alone, an XY knob both. Knobs that keys turn move
// on with [Engine.Tick], not here: a mouse reports far more often.
func (e *Engine) Turn(now time.Time, dx, dy float64, out []midi.Message) []midi.Message {
	if !now.IsZero() {
		e.now = now
	}
	for _, k := range e.knobOrder {
		if k.grips == 0 || k.def.PointerInput == PointerAbsolute {
			continue
		}
		k.turnBy(dx, dy, e.pace.Anchored)
		out = e.knobOut(k, false, out)
	}
	return out
}

// turnBy turns a knob for the pointer: an XY knob by dx and dy, another by
// dy. Anchored, what goes past an end is kept, and comes off a movement
// back before the knob turns again.
func (k *knobState) turnBy(dx, dy float64, anchored bool) {
	by := [2]float64{dy}
	if k.def.XY {
		by = [2]float64{dx, dy}
	}
	for i := range k.axes() {
		if !anchored || k.endless(i) {
			k.move(i, k.pos[i]+by[i])
			continue
		}
		want := k.pos[i] + k.past[i] + by[i]
		k.move(i, want)
		k.past[i] = want - k.pos[i]
	}
}

// Touch is what a finger did on a touchpad while keys hold knobs for the
// pointer: it places the knobs that the touchpad places
// ([PointerAbsolute]) where the finger is, as a Kaoss pad does, and turns
// the others by how far it moved.
type Touch struct {
	// Move is how far the finger moved, as [Engine.Turn] has it.
	Move [2]float64
	// At is where the finger is, from 0 to 1: left to right and bottom to
	// top. Known says which of the two is known; a finger whose place
	// has not been reported yet places nothing.
	At    [2]float64
	Known [2]bool
	// Lifted says that the finger was lifted after it was last at At,
	// where a knob that stays when let go stays: one that returns
	// returns then.
	Lifted bool
}

// Touch places the knobs held for the pointer that the touchpad places
// where a finger is on it, and turns the others by the finger's movement,
// as a mouse turns them. Lifting the finger returns a placed knob to rest
// where it returns when nothing holds it; for the others it is nothing.
func (e *Engine) Touch(now time.Time, t Touch, out []midi.Message) []midi.Message {
	if !now.IsZero() {
		e.now = now
	}
	dx, dy := t.Move[0], t.Move[1]
	for _, k := range e.knobOrder {
		if k.grips == 0 {
			continue
		}
		if k.def.PointerInput != PointerAbsolute {
			if dx == 0 && dy == 0 {
				continue
			}
			k.turnBy(dx, dy, e.pace.Anchored)
			out = e.knobOut(k, false, out)
			continue
		}
		moved := false
		for i := range 2 {
			// Where the finger was last, also where it was lifted there
			// since: a value that stays, stays there.
			switch {
			case t.Lifted && k.gripRelease(i) == ReleaseReturn:
				k.move(i, k.axis(i).Rest)
			case t.Known[i]:
				k.move(i, t.At[i])
			default:
				continue
			}
			moved = true
		}
		if moved {
			out = e.knobOut(k, false, out)
		}
	}
	return out
}

// gripRelease is what lifting a finger from the touchpad does with a value
// of a knob: what the key that grips it last says, or else the value.
func (k *knobState) gripRelease(i int) Release {
	if k.gripsRelease != ReleaseUnset {
		return k.gripsRelease
	}
	return k.axis(i).Release
}

// Level is how far what a key does stands, from 0 to 1, for a key whose
// light shows it: the place of a knob, the value the key moves of an XY
// knob or both together, and the middle for an endless knob, which has no
// place; for a latching controller key 1 while it is latched and 0 while
// not. ok is false for any other key.
func (e *Engine) Level(a Action) (level float64, ok bool) {
	switch a := a.(type) {
	case KnobAction:
		k := e.knobs[a.Knob]
		switch {
		case k == nil:
			return 0, false
		case k.def.XY && a.Role.moves():
			i, _ := knobAxisOf(k, a)
			return k.level(i), true
		case k.def.XY:
			return (k.level(0) + k.level(1)) / 2, true
		}
		return k.level(0), true
	case ControlChange:
		if !a.Latch {
			return 0, false
		}
		t, _ := e.targetOf(a)
		if ts := e.targets[t]; ts != nil && ts.latched {
			return 1, true
		}
		return 0, true
	}
	return 0, false
}

// LevelXY is where the values of the knob a key moves stand, from 0 to 1,
// for its light, as [Engine.Level] has them: X and Y of an XY knob, and for
// a knob of one value that value as both. ok is false for a knob the
// profile does not have.
func (e *Engine) LevelXY(a KnobAction) (x, y float64, ok bool) {
	k := e.knobs[a.Knob]
	switch {
	case k == nil:
		return 0, 0, false
	case k.def.XY:
		return k.level(0), k.level(1), true
	}
	return k.level(0), k.level(0), true
}

// knobState is a knob of the running instrument.
type knobState struct {
	def *Knob
	// pos is where the knob is aimed, from 0 to 1 for X and Y; an
	// endless knob is not bounded. counted is the position an endless
	// knob has said it turned to.
	pos, counted [2]float64
	// holders counts the keys that hold the knob, and grips those of them
	// that hold it for the pointer; a grip that a key toggled on counts
	// until it is turned off.
	holders, grips int
	// toggled says that a key toggled a grip on, toggledBy's.
	toggled   bool
	toggledBy KnobAction
	// gripsRelease is the release of the key that gripped the knob last.
	gripsRelease Release
	// keyGlide, where ownGlide says so, is the glide of the key that
	// moved the knob last, for the moves under way; otherwise each value
	// glides as it does.
	keyGlide time.Duration
	ownGlide bool
	// moved says that the knob was moved since the instrument began.
	moved bool
	// past is how far the pointer moved the knob past an end since a key
	// last gripped it, where the pointer is anchored ([Pace.Anchored]).
	past [2]float64
}

func newKnobState(k *Knob) *knobState {
	return &knobState{def: k, pos: [2]float64{k.X.Rest, k.Y.Rest}, counted: [2]float64{k.X.Rest, k.Y.Rest}}
}

// axes returns how many values the knob has.
func (k *knobState) axes() int {
	if k.def.XY {
		return 2
	}
	return 1
}

// axis returns the description of one value of the knob.
func (k *knobState) axis(i int) *KnobAxis { return k.def.Axis(i) }

// endless reports whether a value of the knob sends its turns rather than
// its place.
func (k *knobState) endless(i int) bool { return k.axis(i).Endless() }

// level is where a value stands for a light, from 0 to 1: the middle for
// an endless value, which has no place.
func (k *knobState) level(i int) float64 {
	if k.endless(i) {
		return 0.5
	}
	return k.pos[i]
}

// glide is the glide of the moves under way of a value.
func (k *knobState) glide(i int) time.Duration {
	if k.ownGlide {
		return k.keyGlide
	}
	return k.axis(i).Glide
}

// move aims one value of the knob at a place, within its travel unless it
// is endless.
func (k *knobState) move(i int, to float64) {
	if !k.endless(i) {
		to = min(max(to, 0), 1)
	}
	k.pos[i] = to
	k.moved = true
}

// knobAxisOf returns which value of a knob a key's action moves: Y for a
// stepping or turning key of an XY knob that goes up or down.
func knobAxisOf(k *knobState, a KnobAction) (axis int, sign float64) {
	axis, sign = a.Direction.axis()
	if !k.def.XY {
		axis = 0
	}
	return axis, sign
}

// glideBy makes the glide of the moves under way that of a key.
func (k *knobState) glideBy(a KnobAction) { k.keyGlide, k.ownGlide = a.Glide, a.OwnGlide }

// knobPress starts what a key does with its knob.
func (e *Engine) knobPress(st *sourceState, a KnobAction, out []midi.Message) []midi.Message {
	k := e.knobs[a.Knob]
	if k == nil {
		return out
	}
	st.dropped = false
	out = e.advance(e.now, out) // what moved until now
	e.holds++
	if a.Role == KnobGrip && a.Toggle {
		if k.toggled {
			k.toggled = false
			return e.letGo(k, a, true, out)
		}
		k.toggled, k.toggledBy = true, a
	}
	k.holders++
	k.past = [2]float64{} // a press moves it from where it is
	k.glideBy(a)
	switch a.Role {
	case KnobGrip:
		k.grips++
		k.gripsRelease = a.Release
		return out
	case KnobStep:
		i, sign := knobAxisOf(k, a)
		k.move(i, k.pos[i]+sign*e.pace.Step)
	case KnobTurn:
		return out // it moves with time
	case KnobSet:
		for i := range k.axes() {
			k.move(i, a.Set[i])
		}
	}
	return e.knobOut(k, false, out)
}

// knobRelease ends what a key does with its knob: a key that toggles its
// grip did at the press, and one whose grip the pointer was given back
// from holds nothing any longer.
func (e *Engine) knobRelease(st *sourceState, a KnobAction, out []midi.Message) []midi.Message {
	k := e.knobs[a.Knob]
	switch {
	case st.dropped:
		st.dropped = false
		return out
	case k == nil || k.holders == 0 || a.Role == KnobGrip && a.Toggle:
		return out
	}
	out = e.advance(e.now, out) // a held key moved it until now
	e.holds++
	return e.letGo(k, a, a.Role == KnobGrip, out)
}

// letGo ends one hold of a knob, by the key whose binding is a, a grip if
// grip says so. Where nothing holds the knob any longer, each value stays
// or returns as the key says, or else as the value does.
func (e *Engine) letGo(k *knobState, a KnobAction, grip bool, out []midi.Message) []midi.Message {
	k.holders--
	if grip {
		k.grips--
		if k.grips == 0 {
			k.past = [2]float64{}
		}
	}
	if k.holders > 0 || k.def.AllEndless() {
		return out
	}
	rests := false
	for i := range k.axes() {
		release := a.Release
		if release == ReleaseUnset {
			release = k.axis(i).Release
		}
		if release == ReleaseReturn && !k.endless(i) {
			if !rests {
				k.glideBy(a)
			}
			rests = true
			k.move(i, k.axis(i).Rest)
		}
	}
	if !rests {
		return out
	}
	return e.knobOut(k, false, out)
}

// advance moves the knobs that keys move on with time, from when they were
// last moved on to now, and sends what that changes.
func (e *Engine) advance(now time.Time, out []midi.Message) []midi.Message {
	if now.IsZero() {
		return out
	}
	last := e.knobAt
	if now.After(last) {
		// Never back: an event may carry a time from before the last
		// tick, and what moved since then was moved already.
		e.knobAt = now
	}
	if last.IsZero() || !e.knobsMoving() {
		return out
	}
	dt := min(max(now.Sub(last), 0), maxTick)
	if dt == 0 {
		return out
	}
	// Which ways each value of a knob is turned: a way counts once,
	// however many keys turn it so, and the two ways of a value undo
	// each other.
	type ways struct{ up, down [2]bool }
	turned := map[*knobState]*ways{}
	for _, st := range e.stateOrder {
		if !st.pressed {
			continue
		}
		a, ok := st.latched.Action.(KnobAction)
		if !ok || a.Role != KnobTurn {
			continue
		}
		k := e.knobs[a.Knob]
		if k == nil {
			continue
		}
		w := turned[k]
		if w == nil {
			w = &ways{}
			turned[k] = w
		}
		i, sign := knobAxisOf(k, a)
		if sign > 0 {
			w.up[i] = true
		} else {
			w.down[i] = true
		}
	}
	v := dt.Seconds() / e.pace.Turn.Seconds()
	for _, k := range e.knobOrder {
		w := turned[k]
		if w == nil {
			continue
		}
		moved := false
		for i := range k.axes() {
			if w.up[i] == w.down[i] {
				continue
			}
			sign := 1.0
			if w.down[i] {
				sign = -1
			}
			k.move(i, k.pos[i]+sign*v)
			moved = true
		}
		if moved {
			out = e.knobOut(k, false, out)
		}
	}
	return out
}

// knobsMoving reports whether a knob moves on with time: one that has a
// turning key held.
func (e *Engine) knobsMoving() bool {
	if len(e.knobOrder) == 0 {
		return false
	}
	for _, st := range e.stateOrder {
		if st.pressed {
			if a, ok := st.latched.Action.(KnobAction); ok && a.Role == KnobTurn {
				return true
			}
		}
	}
	return false
}

// knobTarget returns what one value of a knob drives on the channel
// selected now, with the value it sends at a place and at rest.
func (e *Engine) knobTarget(ax *KnobAxis) target { return ax.targetOn(e.channel) }

// targetOn returns what the value drives while an instrument has a channel
// selected.
func (a *KnobAxis) targetOn(selected uint8) target {
	t := target{pitchBend: a.PitchBend, channel: ChannelFor(selected, a.Channel, a.ChannelOffset)}
	if !a.PitchBend {
		t.controller = a.Controller
	}
	return t
}

// placeValue is the value a knob's value sends at a place from 0 to 1.
func placeValue(ax *KnobAxis, at float64) uint32 {
	if ax.PitchBend {
		return midi.Bipolar(2*at - 1)
	}
	return midi.Unit(at)
}

// valuePlace is the place, from 0 to 1, at which a knob's value sends a
// value: the opposite of placeValue.
func valuePlace(ax *KnobAxis, v uint32) float64 {
	if !ax.PitchBend {
		return float64(v) / float64(midi.ValueMax)
	}
	if v < midi.ValueCenter {
		return float64(v) / float64(midi.ValueCenter) / 2
	}
	return 0.5 + float64(v-midi.ValueCenter)/float64(midi.ValueMax-midi.ValueCenter)/2
}

// knobOut sends where a knob is aimed: its values glide there as they
// glide, or get there at once where instant says so, and an endless value
// says how far it turned.
func (e *Engine) knobOut(k *knobState, instant bool, out []midi.Message) []midi.Message {
	for i := range k.axes() {
		out = e.knobAxisOut(k, i, instant, out)
	}
	return out
}

// knobAxisOut is knobOut for one value of the knob.
func (e *Engine) knobAxisOut(k *knobState, i int, instant bool, out []midi.Message) []midi.Message {
	ax := k.axis(i)
	t := e.knobTarget(ax)
	if !ax.Endless() {
		value, rest := placeValue(ax, k.pos[i]), placeValue(ax, ax.Rest)
		if e.targets[t] == nil && t.sameOnWire(value, rest) {
			return out // nothing was sent, and it is at rest
		}
		glide := k.glide(i)
		if instant {
			glide = 0
		}
		return e.aim(t, value, rest, glide, out)
	}
	steps := int(math.Round((k.pos[i] - k.counted[i]) * 127))
	for steps != 0 {
		n := min(max(steps, -63), 63)
		out = append(out, midi.ControlChange(t.channel, t.controller, midi.From7(ax.Encoding.encode(n))))
		k.counted[i] += float64(n) / 127
		steps -= n
	}
	return out
}

// Tick moves on what moves with time, a glide or a knob that a held key
// turns, to now, and appends what that sends. Whoever owns the engine
// calls it every few milliseconds while [Engine.Moving] says so.
func (e *Engine) Tick(now time.Time, out []midi.Message) []midi.Message {
	e.now = now
	out = e.advance(now, out)
	return e.glide(now, out)
}

// Moving reports whether something moves with time and needs
// [Engine.Tick].
func (e *Engine) Moving() bool {
	return e.gliding > 0 || e.knobsMoving()
}

// KnobValue is a knob as it stands, for display.
type KnobValue struct {
	// Name is the knob's name, and XY says that it has two values.
	Name string
	XY   bool
	// At is where the values are aimed, from 0 to 1, and Rest where they
	// rest; an endless knob's values are where it turned to, unbounded.
	At, Rest [2]float64
	// PitchBend says that the first value is the pitch bend.
	PitchBend bool
	// Endless says which values send their turns.
	Endless [2]bool
	// Held says that a key holds the knob.
	Held bool
}

// Knobs returns the knobs of the instrument as they stand, in the order of
// the profile.
func (e *Engine) Knobs() []KnobValue {
	out := make([]KnobValue, 0, len(e.knobsShown))
	for _, k := range e.knobsShown {
		out = append(out, KnobValue{
			Name: k.def.Name, XY: k.def.XY, At: k.pos, Rest: [2]float64{k.def.X.Rest, k.def.Y.Rest},
			PitchBend: k.def.X.PitchBend, Endless: [2]bool{k.endless(0), k.def.XY && k.endless(1)}, Held: k.holders > 0,
		})
	}
	return out
}

// silenceKnobs stops every knob where [Engine.Silence] left what it sends:
// at rest where that was returned to rest, and where it was last sent
// otherwise.
func (e *Engine) silenceKnobs() {
	for _, k := range e.knobOrder {
		k.holders, k.grips, k.toggled = 0, 0, false
		k.past = [2]float64{}
		for i := range k.axes() {
			if k.endless(i) {
				k.pos[i] = k.counted[i]
				continue
			}
			ax := k.axis(i)
			if ts := e.targets[e.knobTarget(ax)]; ts != nil {
				k.pos[i] = valuePlace(ax, ts.value)
			}
		}
	}
}

// knobsLeave is for a change of channel: a knob that bends the pitch
// returns the bend of the old channel to rest, as a key does. What the
// knobs stand at is sent on the new channel (knobsArrive): they belong to
// the instrument, which plays there now. A value with a channel of its own
// has nothing to do with the change, and moves on as it did.
func (e *Engine) knobsLeave(out []midi.Message) []midi.Message {
	for _, k := range e.knobOrder {
		for i := range k.axes() {
			if ax := k.axis(i); ax.PitchBend && ax.Channel == 0 {
				t := e.knobTarget(ax)
				if !e.heldElsewhere(t, nil) {
					out = e.rest(t, out)
				}
			}
		}
	}
	return out
}

// knobsArrive sends where every knob that was moved stands, on the
// channel selected now.
func (e *Engine) knobsArrive(out []midi.Message) []midi.Message {
	for _, k := range e.knobOrder {
		if !k.moved || k.def.AllEndless() {
			continue
		}
		for i := range k.axes() {
			if k.axis(i).Channel == 0 {
				out = e.knobAxisOut(k, i, true, out)
			}
		}
	}
	return out
}
