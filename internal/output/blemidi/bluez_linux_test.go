package blemidi

import (
	"bufio"
	"context"
	"errors"
	"log/slog"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/godbus/dbus/v5"

	"github.com/gethiox/HIDI/internal/midi"
)

const (
	testAdapter = dbus.ObjectPath("/org/bluez/hci0")
	testPhone   = testAdapter + "/dev_F0_F1_F2_F3_F4_01"
	testHeadset = testAdapter + "/dev_F0_F1_F2_F3_F4_02"
)

// fakeBluez answers as BlueZ does, as far as HIDI asks.
type fakeBluez struct {
	t    *testing.T
	conn *dbus.Conn

	mu      sync.Mutex
	all     objects
	app, ad dbus.ObjectPath
	hidi    string // the name of HIDI on the bus
	agent   bool
	sent    []string
	refuse  string            // the method that fails
	turned  bool              // the adapter was turned on
	left    []dbus.ObjectPath // the devices HIDI disconnected
}

// newBus starts a private bus and returns the address of it.
func newBus(t *testing.T) string {
	t.Helper()
	if _, err := exec.LookPath("dbus-daemon"); err != nil {
		t.Skip("no dbus-daemon")
	}
	// Not t.TempDir, whose long names make the address longer than one can be.
	dir, err := os.MkdirTemp("", "bus")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(dir) })
	config := filepath.Join(dir, "bus.conf")
	os.WriteFile(config, []byte(`<!DOCTYPE busconfig PUBLIC "-//freedesktop//DTD D-Bus Bus Configuration 1.0//EN" "http://www.freedesktop.org/standards/dbus/1.0/busconfig.dtd">
<busconfig><type>session</type><listen>unix:dir=`+dir+`</listen>
<policy context="default"><allow send_destination="*" eavesdrop="true"/><allow eavesdrop="true"/><allow own="*"/></policy></busconfig>`), 0o600)
	daemon := exec.Command("dbus-daemon", "--config-file="+config, "--nofork", "--print-address")
	out, _ := daemon.StdoutPipe()
	if err := daemon.Start(); err != nil {
		t.Skip("dbus-daemon does not start:", err)
	}
	t.Cleanup(func() { daemon.Process.Kill(); daemon.Wait() })
	address, err := bufio.NewReader(out).ReadString('\n')
	if err != nil {
		t.Fatal(err)
	}
	return strings.TrimSpace(address)
}

// newFakeBluez has an adapter, if any, and the phones it knows from before.
func newFakeBluez(t *testing.T, address string, adapter map[string]values, phones ...map[string]values) *fakeBluez {
	t.Helper()
	conn, err := dbus.Connect(address)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { conn.Close() })
	f := &fakeBluez{t: t, conn: conn, all: objects{"/org/bluez": {agentManager: {}}}}
	if adapter != nil {
		f.all[testAdapter] = adapter
	}
	for i, phone := range phones {
		f.all[[]dbus.ObjectPath{testPhone, testHeadset}[i]] = phone
	}
	conn.ExportMethodTable(map[string]any{"GetManagedObjects": func() (objects, *dbus.Error) { return f.all, nil }}, "/", objectManager)
	conn.ExportMethodTable(map[string]any{
		"RegisterApplication": func(sender dbus.Sender, path dbus.ObjectPath, _ values) *dbus.Error {
			f.mu.Lock()
			defer f.mu.Unlock()
			f.hidi, f.app = string(sender), path
			return f.answer("RegisterApplication")
		},
		"UnregisterApplication": func(dbus.ObjectPath) *dbus.Error { return nil },
	}, testAdapter, gattManager)
	conn.ExportMethodTable(map[string]any{
		"RegisterAdvertisement": func(path dbus.ObjectPath, _ values) *dbus.Error {
			f.mu.Lock()
			defer f.mu.Unlock()
			f.ad = path
			return f.answer("RegisterAdvertisement")
		},
		"UnregisterAdvertisement": func(dbus.ObjectPath) *dbus.Error { return nil },
	}, testAdapter, adManager)
	conn.ExportMethodTable(map[string]any{
		"Set": func(iface, name string, value dbus.Variant) *dbus.Error {
			f.mu.Lock()
			defer f.mu.Unlock()
			f.turned = iface == adapterIface && name == "Powered" && value.Value() == true
			return f.answer("Set")
		},
	}, testAdapter, propertiesIface)
	for _, path := range []dbus.ObjectPath{testPhone, testHeadset} {
		conn.ExportMethodTable(map[string]any{"Disconnect": func() *dbus.Error {
			f.mu.Lock()
			defer f.mu.Unlock()
			f.left = append(f.left, path)
			return nil
		}}, path, deviceIface)
	}
	allow := func(on bool) *dbus.Error {
		f.mu.Lock()
		defer f.mu.Unlock()
		f.agent = on
		return f.answer("RegisterAgent")
	}
	conn.ExportMethodTable(map[string]any{
		"RegisterAgent":       func(dbus.ObjectPath, string) *dbus.Error { return allow(true) },
		"RequestDefaultAgent": func(dbus.ObjectPath) *dbus.Error { return nil },
		"UnregisterAgent":     func(dbus.ObjectPath) *dbus.Error { return allow(false) },
	}, "/org/bluez", agentManager)
	signals := make(chan *dbus.Signal, 100)
	conn.Signal(signals)
	conn.AddMatchSignal(dbus.WithMatchObjectPath(charPath))
	go func() {
		for signal := range signals {
			if signal.Path != charPath || len(signal.Body) < 2 {
				continue
			}
			packet, _ := signal.Body[1].(map[string]dbus.Variant)["Value"].Value().([]byte)
			f.mu.Lock()
			for _, h := range read(t, packet) {
				m, _ := midi.DecodeBytes([]byte(h.bytes))
				f.sent = append(f.sent, m.String())
			}
			f.mu.Unlock()
		}
	}()
	if _, err := conn.RequestName(bluez, dbus.NameFlagDoNotQueue); err != nil {
		t.Fatal(err)
	}
	return f
}

