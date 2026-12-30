package social

import (
	"fmt"
	"syscall"
	"unsafe"
)

var (
	iphlpapi    = syscall.NewLazyDLL("iphlpapi.dll")
	getTCPTable = iphlpapi.NewProc("GetExtendedTcpTable")
	getUDPTable = iphlpapi.NewProc("GetExtendedUdpTable")
)

// localListeners reads the system tables. It never opens a socket, which could
// raise a firewall prompt.
func localListeners() ([]localListener, error) {
	const listeners, udpOwners = 3, 1 // TCP_TABLE_OWNER_PID_LISTENER, UDP_TABLE_OWNER_PID
	names := processNames()
	var out []localListener
	for _, table := range []struct {
		call   *syscall.LazyProc
		proto  string
		class  uintptr
		family uintptr
	}{
		{getTCPTable, "tcp", listeners, syscall.AF_INET}, {getTCPTable, "tcp", listeners, syscall.AF_INET6},
		{getUDPTable, "udp", udpOwners, syscall.AF_INET}, {getUDPTable, "udp", udpOwners, syscall.AF_INET6},
	} {
		data, err := ownerTable(table.call, table.family, table.class)
		if err != nil {
			if table.family == syscall.AF_INET6 {
				continue // IPv6 is turned off
			}
			return nil, err
		}
		for _, l := range parseOwnerTable(data, table.proto, table.family == syscall.AF_INET6) {
			l.Process = names[l.PID]
			out = append(out, l)
		}
	}
	return out, nil
}

func ownerTable(call *syscall.LazyProc, family, class uintptr) ([]byte, error) {
	if err := call.Find(); err != nil {
		return nil, err
	}
	size := uint32(16 << 10)
	for range 6 {
		data := make([]byte, size)
		code, _, _ := call.Call(uintptr(unsafe.Pointer(&data[0])), uintptr(unsafe.Pointer(&size)), 0, family, class, 0)
		switch syscall.Errno(code) {
		case 0:
			return data, nil
		case syscall.ERROR_INSUFFICIENT_BUFFER:
			size += 4 << 10 // the table can grow before the next call
		default:
			return nil, fmt.Errorf("Unable to list local servers: %w", syscall.Errno(code))
		}
	}
	return nil, fmt.Errorf("Unable to list local servers: %w", syscall.ERROR_INSUFFICIENT_BUFFER)
}

func processNames() map[int]string {
	names := map[int]string{}
	snap, err := syscall.CreateToolhelp32Snapshot(syscall.TH32CS_SNAPPROCESS, 0)
	if err != nil {
		return names
	}
	defer syscall.CloseHandle(snap)
	var p syscall.ProcessEntry32
	p.Size = uint32(unsafe.Sizeof(p))
	for err = syscall.Process32First(snap, &p); err == nil; err = syscall.Process32Next(snap, &p) {
		if p.ProcessID == 0 {
			continue // not a program
		}
		names[int(p.ProcessID)] = syscall.UTF16ToString(p.ExeFile[:])
	}
	return names
}
