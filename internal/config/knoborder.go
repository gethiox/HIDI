package config

import (
	"fmt"
	"slices"
	"strings"

	"github.com/pelletier/go-toml/v2/unstable"

	"github.com/gethiox/HIDI/internal/engine"
)

// The order of the knobs is the order their tables have in the file, and
// for display alone: a key names its knob, never by a number, and the
// engine sends what it sends whatever the order is. So there is nothing to
// keep in step with it, and moving a knob is moving its table.

// knobNames returns the names of the knobs of a profile, each once, in the
// order the file names them first, however it is written: tables, tables
// of a knob's values, dotted keys or one table on a line. The text is one
// that [Parse] reads.
func knobNames(text []byte) []string {
	const vknobs = "vknobs"
	var out []string
	add := func(path []string) {
		if len(path) > 1 && path[0] == vknobs && !slices.Contains(out, path[1]) {
			out = append(out, path[1])
		}
	}
	keyOf := func(n *unstable.Node) (path []string) {
		for it := n.Key(); it.Next(); {
			path = append(path, string(it.Node().Data))
		}
		return path
	}
	var p unstable.Parser
	p.Reset(text)
	var table []string
	for p.NextExpression() {
		n := p.Expression()
		switch n.Kind {
		case unstable.Table, unstable.ArrayTable:
			table = keyOf(n)
			add(table)
		case unstable.KeyValue:
			path := append(slices.Clone(table), keyOf(n)...)
			add(path)
			if len(path) == 1 && path[0] == vknobs && n.Value().Kind == unstable.InlineTable {
				for it := n.Value().Children(); it.Next(); {
					add(append([]string{vknobs}, keyOf(it.Node())...))
				}
			}
		}
	}
	return out
}

// knobBlock is where the text has a knob: its table, with the tables of
// its values and the note that stands directly above it, from the line
// start to the one before end.
type knobBlock struct {
	name       string
	start, end int
}

// knobBlocks finds the tables of the knobs, in the order of the file. It
// reports an error for a knob whose tables do not stand together.
func knobBlocks(lines []string) ([]knobBlock, error) {
	var out []knobBlock
	seen := map[string]bool{}
	inside := false // whether the last table belongs to the last block
	for i, line := range lines {
		header, array, ok := parseHeader(line)
		if !ok {
			continue
		}
		if inside {
			// What the table before says ends the block.
			out[len(out)-1].end = endOfSettings(lines, out[len(out)-1].end, i)
		}
		rest, knob := strings.CutPrefix(header, "vknobs.")
		if array || !knob {
			inside = false
			continue
		}
		name, _, _ := strings.Cut(rest, ".")
		switch {
		case inside && out[len(out)-1].name == name:
			out[len(out)-1].end = i + 1 // a table of one of its values
			continue
		case seen[name]:
			return nil, fmt.Errorf("the tables of knob %q do not stand together: %w", name, ErrNotEditable)
		}
		start := i
		for start > 0 && strings.HasPrefix(strings.TrimSpace(lines[start-1]), "#") {
			start--
		}
		out = append(out, knobBlock{name: name, start: start, end: i + 1})
		seen[name], inside = true, true
	}
	if inside {
		out[len(out)-1].end = endOfSettings(lines, out[len(out)-1].end, len(lines))
	}
	return out, nil
}

// MoveKnob puts a knob at a place among the knobs of the profile, counted
// from 0 and kept within them, and the others close up. Whole tables
// change their places, with the notes above and in them; everything else
// of the file stays, the blank lines and notes between the tables among
// it. The result is the same profile but for the order of its knobs, or
// else an error.
func MoveKnob(text []byte, name string, to int) ([]byte, error) {
	before, err := Parse(text)
	if err != nil {
		return nil, err
	}
	want := make([]string, len(before.Engine.Knobs))
	for i, k := range before.Engine.Knobs {
		want[i] = k.Name
	}
	from := slices.Index(want, name)
	if from < 0 {
		return nil, fmt.Errorf("there is no knob %q", name)
	}
	to = min(max(to, 0), len(want)-1)
	if from == to {
		return text, nil
	}
	want = slices.Insert(slices.Delete(want, from, from+1), to, name)

	lines := strings.SplitAfter(string(text), "\n")
	blocks, err := knobBlocks(lines)
	if err != nil {
		return nil, err
	}
	of := map[string]knobBlock{}
	for _, b := range blocks {
		of[b.name] = b
	}
	if len(blocks) != len(want) {
		return nil, fmt.Errorf("a knob has no table of its own: %w", ErrNotEditable)
	}
	// The places of the tables stay, and each gets the table that comes
	// there in the new order.
	ending := lineEnding(text)
	var out []string
	at := 0
	for i, place := range blocks {
		out = append(out, lines[at:place.start]...)
		b, there := of[want[i]]
		if !there {
			return nil, fmt.Errorf("knob %q has no table of its own: %w", want[i], ErrNotEditable)
		}
		out = append(out, lines[b.start:b.end]...)
		if last := len(out) - 1; !strings.HasSuffix(out[last], "\n") {
			out[last] += ending // it was the end of the file
		}
		at = place.end
	}
	moved := []byte(strings.Join(append(out, lines[at:]...), ""))

	// Moving tables about must have changed nothing but the order.
	after, err := Parse(moved)
	if err != nil {
		return nil, fmt.Errorf("the change would not leave a valid profile:\n%w", err)
	}
	for i, k := range after.Engine.Knobs {
		if i >= len(want) || k.Name != want[i] {
			return nil, fmt.Errorf("the knobs cannot be put in this order: %w", ErrNotEditable)
		}
	}
	after.Engine.Knobs = byName(after.Engine.Knobs)
	before.Engine.Knobs = byName(before.Engine.Knobs)
	if !Same(before, after) {
		return nil, fmt.Errorf("moving the knob would change more than its place: %w", ErrNotEditable)
	}
	return moved, nil
}

// byName returns knobs in the order of their names.
func byName(knobs []engine.Knob) []engine.Knob {
	out := slices.Clone(knobs)
	slices.SortFunc(out, func(a, b engine.Knob) int { return strings.Compare(a.Name, b.Name) })
	return out
}
