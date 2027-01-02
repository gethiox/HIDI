// Package report writes the report a user can attach where they ask for help:
// what HIDI runs on, every input device HIDI looks at and what it makes of it,
// and the settings in use. It is given what was found out and only puts it
// into words, without what identifies the user as far as HIDI can tell.
package report

import (
	"fmt"
	"net"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/gethiox/HIDI/internal/control"
	"github.com/gethiox/HIDI/internal/input"
	"github.com/gethiox/HIDI/internal/logging"
	"github.com/gethiox/HIDI/internal/settings"
)

// Notice is what whoever shares a report has to know.
const Notice = "Check this report before sharing it. It may contain personal information, such as device names."

// removed is written in place of what is left out.
const removed = "(removed)"

// Report is what a report says.
type Report struct {
	Created time.Time
	// HIDI and System are the versions of the two, and Running says whether
	// a HIDI runs, and how.
	HIDI, System, Running string
	Devices               []Device
	// DevicesErr is why the devices cannot be listed.
	DevicesErr error
	// OpenRGB is what the OpenRGB server tells; nil while it is not used.
	OpenRGB *OpenRGB
	// Settings are those in use, and SettingsNote says more of where they
	// are from.
	Settings     settings.Settings
	SettingsNote string
	// Home is the user's home directory, which is written as "~".
	Home string
}

// Device is an input device, and what HIDI does with it.
type Device struct {
	input.Examined
	// Profile is the profile the device plays by, in words; empty for none.
	Profile string
	// Blocked says that the settings keep HIDI from using the device, and Off
	// that it is turned off by itself.
	Blocked, Off bool
}

// Text writes the report.
func (r Report) Text() []byte {
	var b strings.Builder
	fmt.Fprintf(&b, "HIDI report\n===========\n\n%s\n\n", Notice)
	fmt.Fprintf(&b, "Created: %s\n", r.Created.Format("2006-01-02 15:04"))
	fmt.Fprintf(&b, "HIDI:    %s\n", strings.TrimPrefix(r.HIDI, "hidi "))
	fmt.Fprintf(&b, "System:  %s\n", r.System)
	fmt.Fprintf(&b, "Running: %s\n", r.Running)

	fmt.Fprintf(&b, "\nDevices\n-------\n")
	switch {
	case r.DevicesErr != nil:
		fmt.Fprintf(&b, "\nFailed to list the input devices: %v\n", r.DevicesErr)
	case len(r.Devices) == 0:
		fmt.Fprintf(&b, "\nNo input devices found.\n")
	}
	devices := slices.Clone(r.Devices)
	slices.SortStableFunc(devices, func(a, b Device) int { return a.rank() - b.rank() })
	for i, d := range devices {
		fmt.Fprintf(&b, "\n%d. ", i+1)
		d.write(&b)
	}

	if r.OpenRGB != nil {
		r.OpenRGB.write(&b)
	}

	heading := "Settings"
	if r.SettingsNote != "" {
		heading += " (" + r.SettingsNote + ")"
	}
	fmt.Fprintf(&b, "\n%s\n%s\n\n%s", heading, strings.Repeat("-", len(heading)), settingsText(r.Settings))

	return []byte(r.private(b.String()))
}

// rank orders the devices: those that play, those that could, those HIDI
// does not use.
func (d Device) rank() int {
	switch {
	case d.Err != nil:
		return 2
	case d.Skipped:
		return 4
	case d.Profile != "":
		return 0
	case d.Type == control.DeviceUnknown:
		return 3
	}
	return 1
}

// used says whether HIDI uses the device, and if not, why.
func (d Device) used() string {
	switch {
	case d.Err != nil:
		return fmt.Sprintf("no, it cannot be opened: %v", d.Err)
	case d.Skipped:
		return "no, " + d.Why
	case d.Profile != "" && d.Blocked:
		return "no, not an active device in the settings"
	case d.Profile != "" && d.Off:
		return "yes, but turned off on its card"
	case d.Profile != "":
		return "yes"
	case d.Type == control.DeviceMouse:
		return "only to move virtual knobs"
	}
	return "no, no profile is for it"
}

func (d Device) write(b *strings.Builder) {
	name := logging.Printable(d.Name)
	if name == "" {
		name = "(no name)"
	}
	connection := d.Connection
	if connection == "" {
		connection = "unknown connection"
	}
	fmt.Fprintf(b, "%s\n   ID:      %s, %s\n", name, d.Hardware, connection)
	if d.Err == nil && !d.Skipped {
		fmt.Fprintf(b, "   Type:    %s (%s)\n", typeName(d.Type), d.Why)
	}
	fmt.Fprintf(b, "   Used:    %s\n", d.used())
	if d.Profile != "" {
		fmt.Fprintf(b, "   Profile: %s\n", logging.Printable(d.Profile))
	}
	for i, part := range d.Interfaces {
		if d.Err != nil {
			fmt.Fprintf(b, "   Interface: %s\n", part.Node)
			continue
		}
		fmt.Fprintf(b, "   Interface %d: %s\n", i+1, title(part))
		for _, line := range lines(part) {
			fmt.Fprintf(b, "      %s\n", line)
		}
	}
}

