package config

import (
	"fmt"
	"math"
	"slices"
	"strconv"
	"strings"

	"github.com/gethiox/HIDI/internal/engine"
)

// knobSection names the table of a knob.
func knobSection(name string) Section { return Section{Table: "vknobs." + name} }

// knobEntry is one line of a knob's table.
type knobEntry struct{ key, value string }

// knobLines writes a knob as the lines of its table say it, leaving out
// what is as a knob has it without a word: a start of 0, a release that
// stays, no glide, an absolute output. How the values of an XY knob move
// and let go is written for the knob as a whole where both are alike, and
// with each value where not. What the user calls the knob is said first, and
// an absolute pointer input last.
func knobLines(k engine.Knob) []knobEntry {
	var out []knobEntry
	if k.Label != "" {
		out = append(out, knobEntry{"name", basicString(k.Label)})
	}
	out = append(out, knobValueLines(k)...)
	if k.PointerInput != engine.PointerRelative {
		out = append(out, knobEntry{"pointer_input", strconv.Quote(k.PointerInput.String())})
	}
	return out
}

// knobValueLines writes what the values of a knob send and how they move.
func knobValueLines(k engine.Knob) []knobEntry {
	var out []knobEntry
	if !k.XY {
		for part := range strings.SplitSeq(axisText(k.X, true, "\n"), "\n") {
			key, value, _ := strings.Cut(part, " = ")
			out = append(out, knobEntry{key, value})
		}
		return out
	}
	alike := sameSend(k.X, k.Y)
	out = append(out, knobEntry{"x", "{ " + axisText(k.X, !alike, ", ") + " }"}, knobEntry{"y", "{ " + axisText(k.Y, !alike, ", ") + " }"})
	if alike {
		for _, part := range sendParts(k.X) {
			key, value, _ := strings.Cut(part, " = ")
			out = append(out, knobEntry{key, value})
		}
	}
	return out
}

// sameSend reports whether two values of a knob move and let go alike.
func sameSend(a, b engine.KnobAxis) bool {
	return a.Release == b.Release && a.Glide == b.Glide && a.Encoding == b.Encoding
}

// axisText writes what one value of a knob sends and where it starts, and
// with send how it moves and lets go, its settings joined by sep.
func axisText(a engine.KnobAxis, send bool, sep string) string {
	var parts []string
	if a.PitchBend {
		parts = append(parts, "pitch_bend = true")
	} else {
		parts = append(parts, fmt.Sprintf("cc = %d", a.Controller))
	}
	if a.Channel != 0 {
		parts = append(parts, fmt.Sprintf("channel = %d", a.Channel))
	}
	if a.ChannelOffset != 0 {
		parts = append(parts, fmt.Sprintf("channel_offset = %d", a.ChannelOffset))
	}
	switch start := int(math.Round(a.Rest * 127)); {
	case a.PitchBend:
	case a.Rest == 0.5:
		parts = append(parts, "centered = true")
	case start != 0:
		parts = append(parts, fmt.Sprintf("starts_at = %d", start))
	}
	if send {
		parts = append(parts, sendParts(a)...)
	}
	return strings.Join(parts, sep)
}

// sendParts writes how a value moves and lets go.
func sendParts(a engine.KnobAxis) []string {
	var parts []string
	if a.Release == engine.ReleaseReturn {
		parts = append(parts, "on_release = "+strconv.Quote(a.Release.String()))
	}
	if a.Glide != 0 {
		parts = append(parts, "glide = "+strconv.Quote(a.Glide.String()))
	}
	if a.Encoding != engine.EncodingNone {
		parts = append(parts, `output = "endless"`)
		if a.Encoding != engine.EncodingOffset {
			parts = append(parts, "encoding = "+strconv.Quote(a.Encoding.String()))
		}
	}
	return parts
}

// PutKnob writes a knob into its table, [vknobs.NAME]: the lines of a table
// that is there take the knob's settings, keeping their places and their
// notes, and lines of settings the knob no longer has go; a knob the file
// does not have yet gets a table of its own, behind the tables of the
// other knobs, or else before the first layout. The settings of a knob are
// written in one go, as some can only change together: a controller that
// becomes the pitch bend loses its start.
func PutKnob(text []byte, k engine.Knob) ([]byte, error) {
	if !engine.ValidKnobName(k.Name) {
		return nil, fmt.Errorf("a knob's name is letters, digits and _, not %q", k.Name)
	}
	lines := strings.SplitAfter(string(text), "\n")
	ending := lineEnding(text)
	entries := knobLines(k)
	start, end, err := findSection(lines, knobSection(k.Name))
	if err != nil {
		if knobNamed(text, k.Name) {
			return nil, err // there, but written in a way only a person changes
		}
		added := []string{"[vknobs." + k.Name + "]" + ending}
		for _, e := range entries {
			added = append(added, e.key+" = "+e.value+ending)
		}
		// A blank line on either side keeps it apart from its
		// neighbours.
		at := newKnobAt(lines)
		if at < len(lines) && strings.TrimSpace(lines[at]) != "" {
			added = append(added, ending)
		}
		if at > 0 && strings.TrimSpace(lines[at-1]) != "" {
			added = append([]string{ending}, added...)
		}
		return checked(insert(lines, at, ending, added...))
	}
	if subTable(lines, k.Name) {
		return nil, fmt.Errorf("knob %q has tables of its own for its values: %w", k.Name, ErrNotEditable)
	}
	written := map[string]bool{}
	last := start // where a new line goes: behind the last setting
	var out []string
	out = append(out, lines[:start]...)
	for i := start; i < end; i++ {
		e, ok, err := parseEntry(lines[i])
		if err != nil {
			return nil, fmt.Errorf("line %d: %w", i+1, err)
		}
		if !ok {
			out = append(out, lines[i])
			continue
		}
		kept := false
		for _, want := range entries {
			if want.key == e.key && !written[e.key] {
				out = append(out, e.before+want.value+e.after)
				written[e.key], kept = true, true
				break
			}
		}
		if kept {
			last = len(out)
		}
	}
	var missing []string
	for _, e := range entries {
		if !written[e.key] {
			missing = append(missing, e.key+" = "+e.value+ending)
		}
	}
	out = insert(out, last, ending, missing...)
	if len(missing) > 0 && entries[0].key == "name" && !written["name"] {
		// The name goes on top, where it is looked for.
		name := missing[0]
		out = slices.Insert(slices.Delete(out, last, last+1), start, name)
	}
	out = append(out, lines[end:]...)
	return checked(out)
}

