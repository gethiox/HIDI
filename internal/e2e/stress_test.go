//go:build linux

package e2e

import (
	"context"
	"fmt"
	"math/rand"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/gethiox/HIDI/internal/input/evdev/uinput"
	"github.com/gethiox/HIDI/internal/ipc"
	"github.com/gethiox/HIDI/internal/midi"
	"github.com/gethiox/HIDI/internal/output/alsaseq"
)

// testTime is how long a test goes on that has no end of its own: usual,
// or as many seconds as HIDI_TEST_SECONDS says.
func testTime(usual time.Duration) time.Duration {
	if n, err := strconv.Atoi(os.Getenv("HIDI_TEST_SECONDS")); err == nil {
		return time.Duration(n) * time.Second
	}
	return usual
}

// listener hears one MIDI device of HIDI, in its every appearance, and
// keeps which notes sound.
type listener struct {
	name string
	in   *alsaseq.Input

	mu    sync.Mutex
	at    string // the source it is connected to; "" for none
	on    map[string]bool
	heard int
}

func listen(t *testing.T, name string) *listener {
	t.Helper()
	in, err := alsaseq.OpenInput("listener " + name)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { in.Close() })
	l := &listener{name: name, in: in, on: map[string]bool{}}
	go func() {
		for {
			msgs, err := in.Read(nil)
			if err != nil {
				return
			}
			l.mu.Lock()
			for _, m := range msgs {
				l.heard++
				note := fmt.Sprint(m.Channel+1, "/", midi.Note(m.Index))
				switch m.Kind {
				case midi.KindNoteOn:
					l.on[note] = true
				case midi.KindNoteOff:
					delete(l.on, note)
				}
			}
			l.mu.Unlock()
		}
	}()
	return l
}

func (l *listener) sounding() string {
	l.mu.Lock()
	defer l.mu.Unlock()
	if len(l.on) == 0 {
		return ""
	}
	return fmt.Sprint(l.on)
}

// follow connects to the device, if it is there anew. A device that went
// must have ended its notes before.
func (l *listener) follow(t *testing.T) {
	t.Helper()
	source, _ := findSource(t, l.name)
	l.mu.Lock()
	was := l.at
	l.at = source
	l.mu.Unlock()
	if source == was {
		return
	}
	if was != "" {
		time.Sleep(20 * time.Millisecond) // for what is on its way
		if stuck := l.sounding(); stuck != "" {
			t.Errorf("%s went away with notes sounding: %s", l.name, stuck)
		}
		l.mu.Lock()
		clear(l.on)
		l.mu.Unlock()
	}
	if source != "" {
		l.in.Connect(source) // gone again at once: next time
	}
}

// use is what a process takes of the system.
type use struct{ files, threads, kilobytes int }

func useOf(t *testing.T, pid int) (u use) {
	t.Helper()
	files, err := os.ReadDir(fmt.Sprintf("/proc/%d/fd", pid))
	if err != nil {
		t.Fatalf("HIDI is gone: %v", err)
	}
	u.files = len(files)
	status, _ := os.ReadFile(fmt.Sprintf("/proc/%d/status", pid))
	for line := range strings.Lines(string(status)) {
		fmt.Sscanf(line, "Threads: %d", &u.threads)
		fmt.Sscanf(line, "VmRSS: %d", &u.kilobytes)
	}
	return u
}

