package preflight

import (
	"net/netip"
	"syscall"
)

// Test the selected local endpoint without ever listening for connections.
func CheckPort(addr netip.Addr, port int) error {
	if !addr.Is4() || !ValidPort(port) {
		return ErrBusy
	}
	s, err := syscall.Socket(syscall.AF_INET, syscall.SOCK_STREAM, syscall.IPPROTO_TCP)
	if err != nil {
		return err
	}
	defer syscall.Closesocket(s)
	return syscall.Bind(s, &syscall.SockaddrInet4{Port: port, Addr: addr.As4()})
}
