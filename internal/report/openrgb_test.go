package report

import (
	"errors"
	"net"
	"strings"
	"testing"

	"github.com/gethiox/HIDI/internal/control"
	"github.com/gethiox/HIDI/internal/input"
	"github.com/gethiox/HIDI/internal/light"
	"github.com/gethiox/HIDI/internal/light/openrgb"
)

// section returns what a report says of OpenRGB.
func section(t *testing.T, o *OpenRGB) string {
	t.Helper()
	r := sample()
	r.OpenRGB = o
	_, text, ok := strings.Cut(string(r.Text()), "\nOpenRGB\n-------\n\n")
	text, _, more := strings.Cut(text, "\nSettings (")
	if !ok || !more {
		t.Fatalf("the report is\n%s", r.Text())
	}
	return text
}

func TestOpenRGB(t *testing.T) {
	got := section(t, &OpenRGB{
		Protocol: 4,
		Lights: []Lights{
			{
				Answer: openrgb.Answer{Controller: openrgb.Controller{
					Index: 0, Type: openrgb.TypeKeyboard, Name: "Keychron K8", Vendor: "Keychron", Description: "Sonix", Version: "1.0",
					Location: "HID: /dev/hidraw3", LEDs: []string{"Key: A", "Logo", "Key: Fn"},
				}},
				Hardware: &light.Hardware{Vendor: 0x05ac, Product: 0x024f, Place: "usb-0000:00:14.0-2"}, Keyboards: []string{"Keys"}, Elsewhere: []string{"Twin"},
			},
			{Answer: openrgb.Answer{Err: openrgb.ErrNoAnswer}},
			{Answer: openrgb.Answer{Controller: openrgb.Controller{Type: openrgb.TypeKeyboard, Location: `HID: \\?\hid#vid_0001&pid_0002`}}, Hardware: &light.Hardware{Vendor: 1, Product: 2, Place: "{container}"}},
			{Answer: openrgb.Answer{Controller: openrgb.Controller{Type: 11, Name: "Lamp", Location: "IP: 192.168.1.7", LEDs: []string{"Lamp"}}}},
			{Answer: openrgb.Answer{Controller: openrgb.Controller{Type: 19, Name: "New"}}},
		},
		Unlit: []input.Examined{{Name: "Twin", Hardware: control.HardwareID{Vendor: 0x05ac, Product: 0x024f}, Location: "usb-0000:00:14.0-5"}, {Name: "Other", Location: "{container}"}},
	})
	const want = `Protocol version: 4
Keyboards not found in OpenRGB:
   Twin, 05ac:024f at usb-0000:00:14.0-5
   Other, 0000:0000

1. Keychron K8
   Type:        keyboard
   Vendor:      Keychron
   Description: Sonix
   Version:     1.0
   Location:    HID: /dev/hidraw3
   Hardware:    05ac:024f at usb-0000:00:14.0-2
   Lights:      3, 1 of them for keys HIDI knows
   Others:      Logo, Key: Fn
   Keyboard:    Keys
   Same model:  Twin, connected elsewhere

2. (failed: OpenRGB server timed out)

3. (no name)
   Type:        keyboard
   Location:    HID: \\?\hid#vid_0001&pid_0002
   Hardware:    0001:0002
   Lights:      0
   Keyboard:    not found

4. Lamp
   Type:        light
   Location:    IP: (removed)
   Lights:      1

5. New
   Type:        19
   Lights:      0
`
	if got != want {
		t.Errorf("the report says\n%s", got)
	}
}

// Without a server the report says why, and not where the server is.
func TestOpenRGBFailed(t *testing.T) {
	for want, err := range map[string]error{
		"connection refused":    &net.OpError{Op: "dial", Net: "tcp", Addr: &net.TCPAddr{IP: net.IPv4(192, 168, 1, 4), Port: 6742}, Err: errors.New("connection refused")},
		"no such host":          &net.OpError{Op: "dial", Net: "tcp", Err: &net.DNSError{Err: "no such host", Name: "studio", Server: "192.168.1.1:53"}},
		"not an OpenRGB server": errors.New("not an OpenRGB server"),
	} {
		if got := section(t, &OpenRGB{Err: err}); got != "Failed to ask the server: "+want+"\n" {
			t.Errorf("the report says\n%s", got)
		}
	}
	if got := section(t, &OpenRGB{}); got != "Protocol version: 0\nNo devices found.\n" {
		t.Errorf("the report says\n%s", got)
	}
	if strings.Contains(string(sample().Text()), "OpenRGB\n-") {
		t.Error("a report has OpenRGB in it that is not used")
	}
}
