package away

import (
	"bufio"
	"context"
	"log/slog"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/godbus/dbus/v5"
	"github.com/godbus/dbus/v5/prop"
)

// fakeLogind answers as logind does, as far as the watcher asks.
type fakeLogind struct {
	mu       sync.Mutex
	inhibits int
	session  dbus.ObjectPath
}

func (f *fakeLogind) GetSessionByPID(pid uint32) (dbus.ObjectPath, *dbus.Error) {
	return f.session, nil
}

func (f *fakeLogind) Inhibit(what, who, why, mode string) (dbus.UnixFD, *dbus.Error) {
	f.mu.Lock()
	f.inhibits++
	f.mu.Unlock()
	r, w, err := os.Pipe()
	if err != nil {
		return 0, dbus.MakeFailedError(err)
	}
	r.Close()
	return dbus.UnixFD(w.Fd()), nil
}

func (f *fakeLogind) count() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.inhibits
}

// A private bus with a logind on it: the watcher follows the session's
// lock and activity, and goes quiet before the system sleeps.
func TestWatchLogind(t *testing.T) {
	if _, err := exec.LookPath("dbus-daemon"); err != nil {
		t.Skip("no dbus-daemon")
	}
	config := filepath.Join(t.TempDir(), "bus.conf")
	os.WriteFile(config, []byte(`<!DOCTYPE busconfig PUBLIC "-//freedesktop//DTD D-Bus Bus Configuration 1.0//EN" "http://www.freedesktop.org/standards/dbus/1.0/busconfig.dtd">
<busconfig><type>session</type><listen>unix:dir=`+filepath.Dir(config)+`</listen>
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
	address = strings.TrimSpace(address)

	server, err := dbus.Connect(address)
	if err != nil {
		t.Fatal(err)
	}
	defer server.Close()
	if reply, err := server.RequestName(login1, 0); err != nil || reply != dbus.RequestNameReplyPrimaryOwner {
		t.Fatal("the name:", reply, err)
	}
	logind := &fakeLogind{session: "/org/freedesktop/login1/session/_31"}
	server.Export(logind, login1Path, login1Manager)
	props, err := prop.Export(server, logind.session, prop.Map{login1Session: {
		"LockedHint": {Value: false, Emit: prop.EmitTrue},
		"Active":     {Value: true, Emit: prop.EmitTrue},
	}})
	if err != nil {
		t.Fatal(err)
	}

	before := systemBus
	systemBus = func() (*dbus.Conn, error) { return dbus.Connect(address) }
	t.Cleanup(func() { systemBus = before })

	events := make(chan string, 32)
	h := Handler{
		Away:  func(why Reason) { events <- "away: " + why.String() },
		Back:  func(Reasons) { events <- "back" },
		Quiet: func() { events <- "quiet" },
	}
	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan error, 1)
	go func() { done <- Watch(ctx, slog.New(slog.DiscardHandler), h) }()
	expect := func(want string) {
		t.Helper()
		select {
		case got := <-events:
			if got != want {
				t.Fatalf("got %q, want %q", got, want)
			}
		case <-time.After(5 * time.Second):
			t.Fatalf("waited in vain for %q", want)
		}
	}
	// The watcher is there once it holds sleep back.
	for deadline := time.Now().Add(5 * time.Second); logind.count() == 0; time.Sleep(5 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatal("the watcher never held sleep back")
		}
	}

	props.SetMust(login1Session, "LockedHint", true)
	expect("away: " + Locked.String())
	props.SetMust(login1Session, "LockedHint", false)
	expect("back")
	props.SetMust(login1Session, "Active", false)
	expect("away: " + Elsewhere.String())
	props.SetMust(login1Session, "Active", true)
	expect("back")

	server.Emit(login1Path, login1Manager+".PrepareForSleep", true)
	expect("away: " + Asleep.String())
	expect("quiet")
	server.Emit(login1Path, login1Manager+".PrepareForSleep", false)
	expect("back")
	// Held back again for the next sleep.
	for deadline := time.Now().Add(5 * time.Second); logind.count() < 2; time.Sleep(5 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatal("sleep was not held back again after waking")
		}
	}
	cancel()
	if err := <-done; err != nil {
		t.Errorf("the watcher ended with %v", err)
	}
}
