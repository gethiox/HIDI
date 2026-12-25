//go:build linux

package e2e

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/godbus/dbus/v5"
)

const (
	midiService = "03b80e5a-ede8-4b33-a751-6ce34ec4c700"
	bluetoothd  = "/usr/libexec/bluetooth/bluetoothd"
	adapterHIDI = dbus.ObjectPath("/org/bluez/hci0")
	adapterElse = dbus.ObjectPath("/org/bluez/hci1")
)

// phone uses HIDI over the second Bluetooth adapter of the machine, as another
// computer would: BlueZ makes a MIDI port of the Bluetooth MIDI devices it is
// connected to.
type phone struct{ bus *dbus.Conn }

func (p phone) call(path dbus.ObjectPath, method string, args ...any) error {
	ctx, done := context.WithTimeout(context.Background(), 15*time.Second)
	defer done()
	return p.bus.Object("org.bluez", path).CallWithContext(ctx, "org.bluez."+method, 0, args...).Err
}

func (p phone) is(path dbus.ObjectPath, property string) bool {
	v, err := p.bus.Object("org.bluez", path).GetProperty("org.bluez." + property)
	on, _ := v.Value().(bool)
	return err == nil && on
}

// find returns the device that offers MIDI, as the phone sees it, and its
// name.
func (p phone) find() (found dbus.ObjectPath, name string) {
	var all map[dbus.ObjectPath]map[string]map[string]dbus.Variant
	p.bus.Object("org.bluez", "/").Call("org.freedesktop.DBus.ObjectManager.GetManagedObjects", 0).Store(&all)
	for path, ifaces := range all {
		d := ifaces["org.bluez.Device1"]
		if uuids, _ := d["UUIDs"].Value().([]string); strings.HasPrefix(string(path), string(adapterElse)) && slices.Contains(uuids, midiService) {
			found = path
			name, _ = d["Name"].Value().(string)
		}
	}
	return found, name
}

// TestBluetooth plays over Bluetooth, with BlueZ and the Bluetooth of the
// kernel on both sides and only the radio emulated.
//
// BlueZ takes every adapter the machine has and keeps the pairings in the
// system, so this is for a virtual machine alone, which says so by HIDI_VM.
func TestBluetooth(t *testing.T) {
	if os.Getenv("HIDI_VM") == "" {
		t.Skip("HIDI_VM is not set: this would use the Bluetooth of the machine")
	}
	binaryOf(t)
	if _, err := os.Stat("/dev/vhci"); err != nil {
		t.Skip("no emulated Bluetooth adapters: ", err)
	}
	dir := t.TempDir()
	config, address := filepath.Join(dir, "bus.conf"), "unix:path="+dir+"/bus"
	if err := os.WriteFile(config, []byte(`<busconfig><type>system</type><listen>`+address+`</listen>
<policy context="default"><allow user="*"/><allow own="*"/><allow send_destination="*" eavesdrop="true"/><allow eavesdrop="true"/></policy></busconfig>`), 0o600); err != nil {
		t.Fatal(err)
	}
	helper(t, nil, "dbus-daemon", "--config-file="+config, "--nofork")
	// What an earlier run paired is forgotten. The addresses are btvirt's.
	kept, _ := filepath.Glob("/var/lib/bluetooth/00:AA:01:*")
	for _, dir := range kept {
		os.RemoveAll(dir)
	}
	// The first time, the emulator is busy making the kernel load what it
	// needs, for longer than the kernel waits for an adapter.
	there := func() bool {
		_, err := os.Stat("/sys/class/bluetooth/hci1")
		return err == nil
	}
	radio := helper(t, nil, "btvirt", "-L", "-l2")
	eventually(t, "the adapters", there)
	time.Sleep(time.Second)
	radio.Process.Kill()
	eventually(t, "the adapters to go", func() bool { return !there() })
	helper(t, nil, "btvirt", "-L", "-l2")
	eventually(t, "the adapters", there)
	time.Sleep(time.Second) // the kernel sets them up, in which BlueZ would disturb it
	env := "DBUS_SYSTEM_BUS_ADDRESS=" + address
	var p phone
	eventually(t, "the bus", func() bool {
		var err error
		p.bus, err = dbus.Connect(address)
		return err == nil
	})
	defer p.bus.Close()
	bluez := helper(t, []string{env}, bluetoothd, "-n")
	adapters := func() {
		t.Helper()
		eventually(t, "the adapters", func() bool {
			return p.is(adapterHIDI, "Adapter1.Powered") && p.is(adapterElse, "Adapter1.Powered")
		})
	}
	adapters()

	kbd := newKeyboard(t, "Bluetooth Keyboard", 0x0e3b)
	key := func(down bool) {
		t.Helper()
		if err := kbd.Key(keyZ, down); err != nil {
			t.Fatal(err)
		}
	}
	h := run(t, "[output]\nlocal_midi = false\nbluetooth_midi = true\n", env)
	h.status("Bluetooth MIDI", "Bluetooth MIDI \"HIDI", "no receivers connected", "Bluetooth Keyboard")

	// HIDI is found by what it announces, and pairs only when asked to.
	// Found right as the search begins, it is missed; the next search has it.
	var device dbus.ObjectPath
	eventually(t, "HIDI to be found", func() bool {
		var name string
		p.call(adapterElse, "Adapter1.StartDiscovery")
		time.Sleep(time.Second)
		p.call(adapterElse, "Adapter1.StopDiscovery")
		device, name = p.find()
		return strings.HasPrefix(name, "HIDI ")
	})
	if err := p.call(device, "Device1.Pair"); err == nil {
		t.Fatal("anybody can pair")
	}
	eventually(t, "the refused phone to leave", func() bool { return !p.is(device, "Device1.Connected") })
	if out := h.ask("pair"); !strings.Contains(out, "Pairing is allowed") {
		t.Fatal(out)
	}
	h.status("the pairing", "pairing allowed")
	if err := p.call(device, "Device1.Pair"); err != nil {
		t.Fatal("pairing:", err)
	}
	connect := func() {
		t.Helper()
		eventually(t, "the connection", func() bool { return p.call(device, "Device1.Connect") == nil })
	}
	connect()
	connected := func() heard {
		t.Helper()
		// Named after HIDI, or the computer once the phone has read the name
		// of that.
		got := hear(t, sourceWith(t, " Bluetooth"))
		h.status("the receiver", "connected: ")
		return got
	}
	got := connected()
	if strings.Contains(h.ask("status"), "pairing allowed") {
		t.Error("another one can pair")
	}
	const on = noteOn + "C0 velocity=64"
	off := offs[0]
	key(true)
	got.next(t, on)
	key(false)
	got.next(t, off)

	// The connection is lost while a note sounds and the key is let go. The
	// end of the note comes when it is back, without pairing again.
	key(true)
	got.next(t, on)
	if err := p.call(device, "Device1.Disconnect"); err != nil {
		t.Fatal(err)
	}
	h.status("the loss", "no receivers connected")
	key(false)
	connect()
	got = connected()
	got.next(t, off)

	// BlueZ is started anew.
	bluez.Process.Kill()
	h.status("the end of BlueZ", "Bluetooth MIDI is unavailable")
	helper(t, []string{env}, bluetoothd, "-n")
	adapters()
	h.status("Bluetooth MIDI again", "no receivers connected")
	connect()
	got = connected()

	// Leaving ends what sounds.
	key(true)
	got.next(t, on)
	h.cmd.Process.Signal(os.Interrupt)
	got.next(t, off)
}
