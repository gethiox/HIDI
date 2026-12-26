package blemidi

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/godbus/dbus/v5"
)

// The service and its characteristic, as the MIDI Association has them.
const (
	serviceUUID = "03b80e5a-ede8-4b33-a751-6ce34ec4c700"
	ioUUID      = "7772e5db-3868-4112-a1a9-f2669d106bf3"
)

// Names of BlueZ on the system bus.
const (
	bluez           = "org.bluez"
	adapterIface    = "org.bluez.Adapter1"
	deviceIface     = "org.bluez.Device1"
	gattManager     = "org.bluez.GattManager1"
	adManager       = "org.bluez.LEAdvertisingManager1"
	agentManager    = "org.bluez.AgentManager1"
	serviceIface    = "org.bluez.GattService1"
	charIface       = "org.bluez.GattCharacteristic1"
	adIface         = "org.bluez.LEAdvertisement1"
	agentIface      = "org.bluez.Agent1"
	propertiesIface = "org.freedesktop.DBus.Properties"
	objectManager   = "org.freedesktop.DBus.ObjectManager"
)

// Where HIDI's side of it is.
const (
	appPath     = dbus.ObjectPath("/io/github/gethiox/HIDI")
	servicePath = appPath + "/service0"
	charPath    = servicePath + "/char0"
	adPath      = appPath + "/advertisement"
	agentPath   = appPath + "/agent"
)

// systemBus connects to the system bus; the tests give another.
var systemBus = func() (*dbus.Conn, error) { return dbus.ConnectSystemBus() }

type (
	values  = map[string]dbus.Variant
	objects = map[dbus.ObjectPath]map[string]values
)

// serve is a Bluetooth MIDI device until ctx ends or the user turns it off,
// for which it returns nil, or until something fails.
func (s *Session) serve(ctx context.Context) (failed error) {
	conn, err := systemBus()
	if err != nil {
		return fmt.Errorf("connecting to the system bus: %w", err)
	}
	defer conn.Close()
	signals := make(chan *dbus.Signal, 256)
	conn.Signal(signals)
	for _, match := range [][]dbus.MatchOption{
		{dbus.WithMatchSender(bluez), dbus.WithMatchInterface(propertiesIface), dbus.WithMatchMember("PropertiesChanged")},
		{dbus.WithMatchSender(bluez), dbus.WithMatchInterface(objectManager)},
		{dbus.WithMatchInterface("org.freedesktop.DBus"), dbus.WithMatchMember("NameOwnerChanged"), dbus.WithMatchArg(0, bluez)},
	} {
		if err := conn.AddMatchSignal(match...); err != nil {
			return fmt.Errorf("monitoring the Bluetooth service: %w", err)
		}
	}

	var all objects
	call, done := context.WithTimeout(ctx, 5*time.Second)
	err = conn.Object(bluez, "/").CallWithContext(call, objectManager+".GetManagedObjects", 0).Store(&all)
	done()
	if err != nil {
		if e, ok := errors.AsType[dbus.Error](err); ok && (e.Name == "org.freedesktop.DBus.Error.ServiceUnknown" || e.Name == "org.freedesktop.DBus.Error.NameHasNoOwner") {
			return errors.New("the Bluetooth service (bluetoothd) is not running")
		}
		return fmt.Errorf("the Bluetooth service does not answer: %w", err)
	}
	adapter, err := chooseAdapter(all)
	if err != nil {
		return err
	}
	b := &device{Session: s, conn: conn, adapter: adapter, known: map[dbus.ObjectPath]*remote{}}
	for path, ifaces := range all {
		if d, ok := ifaces[deviceIface]; ok && strings.HasPrefix(string(path), string(adapter)+"/") {
			b.learn(path, d)
		}
	}
	if err := b.register(ctx, all[adapter][adapterIface]); err != nil {
		return err
	}
	defer b.unregister()
	writing, stop := context.WithCancel(context.Background())
	written := make(chan struct{})
	go func() { defer close(written); s.write(writing, b.notify) }()
	defer func() {
		if failed != nil {
			// Nothing gets out any more: what sounds is ended later.
			s.listen(false)
		}
		stop()
		select {
		case <-written:
			time.Sleep(lastWords)
		case <-time.After(time.Second):
		}
		s.listen(false)
	}()
	s.log.Info("Bluetooth MIDI enabled", "name", s.opts.Name, "adapter", strings.TrimPrefix(string(adapter), "/org/bluez/"))
	s.update(func(now *Status) { now.Ready, now.Problem = true, "" })

	for {
		until := s.Status().Pairing
		if !until.IsZero() && !time.Now().Before(until) {
			s.update(func(now *Status) {
				if now.Pairing.Equal(until) {
					now.Pairing = time.Time{}
				}
			})
			continue
		}
		if err := b.allowPairing(!until.IsZero()); err != nil {
			s.log.Error("failed to allow pairing", "error", err)
			s.update(func(now *Status) { now.Pairing = time.Time{} })
			continue
		}
		var late <-chan time.Time
		if !until.IsZero() {
			late = time.After(time.Until(until))
		}
		select {
		case <-ctx.Done():
			return nil
		case <-s.changed:
			if !s.Status().Enabled {
				s.log.Info("Bluetooth MIDI disabled")
				return nil
			}
		case <-late:
		case signal, ok := <-signals:
			if !ok {
				return errors.New("the connection to the system bus was lost")
			}
			if err := b.signal(signal); err != nil {
				return err
			}
		}
	}
}

