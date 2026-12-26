//go:build linux

package e2e

import (
	"context"
	"errors"
	"os"
	"os/exec"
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
	// phoneOfHIDI is the second adapter as HIDI's side sees it.
	phoneOfHIDI = adapterHIDI + "/dev_00_AA_01_01_00_01"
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
	if _, err := os.Stat(bluetoothd); err != nil {
		t.Skip("BlueZ is not installed: ", err)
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
	// BlueZ is started again when it ends, as systemd does. Up to 5.83 at
	// least it may crash when HIDI leaves, after a connection was lost while
	// the phone was reading.
	endBluez := func() { exec.Command("pkill", "-KILL", "-x", "bluetoothd").Run() }
	t.Cleanup(endBluez) // after the shell is gone
	helper(t, []string{env}, "sh", "-c", `while :; do "$0" -n; echo "bluetoothd ended: $?"; sleep 1; done`, bluetoothd)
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
	const settings = "[output]\nlocal_midi = false\nbluetooth_midi = true\n"
	h := run(t, settings, env)
	h.status("Bluetooth MIDI", "Bluetooth MIDI \"HIDI", "no receivers connected", "Bluetooth Keyboard")

	// HIDI is found by what it announces, and pairs when asked to.
	// Found right as the search begins, it is missed; the next search has it.
	var device dbus.ObjectPath
	look := func() bool {
		var name string
		p.call(adapterElse, "Adapter1.StartDiscovery")
		time.Sleep(time.Second)
		p.call(adapterElse, "Adapter1.StopDiscovery")
		device, name = p.find()
		return strings.HasPrefix(name, "HIDI ")
	}
	eventually(t, "HIDI to be found", look)
	if out := h.ask("pair"); !strings.Contains(out, "Pairing is allowed") {
		t.Fatal(out)
	}
	h.status("the pairing", "pairing allowed")
	// The kernel tells the phone now and then that it is paired before it is,
	// or nothing at all. Then it has to forget HIDI and try again, as it does
	// for people.
	paired := func() bool {
		err := p.call(device, "Device1.Pair")
		for range 20 {
			if !strings.Contains(h.ask("status"), "pairing allowed") {
				return true
			}
			time.Sleep(50 * time.Millisecond)
		}
		t.Log("not paired yet:", err)
		p.call(adapterElse, "Adapter1.RemoveDevice", device)
		p.call(adapterHIDI, "Adapter1.RemoveDevice", phoneOfHIDI)
		eventually(t, "HIDI to be found again", look)
		return false
	}
	for try := 1; !paired(); try++ {
		if try == 4 {
			t.Fatal("not paired")
		}
	}
	if !p.is(phoneOfHIDI, "Device1.Paired") {
		t.Error("HIDI allows no more pairing, though nobody was paired")
	}
	connect := func() {
		t.Helper()
		eventually(t, "the connection", func() bool {
			if p.call(device, "Device1.Connect") == nil {
				return true
			}
			// The phone's BlueZ gets stuck at times: off and on.
			for _, on := range []bool{false, true} {
				p.bus.Object("org.bluez", adapterElse).SetProperty("org.bluez.Adapter1.Powered", dbus.MakeVariant(on))
				time.Sleep(500 * time.Millisecond)
			}
			return false
		})
	}
	connect()
	const on = noteOn + "C0 velocity=64"
	off := offs[0]
	// Named after HIDI, or the computer once the phone has read the name of
	// that.
	got := hear(t, " Bluetooth")
	// play begins a note that is heard. BlueZ may lose a new connection again
	// at once, or get stuck before it asks HIDI for MIDI. It is then made
	// anew, as people do it.
	play := func(what string) {
		t.Helper()
		for range 3 {
			ready := func() bool { return got.connect() && strings.Contains(h.ask("status"), "connected: ") }
			for range 60 {
				if ready() {
					break
				}
				time.Sleep(50 * time.Millisecond)
			}
			key(true)
			if got.comes(on) {
				return
			}
			key(false)
			t.Log("not heard yet:", what)
			p.call(device, "Device1.Disconnect")
			connect()
		}
		t.Fatal("not heard: ", what)
	}
	play("the receiver")
	key(false)
	got.next(t, off)

	// The connection is lost while a note sounds and the key is let go. The
	// end of the note comes when it is back, without pairing again.
	play("a note to lose")
	if err := p.call(device, "Device1.Disconnect"); err != nil {
		t.Fatal(err)
	}
	h.status("the loss", "no receivers connected")
	key(false)
	connect()
	if !got.comes(off) {
		// As above, the connection may be lost again at once.
		t.Log("not heard yet: the end of the note")
		p.call(device, "Device1.Disconnect")
		connect()
		if !got.comes(off) {
			t.Fatal("the end of a note is not heard after the connection was lost")
		}
	}

	// BlueZ is started anew.
	endBluez()
	h.status("the end of BlueZ", "Bluetooth MIDI is unavailable")
	adapters()
	h.status("Bluetooth MIDI again", "Bluetooth MIDI \"HIDI")
	connect()

	// Leaving ends what sounds, and the connection.
	play("the receiver of the new BlueZ")
	h.cmd.Process.Signal(os.Interrupt)
	if !got.comes(off) {
		t.Error("a note sounds on when HIDI is gone")
	}
	eventually(t, "the receiver to leave", func() bool { return !p.is(phoneOfHIDI, "Device1.Connected") })
	h.cmd.Wait()
	key(false)
	h = run(t, settings, env)
	h.status("HIDI again", "Bluetooth MIDI \"HIDI", "Bluetooth Keyboard")
	connect()
	play("the receiver of the new HIDI")
	key(false)

	// A device HIDI does not know is refused as long as it is not asked to
	// pair. This is last: BlueZ tries again and again for a while.
	refused := false
	for range 4 {
		p.call(adapterElse, "Adapter1.RemoveDevice", device)
		p.call(adapterHIDI, "Adapter1.RemoveDevice", phoneOfHIDI)
		eventually(t, "HIDI to be found again", look)
		var e dbus.Error
		err := p.call(device, "Device1.Pair")
		refused = errors.As(err, &e) && e.Name == "org.bluez.Error.AuthenticationFailed"
		time.Sleep(time.Second)
		if p.is(phoneOfHIDI, "Device1.Paired") {
			t.Fatal("anybody can pair")
		}
		if out := h.ask("status"); !strings.Contains(out, "no receivers connected") {
			t.Fatalf("a refused device is a receiver:\n%s", out)
		}
		if refused {
			break
		}
		t.Log("not refused yet:", err)
	}
	if !refused {
		t.Error("a device was not refused")
	}
}
