package rawinput

import (
	"maps"
	"sync"
	"sync/atomic"
)

// gate decides which keys the keyboard hook keeps from other programs.
//
// While a keyboard is grabbed, keys are swallowed. The exception is the
// release of a key whose press the other programs saw before the grab
// began: without it they would take the key for held, and the Enter that
// started HIDI would repeat forever. The same holds the other way round: a
// key pressed while grabbed is swallowed until it is released, even if the
// grab ended in between, so that no program sees a release without a
// press.
type gate struct {
	// grabs counts the grabbed keyboards. It, hides, hidden, open and
	// keys are set from other threads than the hook's; passed and held
	// belong to the hook's thread alone.
	grabs atomic.Int32
	// hides counts the keyboards that are passed on except for some keys,
	// and hidden holds those keys by their Linux code. A hidden key is
	// swallowed like any key of a grabbed keyboard.
	hides  atomic.Int32
	hidden atomic.Pointer[map[uint16]bool]
	// open holds the keys each keyboard lets through although it is
	// grabbed, by the keyboard and then by their Linux code; nil when
	// none does. A key is let through when the keyboard it goes to opens
	// it, which owner tells: another keyboard, in a layout of its own,
	// may play it.
	open  atomic.Pointer[map[any]map[uint16]bool]
	owner func(code uint16) any
	// keys holds the hidden and the open keys each keyboard asked for, by
	// the keyboard. Windows cannot tell keyboards apart in the hook, so
	// hidden is what all of them hide together, and one keyboard that
	// stops hiding takes nothing from the others.
	keys struct {
		sync.Mutex
		hidden, open map[any]map[uint16]bool
	}
	// passed holds the keys whose press was let through and whose release
	// is still to come, by what the hook tells them apart by.
	passed map[uint32]bool
	// held holds the keys whose press was swallowed.
	held map[uint32]bool
	// forget has the hook clear passed and held before the next key,
	// when releases may have gone past it; see [Device.Resync].
	forget atomic.Bool
}

// hide sets the keys a keyboard keeps from other programs while it is
// passed on, and open those it lets through while it is grabbed; nil
// ends that for the keyboard. The hook goes by what every keyboard asks
// for together.
func (g *gate) hide(keyboard any, keys map[uint16]bool) {
	g.keys.Lock()
	defer g.keys.Unlock()
	g.hidden.Store(merge(&g.keys.hidden, keyboard, keys))
}

func (g *gate) letThrough(keyboard any, keys map[uint16]bool) {
	g.keys.Lock()
	defer g.keys.Unlock()
	set(&g.keys.open, keyboard, keys)
	if len(g.keys.open) == 0 {
		g.open.Store(nil)
		return
	}
	// The hook reads a copy, which nothing changes afterwards.
	by := maps.Clone(g.keys.open)
	g.open.Store(&by)
}

// set puts the keys of one keyboard among those of the others, or takes
// them away for nil.
func set(by *map[any]map[uint16]bool, keyboard any, keys map[uint16]bool) {
	if *by == nil {
		*by = map[any]map[uint16]bool{}
	}
	if keys == nil {
		delete(*by, keyboard)
	} else {
		(*by)[keyboard] = keys
	}
}

// merge puts the keys of one keyboard among those of the others and
// returns all of them together, or nil for none.
func merge(by *map[any]map[uint16]bool, keyboard any, keys map[uint16]bool) *map[uint16]bool {
	set(by, keyboard, keys)
	if len(*by) == 0 {
		return nil
	}
	all := map[uint16]bool{}
	for _, set := range *by {
		for code := range set {
			all[code] = true
		}
	}
	return &all
}

// swallow reports whether a key event is kept from other programs. It
// decides by grabs alone, for a key whose code is not known.
func (g *gate) swallow(vk uint32, up bool) bool { return g.swallowKey(vk, 0, false, up) }

// kept reports whether a key that goes down now is to be swallowed. known
// says that code is the key's Linux code.
func (g *gate) kept(code uint16, known bool) bool {
	if g.grabs.Load() > 0 {
		if open := g.open.Load(); known && open != nil && g.owner != nil && (*open)[g.owner(code)][code] {
			return false
		}
		return true
	}
	if !known || g.hides.Load() == 0 {
		return false
	}
	hidden := g.hidden.Load()
	return hidden != nil && (*hidden)[code]
}

// swallowKey is swallow for a key whose Linux code may be known.
func (g *gate) swallowKey(vk uint32, code uint16, known, up bool) bool {
	if g.forget.Swap(false) {
		// A key still held is then released without a known press,
		// which passes: harmless, where a stale entry would let the
		// next press of a released key through a grab as a repeat.
		g.held, g.passed = nil, nil
	}
	if g.held == nil {
		g.held = map[uint32]bool{}
	}
	if g.passed == nil {
		g.passed = map[uint32]bool{}
	}
	if up {
		switch {
		case g.passed[vk]:
			delete(g.passed, vk)
			return false
		case g.held[vk]:
			delete(g.held, vk)
			return true
		}
		// A release without a known press, of a key that went down
		// before HIDI looked: the other programs saw that press and get
		// the release too. Kept from them, the key would stay down for
		// them, and a Ctrl held while HIDI started would turn every
		// click into a Ctrl+click. A release without a press harms
		// nobody.
		return false
	}
	switch {
	case g.passed[vk]:
		return false // a repeat of a key the programs know is down
	case g.held[vk]:
		return true // a repeat of a swallowed key
	case g.kept(code, known):
		g.held[vk] = true
		return true
	}
	g.passed[vk] = true
	return false
}