// answer is that of a method, which may have to fail.
func (f *fakeBluez) answer(method string) *dbus.Error {
	if f.refuse == method {
		return dbus.NewError("org.bluez.Error.Failed", []any{"not today"})
	}
	return nil
}

// device tells of a device what is new.
func (f *fakeBluez) device(changed values) {
	f.conn.Emit(testPhone, propertiesIface+".PropertiesChanged", deviceIface, changed, []string{})
}

// ask calls HIDI, as BlueZ does for a device.
func (f *fakeBluez) ask(path dbus.ObjectPath, method string, args ...any) *dbus.Call {
	f.mu.Lock()
	hidi := f.hidi
	f.mu.Unlock()
	return f.conn.Object(hidi, path).Call(method, 0, args...)
}

func (f *fakeBluez) heard(s string) bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	return slices.Contains(f.sent, s)
}

func (f *fakeBluez) pairs() bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.agent
}

func goodAdapter() map[string]values {
	return map[string]values{adapterIface: {"Powered": dbus.MakeVariant(true)}, gattManager: {}, adManager: {}}
}

// begin runs a session with the bus at the address in place of the system's.
func begin(t *testing.T, address string) *Session {
	t.Helper()
	return beginWith(t, address, Options{Name: "HIDI a machine with a very long näme"})
}

func beginWith(t *testing.T, address string, opts Options) *Session {
	t.Helper()
	bus, again := systemBus, retry
	systemBus, retry = func() (*dbus.Conn, error) { return dbus.Connect(address) }, 20*time.Millisecond
	s := New(opts)
	s.Set(true)
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { defer close(done); s.Run(ctx) }()
	t.Cleanup(func() {
		cancel()
		<-done
		systemBus, retry = bus, again
	})
	return s
}

func await(t *testing.T, what string, ok func() bool) {
	t.Helper()
	for end := time.Now().Add(10 * time.Second); !ok(); time.Sleep(2 * time.Millisecond) {
		if time.Now().After(end) {
			t.Fatal("waited in vain for", what)
		}
	}
}