// chooseAdapter returns the adapter that is on, or else the first, of those
// that can be a peripheral.
func chooseAdapter(all objects) (dbus.ObjectPath, error) {
	var can []dbus.ObjectPath
	any := false
	for path, ifaces := range all {
		if _, ok := ifaces[adapterIface]; !ok {
			continue
		}
		any = true
		_, gatt := ifaces[gattManager]
		_, ads := ifaces[adManager]
		if gatt && ads {
			can = append(can, path)
		}
	}
	switch {
	case !any:
		return "", errors.New("no Bluetooth adapter found")
	case len(can) == 0:
		return "", errors.New("the Bluetooth adapter does not support Bluetooth Low Energy devices")
	}
	on := func(p dbus.ObjectPath) int {
		if powered, _ := all[p][adapterIface]["Powered"].Value().(bool); powered {
			return 0
		}
		return 1
	}
	return slices.MinFunc(can, func(a, b dbus.ObjectPath) int { return cmp.Or(on(a)-on(b), cmp.Compare(a, b)) }), nil
}

// device is what HIDI is to BlueZ while it runs.
type device struct {
	*Session
	conn    *dbus.Conn
	adapter dbus.ObjectPath
	pairing bool // the agent is registered

	mu    sync.Mutex
	known map[dbus.ObjectPath]*remote
}

// remote is another device, as far as BlueZ told about it.
type remote struct {
	name              string
	connected, paired bool
	// ours says that it asked for MIDI since it connected. A keyboard or a
	// headset of this machine is connected as well.
	ours bool
}

// addressOf returns the address of a device, which its path ends with:
// /org/bluez/hci0/dev_00_11_22_33_44_55.
func addressOf(path dbus.ObjectPath) string {
	_, address, _ := strings.Cut(string(path), "/dev_")
	return strings.ReplaceAll(address, "_", ":")
}

// learn takes over what is new about a device.
func (d *device) learn(path dbus.ObjectPath, changed values) (paired bool) {
	d.mu.Lock()
	defer d.mu.Unlock()
	r := d.known[path]
	if r == nil {
		r = &remote{name: addressOf(path)}
		d.known[path] = r
	}
	if name, ok := changed["Alias"].Value().(string); ok {
		r.name = name
	}
	if now, ok := changed["Connected"].Value().(bool); ok {
		if r.connected = now; !now {
			r.ours = false
		}
	}
	if now, ok := changed["Paired"].Value().(bool); ok {
		paired = now && !r.paired
		r.paired = now
	}
	return paired
}

// asked notes that a device asked for MIDI: every receiver has to read the
// characteristic once it is connected. When it begins to listen would be of
// less use: BlueZ remembers that of a paired device and does not tell again.
func (d *device) asked(options values) {
	path, ok := options["device"].Value().(dbus.ObjectPath)
	if !ok {
		return
	}
	d.mu.Lock()
	r := d.known[path]
	if r == nil {
		// What BlueZ says about the device is still to be read.
		r = &remote{name: addressOf(path)}
		d.known[path] = r
	}
	isNew, name := !r.ours, r.name
	r.ours, r.connected = true, true
	d.mu.Unlock()
	if isNew {
		d.log.Info("Bluetooth MIDI receiver connected", "receiver", name)
		d.show()
	}
}

// show puts the names of those who are connected into the status, and begins
// or ends the sending to them.
func (d *device) show() {
	var names []string
	d.mu.Lock()
	for _, r := range d.known {
		if r.connected && r.ours {
			names = append(names, r.name)
		}
	}
	d.mu.Unlock()
	slices.Sort(names)
	d.listen(len(names) > 0)
	d.update(func(now *Status) { now.Receivers = names })
}

