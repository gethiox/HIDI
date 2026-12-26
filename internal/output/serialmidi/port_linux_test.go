package serialmidi

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/gethiox/HIDI/internal/midi"
	"golang.org/x/sys/unix"
)

// pty returns the two ends of a pseudo terminal, which takes the speed and the
// settings of a serial port: the one a receiver reads and the name of the
// other.
func pty(t *testing.T) (*os.File, string) {
	t.Helper()
	fd, err := unix.Open("/dev/ptmx", unix.O_RDWR|unix.O_NOCTTY|unix.O_NONBLOCK|unix.O_CLOEXEC, 0)
	if err != nil {
		t.Skip("no pseudo terminals:", err)
	}
	f := os.NewFile(uintptr(fd), "ptmx")
	t.Cleanup(func() { f.Close() })
	if err := unix.IoctlSetPointerInt(fd, unix.TIOCSPTLCK, 0); err != nil {
		t.Skip(err)
	}
	n, err := unix.IoctlGetInt(fd, unix.TIOCGPTN)
	if err != nil {
		t.Skip(err)
	}
	return f, fmt.Sprintf("/dev/pts/%d", n)
}

// Every byte goes out as it is, at a speed that is none of the usual ones.
func TestPort(t *testing.T) {
	far, name := pty(t)
	s := New(Options{})
	s.Set(Config{Enabled: true, Port: name})
	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan struct{})
	go func() { defer close(done); s.Run(ctx) }()
	for end := time.Now().Add(5 * time.Second); !s.Status().Ready; time.Sleep(time.Millisecond) {
		if time.Now().After(end) {
			t.Fatalf("the port is not used: %+v", s.Status())
		}
	}
	if now, err := unix.IoctlGetTermios(int(far.Fd()), unix.TCGETS2); err != nil || now.Ospeed != Baud1 || now.Cflag&unix.CSIZE != unix.CS8 {
		t.Errorf("the port is set to %+v, %v", now, err)
	}
	unix.SetNonblock(int(far.Fd()), true)
	// 10, 13, 17, 19 and 3 are changed by a terminal that is not set.
	var want []byte
	var msgs []midi.Message
	for _, v := range []uint8{10, 13, 17, 19, 3, 0, 127} {
		m := midi.ProgramChange(0, v)
		msgs = append(msgs, m)
		want = m.AppendBytes(want)
	}
	s.Send(msgs)
	var got []byte
	buf := make([]byte, 100)
	for end := time.Now().Add(5 * time.Second); len(got) < len(want) && time.Now().Before(end); time.Sleep(time.Millisecond) {
		if n, _ := far.Read(buf); n > 0 {
			got = append(got, buf[:n]...)
		}
	}
	if string(got) != string(want) {
		t.Errorf("got % x, want % x", got, want)
	}
	cancel()
	<-done
}

// A board that stopped to read does not hold HIDI up.
func TestStuckPort(t *testing.T) {
	_, name := pty(t)
	p, err := open(name, Baud2)
	if err != nil {
		t.Fatal(err)
	}
	began := time.Now()
	for err == nil && time.Since(began) < 10*time.Second {
		_, err = p.Write(make([]byte, 1000))
	}
	if err == nil || !strings.Contains(err.Error(), "accepts no data") {
		t.Errorf("writing ended with %v", err)
	}
	p.Close()
	if took := time.Since(began); took > 5*time.Second {
		t.Errorf("it took %v", took)
	}
}

func TestNoPort(t *testing.T) {
	file := filepath.Join(t.TempDir(), "file")
	if err := os.WriteFile(file, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	for name, want := range map[string]string{
		file:              "is not a serial port",
		file + ".missing": "no such file",
		"/dev/null":       "is not a serial port",
	} {
		if p, err := open(name, Baud1); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%s: %v, %v", name, p, err)
		}
	}
}
