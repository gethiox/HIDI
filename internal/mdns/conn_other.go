//go:build !linux && !windows

package mdns

import "net"

func prepare(*net.UDPConn) {}
