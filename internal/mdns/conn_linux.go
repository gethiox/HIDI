package mdns

import (
	"net"

	"golang.org/x/sys/unix"
)

// prepare sets up a socket for multicast DNS: what it sends also reaches the
// programs of this machine, as does everything with the lifetime the protocol
// asks for; and it receives what arrives on its own interface, not on that of
// every other socket of the machine.
func prepare(conn *net.UDPConn) {
	raw, err := conn.SyscallConn()
	if err != nil {
		return
	}
	raw.Control(func(fd uintptr) {
		unix.SetsockoptInt(int(fd), unix.IPPROTO_IP, unix.IP_MULTICAST_LOOP, 1)
		unix.SetsockoptInt(int(fd), unix.IPPROTO_IP, unix.IP_MULTICAST_TTL, 255)
		unix.SetsockoptInt(int(fd), unix.IPPROTO_IP, unix.IP_MULTICAST_ALL, 0)
	})
}
