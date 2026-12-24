//go:build linux

package e2e

import (
	"bufio"
	"fmt"
	"os"
	"os/exec"
	"regexp"
	"slices"
	"strings"
	"syscall"
	"testing"
	"time"
)

// soundServer is PipeWire or JACK with what brings the ALSA sequencer's
// ports to it, which HIDI's devices are. Programs of JACK see them there.
type soundServer struct {
	t *testing.T
	// commands are the programs of the server, in the order they start,
	// and client is what a program of JACK is started with to use it.
	commands [][]string
	client   []string
	env      []string
	log      syncBuffer
	running  []*exec.Cmd
	heard    chan string
}

func newSoundServer(t *testing.T, commands [][]string, client ...string) *soundServer {
	t.Helper()
	binaryOf(t)
	for _, name := range []string{"dbus-daemon", "jack_lsp", "jack_connect", "jack_midi_dump", "stdbuf"} {
		commands = append(slices.Clone(commands), []string{name})
	}
	for _, command := range commands {
		if _, err := exec.LookPath(command[0]); err != nil {
			t.Skipf("%s is not installed", command[0])
		}
	}
	s := &soundServer{t: t, commands: commands[:len(commands)-5], client: client, heard: make(chan string, 4096)}
	dir := t.TempDir()
	s.env = append(os.Environ(), "XDG_RUNTIME_DIR="+dir, "HOME="+dir, "XDG_CONFIG_HOME="+dir, "XDG_STATE_HOME="+dir,
		"JACK_NO_START_SERVER=1", "DBUS_SESSION_BUS_ADDRESS=unix:path="+dir+"/bus")
	bus := exec.Command("dbus-daemon", "--session", "--nofork", "--address=unix:path="+dir+"/bus")
	bus.Env = s.env
	if err := bus.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		s.stop()
		bus.Process.Kill()
		bus.Wait()
		if t.Failed() {
			t.Logf("the log of the sound server:\n%s", s.log.String())
		}
	})
	s.start()
	return s
}

func (s *soundServer) start() {
	s.t.Helper()
	for _, command := range s.commands {
		cmd := exec.Command(command[0], command[1:]...)
		cmd.Env, cmd.Stdout, cmd.Stderr = s.env, &s.log, &s.log
		cmd.WaitDelay = time.Second
		cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
		if err := cmd.Start(); err != nil {
			s.t.Fatal(err)
		}
		s.running = append(s.running, cmd)
		if cmd == s.running[0] {
			// The others need the server.
			eventually(s.t, command[0]+" to run", func() bool { return s.jack("jack_lsp").Run() == nil })
		}
	}
}

func (s *soundServer) stop() {
	slices.Reverse(s.running)
	for _, cmd := range s.running {
		syscall.Kill(-cmd.Process.Pid, syscall.SIGTERM)
		time.AfterFunc(3*time.Second, func() { syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL) })
		cmd.Wait()
	}
	s.running = nil
}

// jack is a program of JACK that uses this server.
func (s *soundServer) jack(name string, args ...string) *exec.Cmd {
	command := slices.Concat(s.client, []string{name}, args)
	cmd := exec.Command(command[0], command[1:]...)
	cmd.Env = s.env
	return cmd
}

// find waits for the one port that the device of HIDI has to send from.
func (s *soundServer) find(device string) string {
	s.t.Helper()
	var ports []string
	eventually(s.t, device+" in the sound server", func() bool {
		out, _ := s.jack("jack_lsp").Output()
		ports = slices.DeleteFunc(strings.Split(string(out), "\n"), func(port string) bool {
			return !strings.Contains(port, device) || !strings.Contains(port, "capture")
		})
		return len(ports) > 0
	})
	if len(ports) > 1 {
		s.t.Errorf("%s is there more than once: %q", device, ports)
	}
	return ports[0]
}

func (s *soundServer) gone(device string) {
	s.t.Helper()
	eventually(s.t, device+" to leave the sound server", func() bool {
		out, err := s.jack("jack_lsp").Output()
		return err == nil && !strings.Contains(string(out), device)
	})
}

// listen starts a program of JACK that says what it receives, and connects
// the port to it.
func (s *soundServer) listen(name, port string) {
	s.t.Helper()
	cmd := s.jack("stdbuf", "-oL", "jack_midi_dump", name)
	out, err := cmd.StdoutPipe()
	if err != nil {
		s.t.Fatal(err)
	}
	cmd.Stderr = &s.log
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	if err := cmd.Start(); err != nil {
		s.t.Fatal(err)
	}
	s.t.Cleanup(func() {
		syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL)
		cmd.Wait()
	})
	line := regexp.MustCompile(`^\s*\d+:((?: [0-9a-f]{2})+)`)
	go func() {
		for lines := bufio.NewScanner(out); lines.Scan(); {
			if m := line.FindStringSubmatch(lines.Text()); m != nil {
				s.heard <- strings.TrimSpace(m[1])
			} else {
				fmt.Fprintf(&s.log, "%s: %s\n", name, lines.Text())
			}
		}
	}()
	eventually(s.t, "the connection of "+port, func() bool {
		out, err := s.jack("jack_connect", port, name+":input").CombinedOutput()
		fmt.Fprintf(&s.log, "%s", out)
		return err == nil
	})
}

