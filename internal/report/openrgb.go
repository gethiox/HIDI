package report

import (
	"errors"
	"fmt"
	"net"
	"regexp"
	"strconv"
	"strings"

	"github.com/gethiox/HIDI/internal/input"
	"github.com/gethiox/HIDI/internal/light"
	"github.com/gethiox/HIDI/internal/light/openrgb"
	"github.com/gethiox/HIDI/internal/logging"
)

// OpenRGB is what the OpenRGB server tells of the devices it has lights for.
type OpenRGB struct {
	// Err is why the server cannot be asked.
	Err error
	// Protocol is the version of the protocol the server speaks.
	Protocol int
	Lights   []Lights
	// Unlit are the keyboards HIDI knows that none of the lights belong to.
	Unlit []input.Examined
}

// Lights are a device of the OpenRGB server.
type Lights struct {
	openrgb.Answer
	// Hardware is what the system says the device is; nil where its location
	// does not lead to any.
	Hardware *light.Hardware
	// Keyboards are those whose lights these are, and Elsewhere those of the
	// same model that are connected somewhere else.
	Keyboards, Elsewhere []string
}

// types are the names of OpenRGB's types of devices. Later ones have not had
// the same number in every version.
var types = []string{
	"mainboard", "memory", "graphics card", "cooler", "LED strip", "keyboard", "mouse", "mouse mat", "headset", "headset stand",
	"game controller", "light", "speaker", "virtual", "storage", "case", "microphone", "accessory", "keypad",
}

// networkAddress is the address of a lamp in the user's network, which OpenRGB
// has as its location.
var networkAddress = regexp.MustCompile(`\b\d{1,3}(\.\d{1,3}){3}\b`)

func (o *OpenRGB) write(b *strings.Builder) {
	fmt.Fprintf(b, "\nOpenRGB\n-------\n\n")
	if o.Err != nil {
		fmt.Fprintf(b, "Failed to ask the server: %s\n", plain(o.Err))
		return
	}
	fmt.Fprintf(b, "Protocol version: %d\n", o.Protocol)
	if len(o.Lights) == 0 {
		fmt.Fprintf(b, "No devices found.\n")
	}
	if len(o.Unlit) > 0 {
		fmt.Fprintf(b, "Keyboards not found in OpenRGB:\n")
	}
	for _, k := range o.Unlit {
		fmt.Fprintf(b, "   %s, %s\n", logging.Printable(k.Name), hardware(k.Hardware.Vendor, k.Hardware.Product, k.Location))
	}
	for i, l := range o.Lights {
		fmt.Fprintf(b, "\n%d. ", i+1)
		l.write(b)
	}
}

func (l Lights) write(b *strings.Builder) {
	if l.Err != nil {
		fmt.Fprintf(b, "(failed: %v)\n", l.Err)
		return
	}
	line := func(what, text string) {
		if text != "" {
			fmt.Fprintf(b, "   %-12s %s\n", what+":", text)
		}
	}
	name := logging.Printable(l.Name)
	if name == "" {
		name = "(no name)"
	}
	fmt.Fprintln(b, name)
	kind := strconv.Itoa(l.Type)
	if l.Type >= 0 && l.Type < len(types) {
		kind = types[l.Type]
	}
	line("Type", kind)
	line("Vendor", logging.Printable(l.Vendor))
	line("Description", logging.Printable(l.Description))
	line("Version", logging.Printable(l.Version))
	line("Location", networkAddress.ReplaceAllString(logging.Printable(l.Location), removed))
	if h := l.Hardware; h != nil {
		line("Hardware", hardware(h.Vendor, h.Product, h.Place))
	}
	var others []string
	for _, led := range l.LEDs {
		if _, ok := light.KeyOfLED(led); !ok {
			others = append(others, led)
		}
	}
	count := strconv.Itoa(len(l.LEDs))
	if l.Type != openrgb.TypeKeyboard {
		line("Lights", count)
		return
	}
	if len(l.LEDs) > 0 {
		count += fmt.Sprintf(", %d of them for keys HIDI knows", len(l.LEDs)-len(others))
	}
	line("Lights", count)
	line("Others", names(others))
	if len(l.Keyboards) == 0 {
		line("Keyboard", "not found")
	}
	line("Keyboard", names(l.Keyboards))
	if len(l.Elsewhere) > 0 {
		line("Same model", names(l.Elsewhere)+", connected elsewhere")
	}
}

// hardware writes a model and where it is connected. A container of Windows
// is left out: like a serial number, it is of this one piece.
func hardware(vendor, product uint16, place string) string {
	text := fmt.Sprintf("%04x:%04x", vendor, product)
	if place != "" && !strings.ContainsAny(place, `{\#`) {
		text += " at " + place
	}
	return text
}

// names lists names, each as it can be printed.
func names(all []string) string {
	out := make([]string, len(all))
	for i, name := range all {
		out[i] = logging.Printable(name)
	}
	return strings.Join(out, ", ")
}

// plain says what went wrong with a connection without the address, which can
// be one in the user's network.
func plain(err error) string {
	var lookup *net.DNSError
	var op *net.OpError
	switch {
	case errors.As(err, &lookup):
		return lookup.Err
	case errors.As(err, &op):
		return op.Err.Error()
	}
	return err.Error()
}
