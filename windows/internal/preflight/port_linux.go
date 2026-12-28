package preflight

import (
	"net/netip"
	"syscall"
)

func CheckPort(addr netip.Addr, port int) error {
	if !addr.Is4() || !ValidPort(port) {
		return ErrBusy
	}
	s, err := syscall.Socket(syscall.AF_INET, syscall.SOCK_STREAM|syscall.SOCK_CLOEXEC, syscall.IPPROTO_TCP)
	if err != nil {
		return err
	}
	defer syscall.Close(s)
	return syscall.Bind(s, &syscall.SockaddrInet4{Port: port, Addr: addr.As4()})
}
