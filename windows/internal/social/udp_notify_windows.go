package social

import (
	"net"
	"syscall"
	"unsafe"
)

// Go suppresses the Windows port-unreachable notification on UDP sockets.
// Only connected host sockets talk to a single local game. A guest socket
// can outlive several clients and must keep the standard Go behavior.
func reportGamePortClosed(sock *net.UDPConn) error {
	raw, err := sock.SyscallConn()
	if err != nil {
		return err
	}
	var result error
	if err = raw.Control(func(fd uintptr) {
		enabled := uint32(1)
		var returned uint32
		result = syscall.WSAIoctl(syscall.Handle(fd), syscall.SIO_UDP_CONNRESET,
			(*byte)(unsafe.Pointer(&enabled)), uint32(unsafe.Sizeof(enabled)), nil, 0, &returned, nil, 0)
	}); err != nil {
		return err
	}
	return result
}
