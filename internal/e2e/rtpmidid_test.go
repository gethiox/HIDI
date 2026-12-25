//go:build linux

package e2e

import (
	"bytes"
	"net"
	"net/netip"
	"os"
	"path/filepath"
	"sync"
	"testing"
)

// lossy passes on what two computers send each other, a session's two ports
// each, and loses the music when told to.
type lossy struct {
	mu     sync.Mutex
	lose   bool
	lost   int
	caller [2]netip.AddrPort
	conns  [2]*net.UDPConn
}

// newLossy stands at the port and the next, before those of the other side.
func newLossy(t *testing.T, port, other uint16) *lossy {
	t.Helper()
	l := &lossy{}
	local := netip.AddrFrom4([4]byte{127, 0, 0, 1})
	for i := range l.conns {
		conn, err := net.ListenUDP("udp4", net.UDPAddrFromAddrPort(netip.AddrPortFrom(local, port+uint16(i))))
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { conn.Close() })
		l.conns[i] = conn
		there := netip.AddrPortFrom(local, other+uint16(i))
		go func() {
			buf := make([]byte, 2000)
			for {
				n, from, err := conn.ReadFromUDPAddrPort(buf)
				if err != nil {
					return
				}
				l.mu.Lock()
				to, drop := there, l.lose && !bytes.HasPrefix(buf[:n], []byte{0xFF, 0xFF})
				if from == there {
					to = l.caller[i]
				} else {
					l.caller[i] = from
				}
				if drop {
					l.lost++
				}
				l.mu.Unlock()
				if !drop {
					conn.WriteToUDPAddrPort(buf[:n], to)
				}
			}
		}()
	}
	return l
}

func (l *lossy) losing(on bool) (lost int) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.lose = on
	return l.lost
}

// TestRTPMIDID plays to rtpmidid, the program of Linux that makes MIDI of the
// network a MIDI device: with HIDI calling, with HIDI being called, and with
// packets lost on the way, which it makes up for by HIDI's recovery journal.
func TestRTPMIDID(t *testing.T) {
	binaryOf(t)
	for _, c := range []struct {
		name, ini, settings string
		port                uint16 // of who is called
	}{
		{"HIDI connects", "[rtpmidi_announce]\nname=studio\nport=5504\n", "network_connect = [\"127.0.0.1:5404\"]\n", 5504},
		{"HIDI is connected to", "[connect_to]\nhostname=127.0.0.1\nport=5404\nname=HIDI\n", "", 5004},
	} {
		t.Run(c.name, func(t *testing.T) {
			dir := t.TempDir()
			ini := filepath.Join(dir, "ini")
			text := "[general]\nalsa_name=rtpmidid\ncontrol=" + dir + "/control\n[rtpmidi_discover]\nenabled=false\n" + c.ini
			if err := os.WriteFile(ini, []byte(text), 0o644); err != nil {
				t.Fatal(err)
			}
			helper(t, nil, "rtpmidid", "--ini", ini)
			kbd := newKeyboard(t, "RTP Keyboard", 0x0e3a)
			way := newLossy(t, 5404, c.port)
			h := run(t, "[output]\nlocal_midi = false\nnetwork_midi = true\n"+c.settings)
			h.status("the network", "port 5004", "RTP Keyboard")

			// rtpmidid has a port for HIDI, and where it is to connect does
			// so once somebody listens there.
			port := sourceWith(t, "rtpmidid: HIDI")
			got := hear(t, port)
			h.status("the connection", "connected: ")
			key := func(code uint16, down bool) {
				t.Helper()
				if err := kbd.Key(code, down); err != nil {
					t.Fatal(err)
				}
			}
			expect := func(want string) {
				t.Helper()
				got.next(t, want)
			}
			const onC, onD = noteOn + "C0 velocity=64", noteOn + "D0 velocity=64"
			offC, offD := offs[0], offs[1]
			key(keyZ, true)
			expect(onC)
			key(keyZ, false)
			expect(offC)

			// The end of a note is lost. It comes with what HIDI tells again,
			// though nothing more is played.
			key(keyZ, true)
			expect(onC)
			way.losing(true)
			key(keyZ, false)
			eventually(t, "a packet to lose", func() bool { return way.losing(true) > 0 })
			way.losing(false)
			expect(offC)

			// Leaving ends what sounds.
			key(keyX, true)
			expect(onD)
			h.cmd.Process.Signal(os.Interrupt)
			expect(offD)
		})
	}
}