// signal takes what BlueZ tells. An error means that all begins anew.
func (d *device) signal(signal *dbus.Signal) error {
	switch signal.Name {
	case "org.freedesktop.DBus.NameOwnerChanged":
		return errors.New("the Bluetooth service was restarted")
	case objectManager + ".InterfacesRemoved":
		var path dbus.ObjectPath
		var ifaces []string
		if dbus.Store(signal.Body, &path, &ifaces) != nil {
			return nil
		}
		if path == d.adapter && slices.Contains(ifaces, adapterIface) {
			return errors.New("the Bluetooth adapter was removed")
		}
		if slices.Contains(ifaces, deviceIface) {
			d.mu.Lock()
			delete(d.known, path)
			d.mu.Unlock()
			d.show()
		}
	case objectManager + ".InterfacesAdded":
		var path dbus.ObjectPath
		var ifaces map[string]values
		if dbus.Store(signal.Body, &path, &ifaces) == nil && ifaces[deviceIface] != nil && strings.HasPrefix(string(path), string(d.adapter)+"/") {
			d.device(path, ifaces[deviceIface])
		}
	case propertiesIface + ".PropertiesChanged":
		var iface string
		var changed values
		var gone []string
		if dbus.Store(signal.Body, &iface, &changed, &gone) != nil {
			return nil
		}
		switch {
		case iface == adapterIface && signal.Path == d.adapter:
			if on, ok := changed["Powered"].Value().(bool); ok && !on {
				return errors.New("the Bluetooth adapter was turned off")
			}
		case iface == deviceIface && strings.HasPrefix(string(signal.Path), string(d.adapter)+"/"):
			d.device(signal.Path, changed)
		}
	}
	return nil
}

func (d *device) device(path dbus.ObjectPath, changed values) {
	d.mu.Lock()
	before := remote{}
	if r := d.known[path]; r != nil {
		before = *r
	}
	d.mu.Unlock()
	paired := d.learn(path, changed)
	d.mu.Lock()
	now := *d.known[path]
	d.mu.Unlock()
	switch {
	case before.ours && !now.ours:
		d.log.Info("Bluetooth MIDI receiver disconnected", "receiver", now.name)
	case d.pairing && before.paired && before.connected && !now.connected:
		// BlueZ does not pair a device again that it knows.
		d.log.Warn("a paired Bluetooth device left without asking for MIDI; if it has forgotten this computer, remove it here as well and pair again",
			"device", now.name, "command", "bluetoothctl remove "+addressOf(path))
	}
	if paired && d.pairing {
		// The user asked for one, and has it.
		d.log.Info("Bluetooth device paired", "device", now.name)
		d.update(func(s *Status) { s.Pairing = time.Time{} })
	}
	d.show()
}

// register makes HIDI a MIDI device others can find.
func (d *device) register(ctx context.Context, adapter values) error {
	bus := d.conn.Object(bluez, d.adapter)
	call := func(method string, args ...any) error {
		ctx, done := context.WithTimeout(ctx, 10*time.Second)
		defer done()
		return bus.CallWithContext(ctx, method, 0, args...).Err
	}
	if on, _ := adapter["Powered"].Value().(bool); !on {
		if err := call(propertiesIface+".Set", adapterIface, "Powered", dbus.MakeVariant(true)); err != nil {
			return fmt.Errorf("turning on the Bluetooth adapter: %w", err)
		}
	}
	// Whoever is not paired can neither read nor listen.
	flags := []string{"encrypt-read", "write-without-response", "encrypt-write", "encrypt-notify"}
	tree := objects{
		servicePath: {serviceIface: {"UUID": dbus.MakeVariant(serviceUUID), "Primary": dbus.MakeVariant(true)}},
		charPath:    {charIface: {"UUID": dbus.MakeVariant(ioUUID), "Service": dbus.MakeVariant(servicePath), "Flags": dbus.MakeVariant(flags)}},
	}
	d.conn.ExportMethodTable(map[string]any{"GetManagedObjects": func() (objects, *dbus.Error) { return tree, nil }}, appPath, objectManager)
	for path, ifaces := range tree {
		export(d.conn, path, ifaces)
	}
	d.conn.ExportMethodTable(map[string]any{
		"ReadValue": func(options values) ([]byte, *dbus.Error) {
			d.asked(options)
			return []byte{}, nil // so the specification wants it
		},
		"WriteValue":  func([]byte, values) *dbus.Error { return nil },
		"StartNotify": func() *dbus.Error { return nil },
		"StopNotify":  func() *dbus.Error { return nil },
	}, charPath, charIface)
	if err := call(gattManager+".RegisterApplication", appPath, values{}); err != nil {
		return fmt.Errorf("registering the MIDI service: %w", err)
	}
	ad := values{
		"Type": dbus.MakeVariant("peripheral"), "ServiceUUIDs": dbus.MakeVariant([]string{serviceUUID}),
		"LocalName": dbus.MakeVariant(shortName(d.opts.Name)), "Discoverable": dbus.MakeVariant(true),
	}
	export(d.conn, adPath, map[string]values{adIface: ad})
	d.conn.ExportMethodTable(map[string]any{"Release": func() *dbus.Error { return nil }}, adPath, adIface)
	if err := call(adManager+".RegisterAdvertisement", adPath, values{}); err != nil {
		return fmt.Errorf("announcing over Bluetooth: %w", err)
	}
	return nil
}

