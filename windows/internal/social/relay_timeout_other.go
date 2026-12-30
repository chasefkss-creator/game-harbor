//go:build !linux

package social

import "net"

// Other platforms use the portable keep-alive and write deadlines.
func setRelayTimeout(net.Conn) {}
