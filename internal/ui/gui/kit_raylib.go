//go:build (linux || windows) && (amd64 || arm64) && !cgo && !headless

package gui

import (
	"math"
	"runtime"
	"time"

	rl "github.com/gen2brain/raylib-go/raylib"

	"github.com/gethiox/HIDI/internal/assets/fonts"
)

// kit is what the window is drawn with: the fonts, the size of the
// interface, the pointer and what it may touch, and the widgets made of
// those. The window is drawn anew for every frame, from top to bottom, by
// one goroutine: a widget is a method that draws itself where it is told
// and reports what the pointer did to it in this frame. Little is kept
// between frames but what a widget's caller keeps: the kit itself keeps
// only the button held down, the fields of typingOf, the note the pointer
// rests on and the question asked.
//
// Everything is laid out in the window's own points, which are the
// pixels of an ordinary display at the ordinary size of the interface.
type kit struct {
	sans, bold, title, mono rl.Font

	// sliding names the slider that is held, if any.
	sliding string

	// scale is the size everything is drawn at, as a factor, and
	// wantScale the one to draw at from the next frame on. The fonts are
	// made for the size they end up at, so that text stays sharp; they
	// can only be made anew between two frames.
	scale, wantScale float32

	// cursor is the cursor the frame being drawn asks for, and shown the
	// one that was last set. The cursor is set once a frame, when all of
	// it is drawn, and not by every part that has a wish: a cursor that
	// is set and set again flickers, and each setting makes a new one on
	// some systems.
	cursor, shown int32

	// deaf makes what is drawn deaf to the pointer: it is set while a
	// part of the window is drawn that lies under another.
	deaf bool
	// inert makes what is drawn deaf to the pointer as well, for a
	// setting that does not apply as things are; see grey.
	inert bool

	// moving says that something drawn in this frame is on its way
	// somewhere, a caret that blinks for one, so that another frame has
	// to follow though nothing else changed.
	moving bool

	// blocked makes everything deaf while a question waits for its
	// answer; see confirm. asking is that question.
	blocked bool
	asking  *question
	// menu is the list that is open for something to be chosen from, if
	// any; it blocks like a question. See openMenu.
	menu *menu
	// typings are the states of the text fields, by their names; see
	// typingOf.
	typings map[string]*typing
	// typingNow says that a field drawn in the frame being drawn is typed
	// in, whoever keeps its state, and typed that one was in the frame
	// before: see typingAny.
	typingNow, typed bool
	// press is the button the left mouse button is held down on, and
	// pressing tells which one it is.
	press    *press
	pressing pressID
	hints    hints
	// wide and high are the size of the window in its own points, as of
	// the frame being drawn.
	wide, high float32

	// clips are the parts of the window that drawing, and the pointer,
	// are held to, each inside the one before; the last is in force.
	clips []rl.Rectangle

	// onDrawn is told of the texts of every frame, if it is set, and texts
	// are those of the frame being drawn; see [Options.Drawn].
	onDrawn func([]Text)
	texts   []Text
}

// The sizes of the fonts, in points.
const (
	sizeTitle = 24
	sizeName  = 17
	sizeText  = 14
	sizeMono  = 13
)

// glyphs returns the characters the fonts are made with.
func glyphs() []rune {
	var out []rune
	for r := rune(0x20); r <= 0x17f; r++ {
		if r >= 0x7f && r < 0xa0 {
			continue
		}
		out = append(out, r)
	}
	return append(out, []rune("–—−‘’“”…·•←→↑↓▲▼◀▶♯♭")...)
}

// loadFonts prepares the fonts at the sizes used, in the pixels of the
// display and at the size of the interface.
func (k *kit) loadFonts() {
	scale := rl.GetWindowScaleDPI().X
	if scale < 1 {
		scale = 1
	}
	scale *= k.scale
	load := func(data []byte, size float32) rl.Font {
		font := rl.LoadFontFromMemory(".ttf", data, int32(size*scale+0.5), glyphs())
		rl.SetTextureFilter(font.Texture, rl.FilterBilinear)
		return font
	}
	k.sans = load(fonts.Sans, sizeText)
	k.bold = load(fonts.Bold, sizeName)
	k.title = load(fonts.Bold, sizeTitle)
	k.mono = load(fonts.Mono, sizeMono)
}

func (k *kit) unloadFonts() {
	for _, f := range []rl.Font{k.sans, k.bold, k.title, k.mono} {
		rl.UnloadFont(f)
	}
}

