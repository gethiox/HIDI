package rawinput

import (
	"errors"
	"fmt"
	"strings"

	"github.com/gethiox/HIDI/internal/control"
	"github.com/gethiox/HIDI/internal/input"
)

// Examine looks at every input device Windows lists, as a [Watcher] would
// take them, and says what became of each and why. Nothing is taken from the
// devices, and a HIDI that runs is not disturbed. skipXInput is as in
// [Options].
func Examine(skipXInput bool) ([]input.Examined, error) {
	handles, ok := listHandles(func(uint32) bool { return true })
	if !ok {
		return nil, errors.New("failed to list the input devices")
	}
	var (
		devices []*input.Examined
		byGroup = map[string]*input.Examined{}
		media   = map[string][]input.ExaminedInterface{}
	)
	for _, handle := range handles {
		info, ok := deviceInfo(handle)
		path := devicePath(handle)
		if !ok || path == "" {
			continue // just unplugged
		}
		id := identify(info, path)
		part, d := input.ExaminedInterface{}, input.Examined{
			Name:       strings.TrimSpace(productName(path)),
			Hardware:   control.HardwareID{Vendor: id.vendor, Product: id.product},
			Connection: connection(id, path),
			Location:   id.group,
		}
		if info.typ == rimTypeHID {
			part.Notes = append(part.Notes, fmt.Sprintf("usage: %04x:%04x", info.usagePage, info.usage))
		}
		group := ""
		switch kind := kindOf(info.typ, info.usagePage, info.usage, info.vendor, info.product); {
		case kind == kindMouse:
			group, part.Type, part.Why = "MOUSE:"+id.group, control.DeviceMouse, "Windows lists it as a mouse"
		case kind == kindKeyboard && isSteamController(id.vendor, id.product):
			d.Skipped, part.Why = true, "the keyboard a Steam Controller acts as; HIDI reads the controller itself"
		case kind == kindKeyboard:
			group, part.Type, part.Why = id.group, control.DeviceKeyboard, "Windows lists it as a keyboard"
		case kind == kindMedia:
			part.Name, part.Why = d.Name, "media keys"
			media[id.group] = append(media[id.group], part)
			continue
		case kind == kindController && id.xinput && skipXInput:
			group, part.Type, part.Why = "PAD:"+id.group, control.DeviceGamepad, "game controller, read through XInput"
		case kind == kindController:
			group, part.Type, part.Why = "PAD:"+id.group, control.DeviceGamepad, "Windows lists it as a game controller"
			pad, err := newPadReader(handle, layoutOf(id.vendor, id.product, id.xinput), info.usage == usageJoystick)
			if err != nil {
				d.Skipped, part.Why = true, "game controller, but "+err.Error()
				break
			}
			padControls(&part, pad)
		case kind == kindSteam:
			group, part.Type, part.Why = "PAD:"+id.group, control.DeviceGamepad, "Steam Controller"
		default:
			d.Skipped, part.Why = true, "not a keyboard, a mouse or a game controller"
		}
		part.Name = d.Name
		if on := byGroup[group]; group != "" && on != nil {
			on.Interfaces = append(on.Interfaces, part)
			continue
		}
		d.Type, d.Why, d.Interfaces = part.Type, part.Why, []input.ExaminedInterface{part}
		devices = append(devices, &d)
		if group != "" {
			byGroup[group] = &d
		}
	}
	var out []input.Examined
	for group, parts := range media {
		if on := byGroup[group]; on != nil {
			on.Interfaces = append(on.Interfaces, parts...)
			continue
		}
		out = append(out, input.Examined{Name: parts[0].Name, Skipped: true, Why: "media keys without a keyboard", Interfaces: parts})
	}
	for _, d := range devices {
		out = append(out, *d)
	}
	return out, nil
}

// padControls adds the buttons and axes of a game controller.
func padControls(part *input.ExaminedInterface, r *padReader) {
	ranges := map[uint16]padAxis{}
	for _, a := range r.pad.axes {
		if a.kind == axisPlain {
			ranges[a.code] = a
		}
	}
	for _, c := range r.controls {
		if c.Code.Kind == control.KindKey {
			part.Keys = append(part.Keys, c.Code)
			continue
		}
		axis := input.ExaminedAxis{Code: c.Code}
		if a, ok := ranges[c.Code.Num]; ok {
			// Windows tells where an axis stands only once it moves.
			axis.Ranged, axis.Min, axis.Max = true, int(a.min), int(a.max)
		}
		part.Axes = append(part.Axes, axis)
	}
}
