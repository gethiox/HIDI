package e2e

import (
	"context"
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
	ctx, cancel := context.WithTimeout(t.Context(), 90*time.Second)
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
		if _, err := winmm.Listen(in.MIDIName, 15*time.Second); err != nil {
			t.Fatal(err)
		}
		if err := client.DeviceCommand(ctx, in.ID, "panic"); err != nil {
			t.Fatal(err)
		}
		select {
		case m := <-winmm.Received():
			t.Logf("%s sent %s", in.MIDIName, m)
		case <-time.After(10 * time.Second):
			t.Fatalf("nothing came from %s", in.MIDIName)
		}
		for quiet := false; !quiet; {
			select {
			case <-winmm.Received():
			case <-time.After(time.Second):
				quiet = true
			}
		}
	}
	panics(device())

	if os.Getenv("HIDI_KILL_MIDISRV") != "" {
		if out, err := exec.Command("taskkill", "/F", "/IM", "midisrv.exe").CombinedOutput(); err != nil {
			t.Fatalf("killing the MIDI service: %v\n%s", err, out)
		}
		time.Sleep(3 * time.Second)
		panics(device())
	}
}