// begin starts a frame and returns the size of the window in its own
// points. A new size of the interface is taken up here, between two
// frames.
func (k *kit) begin() (wide, high float32) {
	if k.wantScale != k.scale {
		k.unloadFonts()
		k.scale = k.wantScale
		k.loadFonts()
	}
	rl.BeginDrawing()
	// The size of the interface is laid over the scaling of the display,
	// which BeginDrawing has set up. raylib's camera mode would not do:
	// it throws the scaling of the display away, and on a dense display
	// everything was drawn small in a corner while the pointer was still
	// measured in the window's own points.
	rl.Scalef(k.scale, k.scale, 1)
	// Whatever lies under the pointer may ask for another cursor.
	k.cursor = rl.MouseCursorDefault
	k.deaf, k.moving, k.clips = false, false, k.clips[:0]
	k.blocked = k.covered()
	k.wide, k.high = float32(rl.GetScreenWidth())/k.scale, float32(rl.GetScreenHeight())/k.scale
	return k.wide, k.high
}

// end ends a frame: what lies over everything is drawn, and the frame
// shown. The fields that were not drawn in it are typed in no longer.
func (k *kit) end() {
	k.drawMenu()
	k.drawQuestion()
	k.drawHint(time.Now())
	rl.EndDrawing()
	if k.onDrawn != nil {
		k.onDrawn(k.texts)
		k.texts = nil
	}
	k.applyCursor()
	k.forgetTypings()
	k.typed, k.typingNow = k.typingNow, false
}

// setCursor asks for a cursor for the frame being drawn.
func (k *kit) setCursor(c int32) { k.cursor = c }

// applyCursor makes the pointer look as the last frame asked. On Windows
// the system gives the pointer its arrow back whenever it moves, so there
// the wish is repeated after every look at the pointer, as long as it is
// over the window.
func (k *kit) applyCursor() {
	again := runtime.GOOS == "windows" && k.cursor != rl.MouseCursorDefault && rl.IsCursorOnScreen()
	if k.cursor != k.shown || again {
		rl.SetMouseCursor(k.cursor)
		k.shown = k.cursor
	}
}

// text writes s with its upper left corner at x, y.
func (k *kit) text(font rl.Font, s string, x, y, size float32, c rl.Color) {
	// Whole pixels keep the letters sharp: those of the display.
	x, y = k.snap(x), k.snap(y)
	rl.DrawTextEx(font, s, rl.NewVector2(x, y), size, 0, c)
	if k.onDrawn != nil {
		k.note(s, rl.NewRectangle(x, y, width(font, s, size), size))
	}
}

// note keeps a text for the test that asked, if its middle can be seen.
func (k *kit) note(s string, r rl.Rectangle) {
	middle := rl.NewVector2(r.X+r.Width/2, r.Y+r.Height/2)
	view := rl.NewRectangle(0, 0, k.wide, k.high)
	if n := len(k.clips); n > 0 {
		view = k.clips[n-1]
	}
	if s != "" && rl.CheckCollisionPointRec(middle, view) {
		k.texts = append(k.texts, Text{s, r.X * k.scale, r.Y * k.scale, r.Width * k.scale, r.Height * k.scale, k.deaf || k.inert || k.blocked})
	}
}

// width returns how wide a text is.
func width(font rl.Font, s string, size float32) float32 {
	return rl.MeasureTextEx(font, s, size, 0).X
}

// fit cuts a text off at its end so that it is no wider than room.
func fit(font rl.Font, s string, size, room float32) string {
	if width(font, s, size) <= room {
		return s
	}
	r := []rune(s)
	for len(r) > 0 && width(font, string(r)+"…", size) > room {
		r = r[:len(r)-1]
	}
	if len(r) == 0 {
		return ""
	}
	return string(r) + "…"
}

// hair is the width of a thin line: one of the window's points, and not
// less than a pixel where everything is drawn smaller, since a line
// thinner than that breaks up.
func (k *kit) hair() float32 { return max(1, 1/k.scale) }

// mouse returns where the pointer is, in the window's points.
func (k *kit) mouse() rl.Vector2 {
	p := rl.GetMousePosition()
	return rl.NewVector2(p.X/k.scale, p.Y/k.scale)
}

// dragged returns how far the pointer moved since the last frame.
func (k *kit) dragged() rl.Vector2 {
	d := rl.GetMouseDelta()
	return rl.NewVector2(d.X/k.scale, d.Y/k.scale)
}