// subTable reports whether a knob has a table for one of its values,
// such as [vknobs.pad.x].
func subTable(lines []string, name string) bool {
	for _, line := range lines {
		if header, _, ok := parseHeader(line); ok && strings.HasPrefix(header, "vknobs."+name+".") {
			return true
		}
	}
	return false
}

// knobNamed reports whether the profile has a knob of the name, written
// in any way.
func knobNamed(text []byte, name string) bool {
	p, err := Parse(text)
	if err != nil {
		return false
	}
	for _, k := range p.Engine.Knobs {
		if k.Name == name {
			return true
		}
	}
	return false
}

// newKnobAt returns where the table of a new knob goes: behind the last
// table of a knob, or else before the first layout, above the note that
// stands over it, or else at the end.
func newKnobAt(lines []string) int {
	lastKnob := -1
	for i, line := range lines {
		if header, array, ok := parseHeader(line); ok && !array && strings.HasPrefix(header, "vknobs.") {
			lastKnob = i
		}
	}
	if lastKnob >= 0 {
		end := len(lines)
		for i := lastKnob + 1; i < len(lines); i++ {
			if _, _, ok := parseHeader(lines[i]); ok {
				end = i
				break
			}
		}
		return endOfSettings(lines, lastKnob+1, end)
	}
	for i, line := range lines {
		if header, array, ok := parseHeader(line); ok && header == "layout" && array {
			for i > 0 && strings.HasPrefix(strings.TrimSpace(lines[i-1]), "#") {
				i--
			}
			return i
		}
	}
	return len(lines)
}

// endOfSettings returns the line behind the last that says something in
// lines[start:end]: blank lines and a note that stand above the next
// table stay with it.
func endOfSettings(lines []string, start, end int) int {
	at := start
	for i := start; i < end; i++ {
		if s := strings.TrimSpace(lines[i]); s != "" && !strings.HasPrefix(s, "#") {
			at = i + 1
		}
	}
	return at
}

// LabelKnob writes what the user calls a knob, or takes it out where label
// is empty, and touches nothing else: the name of the knob's table, which
// is what its keys go by, stays.
func LabelKnob(text []byte, name, label string) ([]byte, error) {
	if !engine.ValidKnobLabel(label) {
		return nil, fmt.Errorf("what a knob is called is one line of at most %d characters, without blanks around it, not %q", engine.MaxKnobLabel, label)
	}
	section := knobSection(name)
	lines := strings.SplitAfter(string(text), "\n")
	start, _, err := findSection(lines, section)
	if err != nil {
		return nil, err
	}
	if label == "" {
		return Remove(text, section, "name")
	}
	if _, there, err := Get(text, section, "name"); err != nil {
		return nil, err
	} else if there {
		return Set(text, section, "name", basicString(label))
	}
	ending := lineEnding(text)
	return checked(insert(lines, start, ending, "name = "+basicString(label)+ending))
}

// RemoveKnob takes the table of a knob out of the profile, with the note
// that stands directly above it. Keys bound to the knob are to be bound
// otherwise first: a binding of a knob that is not there is no profile.
func RemoveKnob(text []byte, name string) ([]byte, error) {
	lines := strings.SplitAfter(string(text), "\n")
	start, end, err := findSection(lines, knobSection(name))
	if err != nil {
		if !knobNamed(text, name) {
			return text, nil
		}
		return nil, err
	}
	if subTable(lines, name) {
		return nil, fmt.Errorf("knob %q has tables of its own for its values: %w", name, ErrNotEditable)
	}
	from := start - 1
	for from > 0 && strings.HasPrefix(strings.TrimSpace(lines[from-1]), "#") {
		from--
	}
	// The blank lines behind the table go with it, as long as one stays
	// between what was before it and what comes after.
	to := endOfSettings(lines, start, end)
	for to < end && strings.TrimSpace(lines[to]) == "" {
		to++
	}
	out := append(append([]string(nil), lines[:from]...), lines[to:]...)
	return checked(out)
}
