package e2e

import (
	"bufio"
	"context"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/gethiox/HIDI/internal/ipc"
	"github.com/gethiox/HIDI/internal/output/winmidi/winmm"
)

// TestWindows runs HIDI on a Windows with MIDI Services and hears it as
// other programs do. Windows says of every key press that a program makes
// that it is one, and HIDI plays none of those, so what is sent here is the
// panic command, which the window can give as well.
//
// With HIDI_KILL_MIDISRV the MIDI service of Windows is killed while HIDI
// runs, which takes an administrator and silences every program: HIDI makes
// its device anew.
func TestWindows(t *testing.T) {
	binary := os.Getenv("HIDI_E2E_BINARY")
	if binary == "" {
		t.Skip("HIDI_E2E_BINARY is not set")
	}
	socket := filepath.Join(t.TempDir(), "s")
	hidi := exec.Command(binary, "run", "-v", "--on", "--no-color", "--no-pony", "--config", "", "--socket", socket)
	var log struct {
		sync.Mutex
		strings.Builder
	}
	read, write := io.Pipe()
	hidi.Stdout, hidi.Stderr = write, write
	go func() {
		buf := make([]byte, 4096)
		for {
			n, err := read.Read(buf)
			log.Lock()
			log.Write(buf[:n])
			log.Unlock()
			if err != nil {
				return
			}
		}
	}()
	if err := hidi.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		hidi.Process.Kill()
		hidi.Wait()
		if t.Failed() {
			log.Lock()
			t.Logf("the log of hidi:\n%s", log.String())
			log.Unlock()
		}
	})

	client := ipc.NewClient(socket)
	ctx, cancel := context.WithTimeout(t.Context(), 150*time.Second)
	defer cancel()
	// device waits for an instrument that plays.
	device := func() ipc.Instrument {
		t.Helper()
		for ; ; time.Sleep(100 * time.Millisecond) {
			s, err := client.Status(ctx)
			if ctx.Err() != nil {
				t.Fatalf("no instrument plays: %+v, %v", s, err)
			}
			for _, in := range s.Instruments {
				if in.MIDIName != "" {
					return in
				}
			}
		}
	}
	panics := func(in ipc.Instrument) {
		t.Helper()
		// A program that listens does not outlive the MIDI service, so
		// each time it is another one.
		// (Without a time limit Go would take it for deadlocked, as it does
		// not know that Windows is going to call.)
		listener := exec.CommandContext(ctx, os.Args[0], "-test.run=^TestListen$", "-test.timeout=2m")
		listener.Stderr = os.Stderr
		listener.Env = append(os.Environ(), listenTo+"="+in.MIDIName)
		out, err := listener.StdoutPipe()
		if err != nil {
			t.Fatal(err)
		}
		if err := listener.Start(); err != nil {
			t.Fatal(err)
		}
		defer func() { listener.Process.Kill(); listener.Wait() }()
		lines := make(chan string, 100)
		go func() {
			defer close(lines)
			for s := bufio.NewScanner(out); s.Scan(); {
				lines <- s.Text()
			}
		}()
		if line := <-lines; line != "listening" {
			t.Fatalf("%s cannot be listened to: %s", in.MIDIName, line)
		}
		if err := client.DeviceCommand(ctx, in.ID, "panic"); err != nil {
			t.Fatal(err)
		}
		select {
		case m, ok := <-lines:
			if !ok || len(m) != len("80 00 00") {
				t.Fatalf("listening to %s ended: %q", in.MIDIName, m)
			}
			t.Logf("%s sent %s", in.MIDIName, m)
		case <-time.After(10 * time.Second):
			t.Fatalf("nothing came from %s", in.MIDIName)
		}
	}
	panics(device())

	if os.Getenv("HIDI_KILL_MIDISRV") != "" {
		if out, err := exec.Command("taskkill", "/F", "/IM", "midisrv.exe").CombinedOutput(); err != nil {
			t.Fatalf("killing the MIDI service: %v\n%s", err, out)
		}
		for logged := false; !logged; time.Sleep(100 * time.Millisecond) {
			if ctx.Err() != nil {
				t.Fatal("HIDI did not restore its MIDI device")
			}
			log.Lock()
			logged = strings.Contains(log.String(), "MIDI device restored")
			log.Unlock()
		}
		panics(device())
	}
}

// listenTo is the variable that has the test program be one that listens
// to the MIDI device of that name.
const listenTo = "HIDI_LISTEN_TO"

// TestListen prints what comes from a MIDI device, for [TestWindows].
func TestListen(t *testing.T) {
	name := os.Getenv(listenTo)
	if name == "" {
		t.Skip("part of TestWindows")
	}
	if _, err := winmm.Listen(name, 15*time.Second); err != nil {
		fmt.Println(err)
		return
	}
	fmt.Println("listening")
	for m := range winmm.Received() {
		fmt.Println(m)
	}
}