// expect waits for exactly these messages, in this order.
func (s *soundServer) expect(want ...string) {
	s.t.Helper()
	for i, w := range want {
		select {
		case got := <-s.heard:
			if got != w {
				s.t.Fatalf("message %d of %d is %s, want %s", i+1, len(want), got, w)
			}
		case <-time.After(5 * time.Second):
			s.t.Fatalf("message %d of %d did not come: %s", i+1, len(want), w)
		}
	}
}

// Note on and off of C0 and of D0 on channel 1, as bytes.
const (
	onC, offC = "90 18 40", "80 18 00"
	onD, offD = "90 1a 40", "80 1a 00"
)

// play uses HIDI beside a sound server the way a musician does over an
// evening, with a program that listens there.
func (s *soundServer) play(name string) {
	t := s.t
	r := start(t, name, nil)
	port := s.find(r.port)
	s.listen("first", port)

	// Every note of a fast run arrives, and its end. In which order is not
	// looked at: PipeWire puts what falls on the same sample into an order
	// of its own, which on a busy machine may be several milliseconds.
	// There a2jmidid also throws messages of a run away, and says so; that
	// would not happen every time, as with a fault of HIDI's.
	const presses, tries = 50, 5
	var came map[string]int
	complete := func() bool {
		return len(came) == 4 && came[onC] == presses && came[offC] == presses && came[onD] == presses && came[offD] == presses
	}
	for try := 0; try < tries && !complete(); try++ {
		came = map[string]int{}
		for range presses {
			for _, code := range []uint16{keyZ, keyX} {
				r.key(code, true)
				time.Sleep(5 * time.Millisecond)
				r.key(code, false)
			}
		}
		for quiet := false; !quiet; {
			select {
			case m := <-s.heard:
				came[m]++
			case <-time.After(time.Second):
				quiet = true
			}
		}
	}
	if !complete() {
		t.Fatalf("%d times not all of a run came, at last %v", tries, came)
	}

	// Unplugged with a key down, and plugged in again: the note ends, and
	// the port returns under its name, so that what saves connections finds
	// it.
	for n := range 2 {
		r.key(keyZ, true)
		s.expect(onC)
		r.kbd.Close()
		s.expect(offC)
		s.gone(r.port)
		r.kbd = newKeyboard(t, name, 0x0e2f)
		again := s.find(r.port)
		if again != port && !s.numbered(port, again) {
			t.Errorf("after plugging in again the port is %q, and was %q", again, port)
		}
		s.listen(fmt.Sprintf("again%d", n), again)
		s.awaken(r)
	}

	// The server is started anew. HIDI goes on as if nothing were.
	s.stop()
	r.key(keyZ, true)
	r.key(keyZ, false)
	s.start()
	s.listen("third", s.find(r.port))
	r.key(keyZ, true)
	s.expect(onC)
	r.key(keyZ, false)
	s.expect(offC)

	// HIDI is stopped, and another one is killed, whose guard ends the
	// notes: those who listen here hear the end of them.
	for _, how := range []syscall.Signal{syscall.SIGTERM, syscall.SIGKILL} {
		r.key(keyZ, true)
		r.key(keyX, true)
		s.expect(onC, onD)
		r.cmd.Process.Signal(how)
		s.expect(offC, offD)
		s.gone(r.port)
		if how == syscall.SIGTERM {
			r.awaitExit()
			r.kbd.Close()
			r = start(t, name, nil)
			s.listen("other", s.find(r.port))
			s.awaken(r)
		}
	}
}

// awaken presses a key until HIDI plays it here, and lets all that arrive.
func (s *soundServer) awaken(r *running) {
	s.t.Helper()
	eventually(s.t, "HIDI to play", func() bool {
		r.key(keyZ, true)
		r.key(keyZ, false)
		select {
		case <-s.heard:
			return true
		case <-time.After(200 * time.Millisecond):
			return false
		}
	})
	for {
		select {
		case <-s.heard:
		case <-time.After(300 * time.Millisecond):
			return
		}
	}
}

// numbered says that two names of a port differ in the number of the
// sequencer client alone, which a2jmidid puts into them.
func (s *soundServer) numbered(a, b string) bool {
	number := regexp.MustCompile(` \[\d+\]`)
	return number.MatchString(a) && number.ReplaceAllString(a, "") == number.ReplaceAllString(b, "")
}

// HIDI's devices are used through PipeWire, by programs that know JACK.
func TestPipeWire(t *testing.T) {
	newSoundServer(t, [][]string{{"pipewire"}, {"wireplumber"}}, "pw-jack").play("E2E PipeWire")
}

// HIDI's devices are used through JACK, to which a2jmidid brings them.
func TestJACK(t *testing.T) {
	// Synchronous (-S), JACK waits for its clients; otherwise what they
	// were sent in a period they were late for is lost, which on a busy
	// machine happens.
	newSoundServer(t, [][]string{{"jackd", "-S", "-r", "-t", "5000", "-d", "dummy", "-r", "48000", "-p", "2048"}, {"a2jmidid", "-e"}}).play("E2E JACK")
}
