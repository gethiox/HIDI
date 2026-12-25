package mdns

import (
	"net"

	"golang.org/x/sys/windows"
)

// prepare gives what the socket sends the lifetime that multicast DNS asks
// for.
func prepare(conn *net.UDPConn) {
	raw, err := conn.SyscallConn()
	if err != nil {
		return
	}
	raw.Control(func(fd uintptr) {
		windows.SetsockoptInt(windows.Handle(fd), windows.IPPROTO_IP, windows.IP_MULTICAST_TTL, 255)
	})
}
