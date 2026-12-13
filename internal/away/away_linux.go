package away

import (
	"context"
	"fmt"
	"os"

	"github.com/godbus/dbus/v5"
)

// The names of systemd-logind on the system bus, which elogind shares.
const (
	login1        = "org.freedesktop.login1"
	login1Path    = dbus.ObjectPath("/org/freedesktop/login1")
	login1Manager = "org.freedesktop.login1.Manager"
	login1Session = "org.freedesktop.login1.Session"
	login1User    = "org.freedesktop.login1.User"
	properties    = "org.freedesktop.DBus.Properties"
)

// systemBus connects to the system bus; the tests give another.
var systemBus = func() (*dbus.Conn, error) { return dbus.ConnectSystemBus() }

// watch follows the session HIDI runs in through logind: its LockedHint
// and Active, and the system's PrepareForSleep, which it holds back with
// a delay inhibitor until HIDI is quiet.
func watch(ctx context.Context, t *tracker) error {
	conn, err := systemBus()
	if err != nil {
		return fmt.Errorf("the system bus: %w", err)
	}
	defer conn.Close()
	manager := conn.Object(login1, login1Path)
	path, err := ownSession(conn)
	if err != nil {
		return err
	}
	session := conn.Object(login1, path)

	signals := make(chan *dbus.Signal, 16)
	conn.Signal(signals)
	defer conn.RemoveSignal(signals)
	if err := conn.AddMatchSignal(dbus.WithMatchObjectPath(path), dbus.WithMatchInterface(properties), dbus.WithMatchMember("PropertiesChanged")); err != nil {
		return fmt.Errorf("following the session: %w", err)
	}
	if err := conn.AddMatchSignal(dbus.WithMatchObjectPath(login1Path), dbus.WithMatchInterface(login1Manager), dbus.WithMatchMember("PrepareForSleep")); err != nil {
		return fmt.Errorf("following sleep: %w", err)
	}

	// The session as it is now; then what changes.
	read := func() {
		if v, err := session.GetProperty(login1Session + ".LockedHint"); err == nil {
			if locked, ok := v.Value().(bool); ok {
				t.set(Locked, locked)
			}
		}
		if v, err := session.GetProperty(login1Session + ".Active"); err == nil {
			if active, ok := v.Value().(bool); ok {
				t.set(Elsewhere, !active)
			}
		}
	}
	read()

	// While HIDI holds this, the system waits before it sleeps, for as
	// long as logind allows (InhibitDelayMaxSec, 5 seconds as it comes).
	inhibitor := -1
	inhibit := func() {
		var fd dbus.UnixFD
		err := manager.Call(login1Manager+".Inhibit", 0, "sleep", "HIDI", "Silencing the instruments and setting the keyboard lights", "delay").Store(&fd)
		if err != nil {
			t.log.Debug("HIDI cannot hold sleep back; it goes quiet as the system sleeps, as far as it can", "error", err)
			return
		}
		inhibitor = int(fd)
	}
	release := func() {
		if inhibitor >= 0 {
			os.NewFile(uintptr(inhibitor), "inhibitor").Close()
			inhibitor = -1
		}
	}
	defer release()
	inhibit()

	for {
		select {
		case <-ctx.Done():
			return nil
		case s, ok := <-signals:
			if !ok {
				return fmt.Errorf("the connection to the system bus ended")
			}
			switch s.Name {
			case properties + ".PropertiesChanged":
				if s.Path != path || len(s.Body) < 1 {
					continue
				}
				if iface, _ := s.Body[0].(string); iface == login1Session {
					read()
				}
			case login1Manager + ".PrepareForSleep":
				if len(s.Body) < 1 {
					continue
				}
				sleeping, _ := s.Body[0].(bool)
				t.set(Asleep, sleeping)
				if sleeping {
					release() // quiet: the system may sleep
				} else {
					inhibit() // for the next time
				}
			}
		}
	}
}

// ownSession finds the logind session HIDI runs in: the session of its
// process, or, for a program started outside of one, such as by the
// user's service manager, the session the user has the screen with.
func ownSession(conn *dbus.Conn) (dbus.ObjectPath, error) {
	manager := conn.Object(login1, login1Path)
	var path dbus.ObjectPath
	if err := manager.Call(login1Manager+".GetSessionByPID", 0, uint32(os.Getpid())).Store(&path); err == nil {
		return path, nil
	}
	var user dbus.ObjectPath
	if err := manager.Call(login1Manager+".GetUser", 0, uint32(os.Getuid())).Store(&user); err != nil {
		return "", fmt.Errorf("logind does not know the user: %w", err)
	}
	v, err := conn.Object(login1, user).GetProperty(login1User + ".Display")
	if err != nil {
		return "", fmt.Errorf("the user's session: %w", err)
	}
	// Display is (so): the session's name and its path; an empty name
	// for a user without a session on a screen.
	display, _ := v.Value().([]any)
	if len(display) != 2 {
		return "", fmt.Errorf("the user's session is given as %v", v)
	}
	id, _ := display[0].(string)
	path, _ = display[1].(dbus.ObjectPath)
	if id == "" || path == "" {
		return "", fmt.Errorf("the user has no session on a screen")
	}
	return path, nil
}
