package social

import (
	"crypto/tls"
	"net"

	"golang.org/x/sys/unix"
)

// Keep-alive probes only run on idle sockets. Linux can otherwise spend
// minutes retransmitting even a single unacknowledged game packet, holding
// the relay slot past hostGrace. Apply directly to each connected socket.
func setRelayTimeout(c net.Conn) {
	if tlsConn, ok := c.(*tls.Conn); ok {
		c = tlsConn.NetConn()
	}
	if metered, ok := c.(*publicConn); ok {
		c = metered.Conn
	}
	tcp, ok := c.(*net.TCPConn)
	if !ok {
		return
	}
	raw, err := tcp.SyscallConn()
	if err != nil {
		return
	}
	_ = raw.Control(func(fd uintptr) {
		// Best effort on kernels that don't support TCP_USER_TIMEOUT.
		_ = unix.SetsockoptInt(int(fd), unix.IPPROTO_TCP, unix.TCP_USER_TIMEOUT, int(writeTimeout.Milliseconds()))
	})
}
