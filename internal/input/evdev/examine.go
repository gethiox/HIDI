//go:build linux

package evdev

import (
	"errors"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"golang.org/x/sys/unix"

	"github.com/gethiox/HIDI/internal/control"
	"github.com/gethiox/HIDI/internal/input"
)

// sysInput is where the kernel tells of every input device, also to users who
// may not open it.
const sysInput = "/sys/class/input"

// Examine looks at every input device there is, as a [Watcher] would take
// them, and says what became of each and why. Nothing is taken from the
// devices, and a HIDI that runs is not disturbed.
func Examine() ([]input.Examined, error) { return examine("/dev/input", udevData, sysInput) }

func examine(dir, udev, sys string) ([]input.Examined, error) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil, err
	}
	nodes := map[string]*Node{}
	defer func() {
		for _, n := range nodes {
			n.Close()
		}
	}()
	var out []input.Examined
	for _, entry := range entries {
		name := entry.Name()
		if !isEventNode(name) {
			continue
		}
		node, err := Open(filepath.Join(dir, name))
		switch {
		case errors.Is(err, unix.ENOENT), errors.Is(err, unix.ENODEV): // just unplugged
		case err != nil:
			out = append(out, unopened(name, sys, err))
		default:
			nodes[name] = node
		}
	}
	devices := map[string]*Node{}
	for name, node := range nodes {
		if info := node.Info(); info.Phys == PassPhys {
			d := described([]*Node{node}, info.Name, udev)
			d.Skipped, d.Type, d.Why = true, control.DeviceUnknown, "made by HIDI to pass on what it does not play"
			out = append(out, d)
			continue
		}
		devices[name] = node
	}
	for _, f := range groupNodes(devices, udev) {
		out = append(out, described(f.nodes, f.name, udev))
	}
	return out, nil
}

// unopened describes a node that cannot be opened by what the kernel tells of
// it all the same.
func unopened(node, sys string, err error) input.Examined {
	read := func(what string) string {
		text, _ := os.ReadFile(filepath.Join(sys, node, "device", what))
		return strings.TrimSpace(string(text))
	}
	id := func(what string) uint16 {
		n, _ := strconv.ParseUint(read("id/"+what), 16, 16)
		return uint16(n)
	}
	hardware := control.HardwareID{Bus: id("bustype"), Vendor: id("vendor"), Product: id("product"), Version: id("version")}
	return input.Examined{
		Name: read("name"), Hardware: hardware, Connection: busName(hardware.Bus), Err: err,
		Interfaces: []input.ExaminedInterface{{Node: node}},
	}
}

// described describes the device that nodes make.
func described(nodes []*Node, name, udev string) input.Examined {
	infos := make([]Info, len(nodes))
	for i, n := range nodes {
		infos[i] = n.Info()
	}
	device := describeDevice(infos)
	d := input.Examined{Name: name, Hardware: device.Hardware, Serial: device.Serial, Location: device.Location, Connection: busName(device.Hardware.Bus), Type: device.Type}
	for i, info := range infos {
		t, why := judge(info)
		// The first node of a kind decides; where none is of a kind, what
		// made the device one is a touchpad or pedals.
		if d.Why == "" && (t == device.Type || touchpad(info) && device.Type == control.DeviceMouse || pedals(info) && device.Type == control.DeviceGamepad) {
			d.Why = why
		}
		part := input.ExaminedInterface{Node: filepath.Base(info.Path), Name: info.Name, Type: t, Why: why, Keys: info.Keys}
		for _, axis := range info.Axes {
			r := nodes[i].ranges[axis.Num]
			part.Axes = append(part.Axes, input.ExaminedAxis{Code: axis, Ranged: true, Min: int(r.min), Max: int(r.max), Placed: true, At: int(nodes[i].absValue[axis.Num])})
		}
		for _, rel := range info.Rels {
			part.Relative = append(part.Relative, control.Relative(rel))
		}
		if len(info.Props) > 0 {
			numbers := make([]string, len(info.Props))
			for i, p := range info.Props {
				numbers[i] = strconv.Itoa(int(p))
			}
			part.Notes = append(part.Notes, "properties: "+strings.Join(numbers, ", "))
		}
		part.Notes = append(part.Notes, "udev: "+udevKinds(nodes[i].readUdev(udev)))
		d.Interfaces = append(d.Interfaces, part)
	}
	return d
}

// udevKinds returns what udev says a device is, which is all that
// [deniedByUdev] looks at.
func udevKinds(data string) string {
	var kinds []string
	for line := range strings.Lines(data) {
		// Not what follows ID_INPUT_ with words of its own, such as the size
		// of a surface.
		if kind, ok := strings.CutPrefix(strings.TrimSpace(line), "E:"); ok && (strings.HasPrefix(kind, "ID_INPUT=") || strings.HasPrefix(kind, "ID_INPUT_")) {
			kinds = append(kinds, kind)
		}
	}
	if len(kinds) == 0 {
		return "no data"
	}
	return strings.Join(kinds, ", ")
}

// busName names a bus of linux/input.h in words.
func busName(bus uint16) string {
	switch bus {
	case 0x01:
		return "PCI"
	case busUSB:
		return "USB"
	case 0x05:
		return "Bluetooth"
	case 0x06:
		return "virtual"
	case 0x11:
		return "PS/2"
	case 0x18:
		return "I2C"
	case 0x19:
		return "built-in"
	case 0x1c:
		return "SPI"
	}
	return ""
}
