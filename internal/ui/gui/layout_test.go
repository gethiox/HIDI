package gui

import "testing"

func TestFlow(t *testing.T) {
	f := newFlow(10, 110, 5, 20, 6)
	if !f.empty() {
		t.Error("a new flow is not empty")
	}
	type at struct{ x, y float32 }
	var got []at
	for _, wide := range []float32{40, 40, 40, 200, 10} {
		x, y := f.put(wide)
		got = append(got, at{x, y})
	}
	// Two fit a line of a hundred; the third begins the next; one wider
	// than a line gets a line of its own, and so does what follows it.
	want := []at{{10, 5}, {56, 5}, {10, 25}, {10, 45}, {10, 65}}
	for i := range want {
		if got[i] != want[i] {
			t.Errorf("thing %d is at %v, want %v", i, got[i], want[i])
		}
	}
	if f.lines != 4 || f.empty() {
		t.Errorf("%d lines", f.lines)
	}
}

func TestWrap(t *testing.T) {
	// Every letter is one wide.
	measure := func(s string) float32 { return float32(len(s)) }
	got := Wrap("one two three four\nfive incomprehensibilities six", 9, measure)
	want := []string{"one two", "three", "four", "five", "incomprehensibilities", "six"}
	if len(got) != len(want) {
		t.Fatalf("lines: %q", got)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Errorf("line %d: %q, want %q", i, got[i], want[i])
		}
	}
	if got := Wrap("", 9, measure); len(got) != 1 || got[0] != "" {
		t.Errorf("nothing wraps to %q", got)
	}
}

func TestAround(t *testing.T) {
	covers := func(x, y, w, h, ox, oy, ow, oh float32) bool {
		return x < ox+ow && ox < x+w && y < oy+oh && oy < y+h
	}
	for _, tt := range []struct {
		name                       string
		ox, oy, ow, oh, wide, high float32
		x, y                       float32
	}{
		{"room below", 100, 100, 40, 20, 50, 20, 100, 126},
		{"at the bottom: above", 100, 270, 40, 20, 50, 20, 100, 244},
		{"at the right: moved in, below", 380, 100, 20, 20, 50, 20, 350, 126},
		{"tall: to the right", 100, 40, 40, 220, 50, 100, 146, 40},
		{"tall at the right: to the left", 340, 40, 40, 220, 50, 100, 284, 40},
	} {
		x, y := Around(tt.ox, tt.oy, tt.ow, tt.oh, tt.wide, tt.high, 400, 300)
		if x != tt.x || y != tt.y {
			t.Errorf("%s: %v, %v; want %v, %v", tt.name, x, y, tt.x, tt.y)
		}
		if covers(x, y, tt.wide, tt.high, tt.ox, tt.oy, tt.ow, tt.oh) {
			t.Errorf("%s: covers the object", tt.name)
		}
	}
	// No room anywhere: inside the area all the same.
	if x, y := Around(0, 0, 400, 300, 500, 400, 400, 300); x != 0 || y != 0 {
		t.Errorf("larger than the area: %v, %v", x, y)
	}
}
