//go:build !windows

package social

import "net"

func reportGamePortClosed(*net.UDPConn) error { return nil }