// TestStressHIDI does to a HIDI that runs whatever a user can, at random
// and faster than any user: it plays, plugs and unplugs keyboards, turns
// HIDI and single devices off and on, and changes profiles and settings,
// some of them to nonsense. In between and in the end no note may be left
// sounding, and HIDI may not hold on to more and more of the system.
func TestStressHIDI(t *testing.T) {
	binary := binaryOf(t)
	home := t.TempDir()
	root := filepath.Join(home, "HIDI")
	client := ipc.NewClient(filepath.Join(home, "s"))
	ctx := context.Background()
	var log syncBuffer
	hidi := exec.Command(binary, "run", "--on", "--no-color", "--config", root, "--socket", filepath.Join(home, "s"))
	hidi.Env = append(os.Environ(), "HOME="+home, "XDG_STATE_HOME="+filepath.Join(home, "state"))
	hidi.Stdout, hidi.Stderr = &log, &log
	if err := hidi.Start(); err != nil {
		t.Fatal(err)
	}
	exited := make(chan error, 1)
	go func() { exited <- hidi.Wait() }()
	t.Cleanup(func() {
		hidi.Process.Kill()
		if text := log.String(); t.Failed() {
			t.Logf("the end of the log of hidi run:\n%s", text[max(0, len(text)-20000):])
		}
	})
	eventually(t, "HIDI to answer", func() bool { _, err := client.Status(ctx); return err == nil })

	const boards = 3
	names := [boards]string{}
	kbds, listeners := [boards]*uinput.Device{}, [boards]*listener{}
	plug := func(i int) { kbds[i] = newKeyboard(t, names[i], uint16(0x0f00+i)) }
	for i := range boards {
		names[i] = fmt.Sprint("Stress ", i)
		listeners[i] = listen(t, "HIDI "+names[i])
		plug(i)
	}
	follow := func() {
		for _, l := range listeners {
			l.follow(t)
		}
	}
	// quiet lets go of everything and checks that nothing sounds.
	quiet := func(when string) {
		t.Helper()
		for i := range boards {
			if kbds[i] == nil {
				plug(i)
			}
			for code := range uint16(119) {
				kbds[i].Key(code+1, false)
			}
		}
		eventually(t, "every device "+when, func() bool {
			client.SetActive(ctx, true)
			s, err := client.Status(ctx)
			follow()
			there := 0
			for _, in := range s.Instruments {
				if slices.Contains(names[:], in.Name) {
					there++
				}
			}
			return err == nil && there == boards
		})
		eventually(t, "every note to end "+when, func() bool {
			for _, l := range listeners {
				if l.sounding() != "" {
					return false
				}
			}
			return true
		})
	}

	seed := time.Now().UnixNano()
	rng := rand.New(rand.NewSource(seed))
	t.Logf("seed %d", seed)
	factory, err := os.ReadFile(filepath.Join(root, "profiles", "factory", "keyboard.toml"))
	if err != nil {
		t.Fatal(err)
	}
	usual, err := os.ReadFile(filepath.Join(root, "settings.toml"))
	if err != nil {
		t.Fatal(err)
	}
	mine := filepath.Join(root, "profiles", "user", "stress.toml")
	os.MkdirAll(filepath.Dir(mine), 0o755)
	// Only the keys of the two rows that play in the factory profile, and the
	// commands of the row above.
	keys := []uint16{44, 45, 46, 47, 48, 49, 50, 30, 31, 32, 33, 34, 35, 59, 60, 61, 62, 63, 64, 65, 66}
	const rounds = 5
	var usage [rounds]use
	steps := 0
	for round := range rounds {
		follow()
		for end := time.Now().Add(testTime(10*time.Second) / rounds); time.Now().Before(end); steps++ {
			i := rng.Intn(boards)
			n := rng.Intn(200)
			switch {
			case n < 2:
				if kbds[i] != nil {
					kbds[i].Close()
					kbds[i] = nil
				} else {
					plug(i)
				}
			case n < 4:
				client.Toggle(ctx)
			case n < 5:
				if kbds[i] != nil {
					kbds[i].Key(keyCapsLock, true)
					kbds[i].Key(keyCapsLock, false)
				}
			case n < 9:
				// Whatever is off plays again soon.
				s, err := client.Status(ctx)
				if err != nil {
					t.Fatalf("HIDI does not answer: %v", err)
				}
				if !s.Active {
					client.SetActive(ctx, true)
				}
				for _, in := range s.Instruments {
					if in.Off || rng.Intn(8) == 0 {
						client.ToggleDevice(ctx, in.ID)
					}
				}
			case n < 11:
				text := strings.Replace(string(factory), `KEY_Z = "C0"`, fmt.Sprintf(`KEY_Z = "C%d"`, rng.Intn(8)), 1)
				switch rng.Intn(4) {
				case 0:
					text = text[:rng.Intn(len(text))] // cut off
				case 1:
					os.Remove(mine)
					continue
				}
				os.WriteFile(mine, []byte(text), 0o644)
				client.Reload(ctx)
			case n < 13:
				text := string(usual)
				for _, name := range []string{"reset_pitch_bend", "reset_controllers", "toggle_tap", "grab_keyboards"} {
					if rng.Intn(2) == 0 {
						text = strings.Replace(text, name+" = true", name+" = false", 1)
					} else {
						text = strings.Replace(text, name+" = false", name+" = true", 1)
					}
				}
				if rng.Intn(4) == 0 {
					text = "nonsense"
				}
				client.TrySettings(ctx, text)
			case n < 20:
				time.Sleep(time.Duration(rng.Intn(5)) * time.Millisecond)
				follow()
			default:
				if kbds[i] != nil {
					kbds[i].Key(keys[rng.Intn(len(keys))], rng.Intn(2) == 0)
				}
			}
			if n < 13 && rng.Intn(4) > 0 {
				// HIDI takes a keyboard only once no key is held, so
				// mostly the hands leave the keys after a change.
				for _, kbd := range kbds {
					for _, code := range keys {
						if kbd != nil {
							kbd.Key(code, false)
						}
					}
				}
				time.Sleep(10 * time.Millisecond)
				follow()
			}
			select {
			case err := <-exited:
				t.Fatalf("HIDI ended: %v", err)
			default:
			}
		}
		// Every device on by itself again, and HIDI as it comes.
		client.TrySettings(ctx, string(usual))
		if s, err := client.Status(ctx); err == nil {
			for _, in := range s.Instruments {
				if in.Off {
					client.ToggleDevice(ctx, in.ID)
				}
			}
		}
		quiet(fmt.Sprint("in round ", round+1))
		time.Sleep(200 * time.Millisecond)
		usage[round] = useOf(t, hidi.Process.Pid)
	}
	heard := 0
	for _, l := range listeners {
		heard += l.heard
	}
	t.Logf("%d steps, %d messages; HIDI held, after each round: %+v", steps, heard, usage)
	if heard < steps/50 {
		t.Error("hardly anything was played: the test is worth nothing")
	}
	// The first round is for filling what is kept once, the log for one.
	first, last := usage[0], usage[rounds-1]
	if last.files > first.files+2 {
		t.Errorf("%d open files, and %d after the first round", last.files, first.files)
	}
	if last.kilobytes > first.kilobytes+30<<10 {
		t.Errorf("%d kB of memory, and %d after the first round", last.kilobytes, first.kilobytes)
	}
	hidi.Process.Signal(syscall.SIGTERM)
	select {
	case err := <-exited:
		if err != nil {
			t.Errorf("HIDI ended with %v", err)
		}
	case <-time.After(10 * time.Second):
		t.Error("HIDI did not stop")
	}
}