// hovered reports whether the pointer is on r and may touch it.
func (k *kit) hovered(r rl.Rectangle) bool {
	// A pointer that left the window in a hurry is last seen inside it;
	// nothing is under a pointer that is not over the window.
	if k.deaf || k.inert || k.blocked || !rl.IsCursorOnScreen() {
		return false
	}
	p := k.mouse()
	// What is cut off from view is not there for the pointer either: a
	// button scrolled under the log or the header must not take a click
	// meant for what covers it.
	if n := len(k.clips); n > 0 && !rl.CheckCollisionPointRec(p, k.clips[n-1]) {
		return false
	}
	return rl.CheckCollisionPointRec(p, r)
}

// clicked reports whether the left button went down on r in this frame.
func (k *kit) clicked(r rl.Rectangle) bool {
	return rl.IsMouseButtonPressed(rl.MouseButtonLeft) && k.hovered(r)
}

// wheel returns how far the mouse wheel was turned over r.
func (k *kit) wheel(r rl.Rectangle) float32 {
	if !k.hovered(r) {
		return 0
	}
	return rl.GetMouseWheelMove()
}

// altHeld reports whether an Alt key is held.
func altHeld() bool {
	return rl.IsKeyDown(rl.KeyLeftAlt) || rl.IsKeyDown(rl.KeyRightAlt)
}

// ctrlHeld reports whether a Ctrl key is held.
func ctrlHeld() bool {
	return rl.IsKeyDown(rl.KeyLeftControl) || rl.IsKeyDown(rl.KeyRightControl)
}

// clip holds drawing, and the pointer, to the part of r that the clip in
// force leaves, until unclip.
func (k *kit) clip(r rl.Rectangle) {
	if n := len(k.clips); n > 0 {
		r = rl.GetCollisionRec(r, k.clips[n-1])
		rl.EndScissorMode()
	}
	k.clips = append(k.clips, r)
	k.scissor(r)
}

// unclip ends the last clip and puts the one before it back in force.
func (k *kit) unclip() {
	rl.EndScissorMode()
	k.clips = k.clips[:len(k.clips)-1]
	if n := len(k.clips); n > 0 {
		k.scissor(k.clips[n-1])
	}
}

// scissor holds drawing to r, counted in the pixels of the display.
//
// Each edge is brought to a whole pixel by itself, and the size is what
// lies between them, so that an edge that is meant to stand still stands
// still while the opposite one moves: the middle of a bar that fills from
// its middle outwards, for one. raylib's BeginScissorMode is not used:
// it takes points of the window and multiplies the corner and the size by
// the scaling of the display each by itself, cutting off what is behind
// the point, so that at a scaling such as 125 % the far edge moved by a
// pixel as the near one moved, whatever was rounded before.
func (k *kit) scissor(r rl.Rectangle) {
	p := k.px()
	edge := func(v float32) int32 { return int32(math.Round(float64(v * p))) }
	left, top := edge(r.X), edge(r.Y)
	right, bottom := edge(r.X+max(r.Width, 0)), edge(r.Y+max(r.Height, 0))
	rl.DrawRenderBatchActive() // what was drawn before is not cut
	rl.EnableScissorTest()
	// OpenGL counts rows from the bottom of the frame.
	rl.Scissor(left, int32(rl.GetRenderHeight())-bottom, max(right-left, 0), max(bottom-top, 0))
}

// px is how many pixels of the display one point of the interface takes:
// the scaling of the display, which BeginDrawing lays on, times the size
// of the interface.
func (k *kit) px() float32 {
	return max(rl.GetWindowScaleDPI().X, 1) * k.scale
}

// snap moves a position to the nearest edge between pixels of the display.
func (k *kit) snap(v float32) float32 {
	p := k.px()
	return float32(math.Round(float64(v*p))) / p
}

// span is the part of r from the share from of its width to the share to,
// with each end on a pixel edge by itself: what a bar is filled with. An
// end that stays where it is stays on the same pixel, however the other
// one moves, which a width added to a moving start would not.
func (k *kit) span(r rl.Rectangle, from, to float64) rl.Rectangle {
	left, right := k.snap(r.X+r.Width*float32(from)), k.snap(r.X+r.Width*float32(to))
	return rl.NewRectangle(left, r.Y, right-left, r.Height)
}

// grey makes what is drawn until the returned func is called, with the
// room it took, greyed out and deaf to the pointer where off says so: a
// setting shown where it stands though it does not apply as things are,
// so that nothing moves as it comes and goes.
func (k *kit) grey(off bool) (done func(r rl.Rectangle)) {
	was := k.inert
	k.inert = was || off
	return func(r rl.Rectangle) {
		if off && !was {
			rl.DrawRectangleRec(r, colA(colBackground, 165))
		}
		k.inert = was
	}
}