// export answers for the properties of an object, which never change.
func export(conn *dbus.Conn, path dbus.ObjectPath, ifaces map[string]values) {
	conn.ExportMethodTable(map[string]any{
		"GetAll": func(iface string) (values, *dbus.Error) { return maps.Clone(ifaces[iface]), nil },
		"Get": func(iface, name string) (dbus.Variant, *dbus.Error) {
			if v, ok := ifaces[iface][name]; ok {
				return v, nil
			}
			return dbus.Variant{}, dbus.NewError("org.freedesktop.DBus.Error.UnknownProperty", nil)
		},
	}, path, propertiesIface)
}

// lastWords is how long the last packets have to reach those who listen,
// before BlueZ is told that the service is gone.
const lastWords = 100 * time.Millisecond

// unregister has HIDI go as a device that is turned off does: those who take
// MIDI are disconnected. One that stayed connected would find the MIDI again
// when HIDI is back, but not all listen to it then, BlueZ for one.
func (d *device) unregister() {
	d.allowPairing(false)
	ctx, done := context.WithTimeout(context.Background(), 2*time.Second)
	defer done()
	bus := d.conn.Object(bluez, d.adapter)
	bus.CallWithContext(ctx, adManager+".UnregisterAdvertisement", 0, adPath)
	bus.CallWithContext(ctx, gattManager+".UnregisterApplication", 0, appPath)
	d.mu.Lock()
	defer d.mu.Unlock()
	for path, r := range d.known {
		if r.connected && r.ours {
			// This takes BlueZ two seconds, longer than HIDI has to stop.
			d.conn.Object(bluez, path).Go(deviceIface+".Disconnect", dbus.FlagNoReplyExpected, nil)
		}
	}
}

// notify sends a packet to every device that listens.
func (d *device) notify(packet []byte) error {
	return d.conn.Emit(charPath, propertiesIface+".PropertiesChanged", charIface, values{"Value": dbus.MakeVariant(packet)}, []string{})
}

// shortName fits a name into what is announced, 31 bytes with two for what it
// is.
func shortName(name string) string {
	for len(name) > 29 {
		_, size := utf8.DecodeLastRuneInString(name)
		name = name[:len(name)-size]
	}
	return name
}

// allowPairing registers the agent that says yes to new devices, or takes it
// back. BlueZ refuses to pair while there is none, unless the desktop has one,
// which then asks the user.
func (d *device) allowPairing(allow bool) error {
	if allow == d.pairing {
		return nil
	}
	ctx, done := context.WithTimeout(context.Background(), 5*time.Second)
	defer done()
	manager := d.conn.Object(bluez, "/org/bluez")
	if !allow {
		d.pairing = false
		d.log.Info("Bluetooth pairing closed")
		return manager.CallWithContext(ctx, agentManager+".UnregisterAgent", 0, agentPath).Err
	}
	yes := func(dbus.ObjectPath) *dbus.Error { return nil }
	d.conn.ExportMethodTable(map[string]any{
		"Release": func() *dbus.Error { return nil }, "Cancel": func() *dbus.Error { return nil },
		"RequestAuthorization": yes,
		"RequestConfirmation":  func(dbus.ObjectPath, uint32) *dbus.Error { return nil },
		"AuthorizeService":     func(dbus.ObjectPath, string) *dbus.Error { return nil },
	}, agentPath, agentIface)
	if err := manager.CallWithContext(ctx, agentManager+".RegisterAgent", 0, agentPath, "NoInputNoOutput").Err; err != nil {
		return err
	}
	d.pairing = true
	if err := manager.CallWithContext(ctx, agentManager+".RequestDefaultAgent", 0, agentPath).Err; err != nil {
		return err
	}
	d.log.Info("Bluetooth pairing allowed", "minutes", int(PairingTime.Minutes()))
	return nil
}