func TestSession(t *testing.T) {
	address := newBus(t)
	s := begin(t, address)
	await(t, "the missing service", func() bool { return strings.Contains(s.Status().Problem, "is not running") })
	f := newFakeBluez(t, address, goodAdapter())
	await(t, "the service", func() bool { return s.Status().Ready })
	f.mu.Lock()
	if f.app != appPath || f.ad != adPath {
		t.Errorf("registered %q and %q", f.app, f.ad)
	}
	f.mu.Unlock()

	// What BlueZ reads: the service, and what is announced.
	var tree objects
	if err := f.ask(appPath, objectManager+".GetManagedObjects").Store(&tree); err != nil {
		t.Fatal(err)
	}
	if tree[servicePath][serviceIface]["UUID"].Value() != serviceUUID || tree[charPath][charIface]["UUID"].Value() != ioUUID ||
		tree[charPath][charIface]["Service"].Value() != servicePath {
		t.Errorf("the service is %v", tree)
	}
	for _, flag := range tree[charPath][charIface]["Flags"].Value().([]string) {
		if !strings.HasPrefix(flag, "encrypt-") && flag != "write-without-response" {
			t.Errorf("not only for paired devices: %s", flag)
		}
	}
	var ad values
	if err := f.ask(adPath, propertiesIface+".GetAll", adIface).Store(&ad); err != nil {
		t.Fatal(err)
	}
	if ad["LocalName"].Value() != "HIDI a machine with a very lo" || !slices.Equal(ad["ServiceUUIDs"].Value().([]string), []string{serviceUUID}) {
		t.Errorf("announced: %v", ad)
	}

	// A phone pairs once that is allowed.
	if f.pairs() {
		t.Error("anybody can pair")
	}
	s.Pair()
	await(t, "the pairing", f.pairs)
	if err := f.ask(agentPath, agentIface+".RequestAuthorization", testPhone).Err; err != nil {
		t.Error(err)
	}
	f.device(values{"Alias": dbus.MakeVariant("Phone"), "Connected": dbus.MakeVariant(true)})
	f.device(values{"Paired": dbus.MakeVariant(true)})
	await(t, "the end of the pairing", func() bool { return !f.pairs() && s.Status().Pairing.IsZero() })
	note := func(n midi.Note) midi.Message { return midi.NoteOn(0, n, midi.From7(100)) }
	s.Send([]midi.Message{note(60)})
	if len(s.Status().Receivers) > 0 {
		t.Error("a device that did not ask for MIDI is a receiver")
	}
	listen := func() {
		t.Helper()
		var value []byte
		if err := f.ask(charPath, charIface+".ReadValue", values{"device": dbus.MakeVariant(testPhone)}).Store(&value); err != nil || len(value) > 0 {
			t.Errorf("reading gives % x, %v", value, err)
		}
		await(t, "the receiver", func() bool { return slices.Equal(s.Status().Receivers, []string{"Phone"}) })
	}
	listen()
	s.Send([]midi.Message{note(62)})
	await(t, "the note", func() bool { return f.heard(note(62).String()) })
	if f.heard(note(60).String()) {
		t.Error("a note from before arrived")
	}

	// It is lost and comes back.
	f.device(values{"Connected": dbus.MakeVariant(false)})
	await(t, "the loss", func() bool { return len(s.Status().Receivers) == 0 })
	f.device(values{"Connected": dbus.MakeVariant(true)})
	time.Sleep(20 * time.Millisecond)
	if len(s.Status().Receivers) > 0 {
		t.Error("a device that is back is a receiver before it asked for MIDI")
	}
	listen()
	await(t, "the end of the note", func() bool { return f.heard(midi.NoteOff(0, 62, 0).String()) })

	// BlueZ is restarted while a note sounds; turned off, everything is over.
	s.Send([]midi.Message{note(65)})
	await(t, "the note", func() bool { return f.heard(note(65).String()) })
	f.conn.ReleaseName(bluez)
	await(t, "the end of the service", func() bool { return !s.Status().Ready })
	f.conn.RequestName(bluez, dbus.NameFlagDoNotQueue)
	await(t, "the service again", func() bool { return s.Status().Ready })
	f.device(values{"Connected": dbus.MakeVariant(true), "Paired": dbus.MakeVariant(true), "Alias": dbus.MakeVariant("Phone")})
	time.Sleep(20 * time.Millisecond)
	if f.heard(midi.NoteOff(0, 65, 0).String()) {
		t.Error("the note was ended while nobody could hear it")
	}
	listen()
	await(t, "the end of the note", func() bool { return f.heard(midi.NoteOff(0, 65, 0).String()) })
	s.Send([]midi.Message{note(64)})
	s.Set(false)
	await(t, "the last note to end", func() bool { return f.heard(midi.NoteOff(0, 64, 0).String()) })
	await(t, "the end", func() bool { return !s.Status().Ready })
	if s.Pair() {
		t.Error("pairs while it is off")
	}
}

func TestPairingEnds(t *testing.T) {
	address := newBus(t)
	f := newFakeBluez(t, address, goodAdapter())
	s := begin(t, address)
	await(t, "the service", func() bool { return s.Status().Ready })
	s.Pair()
	await(t, "the pairing", f.pairs)
	s.update(func(now *Status) { now.Pairing = time.Now().Add(20 * time.Millisecond) })
	poke(s.changed)
	await(t, "the end of the pairing", func() bool { return !f.pairs() })
	s.Pair()
	await(t, "the pairing again", f.pairs)
	s.Set(false)
	if !s.Status().Pairing.IsZero() {
		t.Error("pairs on after it was turned off")
	}
}

