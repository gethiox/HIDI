//go:build linux

package e2e

import (
	"bytes"
	"context"
	"encoding/binary"
	"fmt"
	"net"
	"net/netip"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

// computer is a computer on the network that takes HIDI's invitation. It
// knows as much of RTP-MIDI as the test needs, bytes and all, and shares no
// code with HIDI.
type computer struct {
	t             *testing.T
	control, data *net.UDPConn
	got           chan string // the MIDI of a packet, or the name of a command
}

func newComputer(t *testing.T, port int) *computer {
	c := &computer{t: t, got: make(chan string, 1000)}
	for i, conn := range []**net.UDPConn{&c.control, &c.data} {
		var err error
		if *conn, err = net.ListenUDP("udp4", &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1), Port: port + i}); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { (*conn).Close() })
		go c.serve(*conn)
	}
	return c
}

func (c *computer) serve(conn *net.UDPConn) {
	buf := make([]byte, 2000)
	for {
		n, from, err := conn.ReadFromUDPAddrPort(buf)
		if err != nil {
			return
		}
		b := buf[:n]
		switch {
		case n > 16 && string(b[:4]) == "\xff\xffIN":
			answer := append([]byte("\xff\xffOK"), b[4:12]...) // version and token
			answer = append(answer, "\x01\x02\x03\x04studio\x00"...)
			conn.WriteToUDPAddrPort(answer, from)
		case n > 4 && string(b[:2]) == "\xff\xff":
			c.answer(conn, from, b)
		case n > 13 && b[0] == 0x80 && b[1]&0x7F == 0x61:
			length, start := int(b[12]&0x0F), 13
			if b[12]&0x80 != 0 {
				length, start = length<<8|int(b[13]), 14
			}
			if length > 0 && start+length <= n {
				c.got <- fmt.Sprintf("% x", b[start:start+length])
			}
		}
	}
}

// answer takes the commands of a session that has begun.
func (c *computer) answer(conn *net.UDPConn, from netip.AddrPort, b []byte) {
	switch name := string(b[2:4]); {
	case name == "CK" && len(b) >= 36 && b[8] == 0:
		answer := bytes.Clone(b[:36])
		binary.BigEndian.PutUint32(answer[4:], 0x01020304)
		answer[8] = 1
		binary.BigEndian.PutUint64(answer[20:], 12345)
		conn.WriteToUDPAddrPort(answer, from)
	case name == "BY":
		c.got <- name
	}
}

func (c *computer) expect(want string) {
	c.t.Helper()
	select {
	case got := <-c.got:
		if got != want {
			c.t.Fatalf("over the network came %q, want %q", got, want)
		}
	case <-time.After(10 * time.Second):
		c.t.Fatalf("nothing came over the network, want %q", want)
	}
}

// hidi is the program run with settings that the test may change.
type hidi struct {
	t        *testing.T
	settings string
	socket   string
	cmd      *exec.Cmd
	log      syncBuffer
	binary   string
}

// run starts HIDI with the settings, and env besides the environment.
func run(t *testing.T, settings string, env ...string) *hidi {
	t.Helper()
	h := &hidi{t: t, binary: binaryOf(t), socket: filepath.Join(t.TempDir(), "s")}
	root := filepath.Join(t.TempDir(), "HIDI")
	if err := os.MkdirAll(root, 0o755); err != nil {
		t.Fatal(err)
	}
	h.settings = filepath.Join(root, "settings.toml")
	h.set(settings)
	ctx, cancel := context.WithTimeout(t.Context(), 2*time.Minute)
	h.cmd = exec.CommandContext(ctx, h.binary, "run", "-v", "--on", "--no-color", "--config", root, "--socket", h.socket)
	h.cmd.Env = append(os.Environ(), env...)
	h.cmd.Stdout, h.cmd.Stderr = &h.log, &h.log
	h.cmd.Cancel = func() error { return h.cmd.Process.Signal(os.Interrupt) }
	h.cmd.WaitDelay = 10 * time.Second
	if err := h.cmd.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		cancel()
		h.cmd.Wait()
		if t.Failed() {
			t.Logf("the log of hidi run:\n%s", h.log.String())
		}
	})
	return h
}

// set changes the settings, which HIDI follows.
func (h *hidi) set(settings string) {
	h.t.Helper()
	if err := os.WriteFile(h.settings, []byte("schema = 1\n"+settings), 0o644); err != nil {
		h.t.Fatal(err)
	}
}

// ask runs a command that talks to the running HIDI.
func (h *hidi) ask(command string) string {
	out, _ := exec.Command(h.binary, command, "--socket", h.socket).CombinedOutput()
	return string(out)
}

// status waits until hidi status says all of it.
func (h *hidi) status(what string, wants ...string) {
	h.t.Helper()
	eventually(h.t, what, func() bool {
		out := h.ask("status")
		return !slices.ContainsFunc(wants, func(want string) bool { return !strings.Contains(out, want) })
	})
}

// TestNetworkMIDI plays over the network: first there alone, then on a MIDI
// device too, which the settings bring back while HIDI runs.
func TestNetworkMIDI(t *testing.T) {
	binaryOf(t)
	const name = "Network Keyboard"
	kbd := newKeyboard(t, name, 0x0e39)
	studio := newComputer(t, 5304)
	settings := func(local bool) string {
		return fmt.Sprintf("[output]\nlocal_midi = %t\nnetwork_midi = true\nnetwork_connect = [\"127.0.0.1:5304\"]\n", local)
	}
	h := run(t, settings(false))
	key := func(down bool) {
		t.Helper()
		if err := kbd.Key(keyZ, down); err != nil {
			t.Fatal(err)
		}
	}

	h.status("the connection", "Local MIDI devices are disabled", "connected: studio (127.0.0.1:5304)", name)
	if _, found := findSource(t, "HIDI "+name); found {
		t.Error("there is a MIDI device, though the settings say none")
	}
	key(true)
	studio.expect("90 18 40")

	// The device comes, and the note that is held ends with the change.
	h.set(settings(true))
	eventually(t, "the MIDI device", func() bool {
		_, found := findSource(t, "HIDI "+name)
		return found
	})
	studio.expect("80 18 00")
	key(false)
	time.Sleep(200 * time.Millisecond) // for the instrument to be on again
	key(true)
	studio.expect("90 18 40")

	// Leaving ends the note and says goodbye.
	h.cmd.Process.Signal(os.Interrupt)
	studio.expect("80 18 00")
	studio.expect("BY")
}