func typeName(t control.DeviceType) string {
	if t == control.DeviceGamepad {
		return "game controller"
	}
	return t.String()
}

// title says what an interface is.
func title(p input.ExaminedInterface) string {
	var words []string
	for _, word := range []string{p.Node, logging.Printable(p.Name)} {
		if word != "" {
			words = append(words, word)
		}
	}
	kind := typeName(p.Type)
	if p.Why != "" {
		kind += " (" + p.Why + ")"
	}
	return strings.Join(append(words, kind), ", ")
}

// lines lists what an interface has. The codes of the keys are given as well,
// in the form the tests keep real devices in.
func lines(p input.ExaminedInterface) []string {
	var out, names, axes, relative []string
	for _, key := range p.Keys {
		if key.Num >= 0x100 { // a button; of the keys of a keyboard the codes will do
			names = append(names, key.String())
		}
	}
	if len(names) > 0 {
		out = append(out, "Buttons: "+strings.Join(names, ", "))
	}
	if len(p.Keys) > 0 {
		out = append(out, fmt.Sprintf("Codes of the %d keys and buttons: %s", len(p.Keys), codeRanges(p.Keys)))
	}
	for _, axis := range p.Axes {
		text := axis.Code.String()
		switch {
		case axis.Ranged && axis.Placed:
			text += fmt.Sprintf(" %d to %d at %d", axis.Min, axis.Max, axis.At)
		case axis.Ranged:
			text += fmt.Sprintf(" %d to %d (unknown position)", axis.Min, axis.Max)
		default:
			text += " (unknown range and position)"
		}
		axes = append(axes, text)
	}
	if len(axes) > 0 {
		out = append(out, "Axes: "+strings.Join(axes, ", "))
	}
	for _, rel := range p.Relative {
		relative = append(relative, rel.String())
	}
	if len(relative) > 0 {
		out = append(out, "Relative axes: "+strings.Join(relative, ", "))
	}
	return append(out, p.Notes...)
}

// codeRanges writes codes, which are in order, as hexadecimal ranges.
func codeRanges(codes []control.Code) string {
	var out []string
	for i := 0; i < len(codes); {
		last := i
		for last+1 < len(codes) && codes[last+1].Num == codes[last].Num+1 {
			last++
		}
		text := fmt.Sprintf("%x", codes[i].Num)
		if last > i {
			text += fmt.Sprintf("-%x", codes[last].Num)
		}
		out = append(out, text)
		i = last + 1
	}
	return strings.Join(out, ",")
}

// settingsText writes all settings but what is left out on purpose: whatever
// is added to the settings is in the report without being added here.
func settingsText(s settings.Settings) string {
	if s.Lights.Address != "" && !local(s.Lights.Address) {
		s.Lights.Address = removed
	}
	var b strings.Builder
	for line := range strings.Lines(string(s.Text())) {
		if text := strings.TrimSpace(line); text != "" && !strings.HasPrefix(text, "#") {
			b.WriteString(line)
		}
	}
	return b.String()
}

// local reports whether an address is on this computer, and so says nothing
// about the user's network.
func local(address string) bool {
	host, _, err := net.SplitHostPort(address)
	if err != nil {
		return false
	}
	ip := net.ParseIP(host)
	return strings.EqualFold(host, "localhost") || ip != nil && ip.IsLoopback()
}

// hardwareAddress is the address of a Bluetooth or a network device, which a
// device may have in its name.
var hardwareAddress = regexp.MustCompile(`(?i)\b[0-9a-f]{2}([:_-])[0-9a-f]{2}(?:[:_-][0-9a-f]{2}){4}\b`)

// private leaves out of the whole report what is never to be in it: the name
// of the user's home directory, and hardware addresses.
func (r Report) private(text string) string {
	if len(r.Home) > 1 {
		// In the settings a backslash is written as two.
		for _, home := range []string{strings.ReplaceAll(r.Home, `\`, `\\`), r.Home, strings.ReplaceAll(r.Home, `\`, "/")} {
			text = strings.ReplaceAll(text, home, "~")
		}
	}
	return hardwareAddress.ReplaceAllString(text, removed)
}