// lines is a log.
type lines struct {
	mu sync.Mutex
	b  strings.Builder
}

func (l *lines) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.b.Write(p)
}

func (l *lines) count(text string) int {
	l.mu.Lock()
	defer l.mu.Unlock()
	return strings.Count(l.b.String(), text)
}

// A device that has forgotten the pairing connects and leaves. The user is
// told what to do, and only when they want to pair.
func TestForgottenPairing(t *testing.T) {
	address, log := newBus(t), &lines{}
	f := newFakeBluez(t, address, goodAdapter(), map[string]values{deviceIface: {"Alias": dbus.MakeVariant("Phone"), "Paired": dbus.MakeVariant(true)}})
	s := beginWith(t, address, Options{Name: "HIDI", Logger: slog.New(slog.NewTextHandler(log, nil))})
	await(t, "the service", func() bool { return s.Status().Ready })
	visit := func() {
		f.device(values{"Connected": dbus.MakeVariant(true)})
		f.device(values{"Connected": dbus.MakeVariant(false)})
	}
	const warning = "bluetoothctl remove F0:F1:F2:F3:F4:01"
	visit()
	time.Sleep(20 * time.Millisecond)
	if log.count(warning) > 0 {
		t.Error("warned though nobody wants to pair")
	}
	s.Pair()
	await(t, "the pairing", f.pairs)
	visit()
	await(t, "the warning", func() bool { return log.count(warning) == 1 })
	if !f.pairs() {
		t.Error("a device that was paired before ended the pairing")
	}
	// Its name is known from before.
	if err := f.ask(charPath, charIface+".ReadValue", values{"device": dbus.MakeVariant(testPhone)}).Err; err != nil {
		t.Fatal(err)
	}
	await(t, "the receiver", func() bool { return slices.Equal(s.Status().Receivers, []string{"Phone"}) })
}

// An adapter that is off is turned on, and one that is taken away is missed
// only if it is the one in use.
func TestAdapters(t *testing.T) {
	address := newBus(t)
	adapter := goodAdapter()
	adapter[adapterIface]["Powered"] = dbus.MakeVariant(false)
	f := newFakeBluez(t, address, adapter)
	var changes atomic.Int32
	s := beginWith(t, address, Options{Name: "HIDI", Changed: func() { changes.Add(1) }})
	await(t, "the service", func() bool { return s.Status().Ready })
	f.mu.Lock()
	if !f.turned {
		t.Error("the adapter stays off")
	}
	f.mu.Unlock()
	if changes.Load() == 0 {
		t.Error("nobody is told that Bluetooth is ready")
	}
	f.conn.Emit("/", objectManager+".InterfacesRemoved", dbus.ObjectPath("/org/bluez/hci7"), []string{adapterIface})
	f.conn.Emit("/", objectManager+".InterfacesRemoved", testAdapter, []string{"org.bluez.Media1"})
	time.Sleep(20 * time.Millisecond)
	if !s.Status().Ready {
		t.Error("another adapter was removed, and HIDI is gone")
	}
	was := changes.Load()
	s.update(func(*Status) {})
	if changes.Load() != was {
		t.Error("told of a change that is none")
	}

	on, off := goodAdapter(), adapter
	for _, c := range []struct {
		first, second map[string]values
		want          dbus.ObjectPath
	}{{on, on, "/org/bluez/hci0"}, {off, on, "/org/bluez/hci1"}, {on, off, "/org/bluez/hci0"}, {off, off, "/org/bluez/hci0"}} {
		if got, err := chooseAdapter(objects{"/org/bluez/hci0": c.first, "/org/bluez/hci1": c.second}); got != c.want || err != nil {
			t.Errorf("chose %s, %v, want %s", got, err, c.want)
		}
	}
}

// When HIDI goes, so do those who take MIDI, and nobody else.
func TestLeaves(t *testing.T) {
	address := newBus(t)
	phone := map[string]values{deviceIface: {"Alias": dbus.MakeVariant("Phone"), "Paired": dbus.MakeVariant(true), "Connected": dbus.MakeVariant(true)}}
	f := newFakeBluez(t, address, goodAdapter(), phone, phone)
	s := begin(t, address)
	await(t, "the service", func() bool { return s.Status().Ready })
	left := func() []dbus.ObjectPath {
		f.mu.Lock()
		defer f.mu.Unlock()
		return slices.Clone(f.left)
	}
	if err := f.ask(charPath, charIface+".ReadValue", values{"device": dbus.MakeVariant(testPhone)}).Err; err != nil {
		t.Fatal(err)
	}
	await(t, "the receiver", func() bool { return len(s.Status().Receivers) == 1 })
	s.Set(false)
	await(t, "the end", func() bool { return len(left()) > 0 && !s.Status().Ready })
	if got := left(); !slices.Equal(got, []dbus.ObjectPath{testPhone}) {
		t.Errorf("disconnected %v", got)
	}
}

// What BlueZ refuses is said, once and not at every try.
func TestRefused(t *testing.T) {
	for method, want := range map[string]string{
		"RegisterApplication":   "registering the MIDI service",
		"RegisterAdvertisement": "announcing over Bluetooth",
		"Set":                   "turning on the Bluetooth adapter",
	} {
		t.Run(method, func(t *testing.T) {
			address, log := newBus(t), &lines{}
			adapter := goodAdapter()
			adapter[adapterIface]["Powered"] = dbus.MakeVariant(false)
			f := newFakeBluez(t, address, adapter)
			f.mu.Lock()
			f.refuse = method
			f.mu.Unlock()
			s := beginWith(t, address, Options{Name: "HIDI", Logger: slog.New(slog.NewTextHandler(log, nil))})
			await(t, "the problem", func() bool {
				p := s.Status().Problem
				return strings.Contains(p, want) && strings.Contains(p, "not today")
			})
			time.Sleep(10 * retry)
			if n := log.count("Bluetooth MIDI unavailable"); n != 1 {
				t.Errorf("said %d times", n)
			}
			f.mu.Lock()
			f.refuse = ""
			f.mu.Unlock()
			await(t, "the service", func() bool { return s.Status().Ready && s.Status().Problem == "" })
		})
	}
	t.Run("RegisterAgent", func(t *testing.T) {
		address := newBus(t)
		f := newFakeBluez(t, address, goodAdapter())
		s := begin(t, address)
		await(t, "the service", func() bool { return s.Status().Ready })
		f.mu.Lock()
		f.refuse = "RegisterAgent"
		f.mu.Unlock()
		s.Pair()
		await(t, "the pairing to be given up", func() bool { return s.Status().Pairing.IsZero() })
	})
}

// A device may ask before HIDI took in that there is one.
func TestAskedFirst(t *testing.T) {
	address := newBus(t)
	f := newFakeBluez(t, address, goodAdapter())
	s := begin(t, address)
	await(t, "the service", func() bool { return s.Status().Ready })
	if err := f.ask(charPath, charIface+".ReadValue", values{"device": dbus.MakeVariant(testPhone)}).Err; err != nil {
		t.Fatal(err)
	}
	await(t, "the receiver", func() bool { return slices.Equal(s.Status().Receivers, []string{"F0:F1:F2:F3:F4:01"}) })
	f.device(values{"Alias": dbus.MakeVariant("Phone")})
	await(t, "its name", func() bool { return slices.Equal(s.Status().Receivers, []string{"Phone"}) })
	f.conn.Emit("/", objectManager+".InterfacesRemoved", testPhone, []string{deviceIface})
	await(t, "its end", func() bool { return len(s.Status().Receivers) == 0 })
	f.conn.Emit("/", objectManager+".InterfacesRemoved", testAdapter, []string{adapterIface})
	await(t, "the lost adapter", func() bool { return strings.Contains(s.Status().Problem, "adapter was removed") })
}

func TestProblems(t *testing.T) {
	off := goodAdapter()
	delete(off, adManager)
	for _, c := range []struct {
		adapter map[string]values
		want    string
	}{
		{nil, "no Bluetooth adapter found"},
		{off, "does not support Bluetooth Low Energy"},
	} {
		t.Run(c.want, func(t *testing.T) {
			address := newBus(t)
			newFakeBluez(t, address, c.adapter)
			s := begin(t, address)
			await(t, c.want, func() bool { return strings.Contains(s.Status().Problem, c.want) })
		})
	}
	bus := systemBus
	defer func() { systemBus = bus }()
	systemBus = func() (*dbus.Conn, error) { return nil, errors.New("no bus here") }
	if err := New(Options{}).serve(t.Context()); err == nil || !strings.Contains(err.Error(), "no bus here") {
		t.Error(err)
	}
}
