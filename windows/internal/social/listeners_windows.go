package social

import (
	"encoding/binary"
	"errors"
	"net/netip"
	"path/filepath"
	"unsafe"

	"golang.org/x/sys/windows"
)

var (
	listenerTable = windows.NewLazySystemDLL("iphlpapi.dll").NewProc("GetExtendedTcpTable")
	listenerImage = windows.NewLazySystemDLL("kernel32.dll").NewProc("QueryFullProcessImageNameW")
)

func listenerProcess(pid uint32, user *windows.Tokenuser) string {
	proc, e := windows.OpenProcess(windows.PROCESS_QUERY_LIMITED_INFORMATION, false, pid)
	if e != nil {
		return ""
	}
	defer windows.CloseHandle(proc)
	var token windows.Token
	if windows.OpenProcessToken(proc, windows.TOKEN_QUERY, &token) != nil {
		return ""
	}
	defer token.Close()
	owner, e := token.GetTokenUser()
	if e != nil || !owner.User.Sid.Equals(user.User.Sid) {
		return ""
	}
	var path [32768]uint16
	size := uint32(len(path))
	ok, _, _ := listenerImage.Call(uintptr(proc), 0, uintptr(unsafe.Pointer(&path[0])), uintptr(unsafe.Pointer(&size)))
	if ok == 0 {
		return ""
	}
	return filepath.Base(windows.UTF16ToString(path[:size]))
}

// TCP_TABLE_OWNER_PID_LISTENER. Read both families without binding a socket.
func tcpOwners(family uintptr) ([]localListener, error) {
	size := uint32(16384)
	for attempt := 0; attempt < 4 && size >= 4 && size <= 16<<20; attempt++ {
		buf := make([]byte, size)
		rc, _, _ := listenerTable.Call(uintptr(unsafe.Pointer(&buf[0])), uintptr(unsafe.Pointer(&size)), 0, family, 3, 0)
		if rc == uintptr(windows.ERROR_INSUFFICIENT_BUFFER) {
			continue
		}
		if rc != 0 {
			return nil, windows.Errno(rc)
		}
		stride, start, end, offset := 24, 4, 8, 8
		if family == windows.AF_INET6 {
			stride, start, end, offset = 56, 0, 16, 20
		}
		n := int(binary.LittleEndian.Uint32(buf))
		if n < 0 || n > (len(buf)-4)/stride {
			break
		}
		var rows []localListener
		for row := buf[4:]; n > 0; row = row[stride:] {
			n--
			ip, _ := netip.AddrFromSlice(row[start:end])
			port := binary.BigEndian.Uint16(row[offset:])
			pid := binary.LittleEndian.Uint32(row[stride-4:])
			rows = append(rows, localListener{Proto: "tcp", IP: ip.Unmap(), Port: int(port), PID: int(pid)})
		}
		return rows, nil
	}
	return nil, errors.New("Cannot read the TCP listener table.")
}

func localListeners() ([]localListener, error) {
	token, err := windows.OpenCurrentProcessToken()
	if err != nil {
		return nil, err
	}
	defer token.Close()
	user, err := token.GetTokenUser()
	if err != nil {
		return nil, err
	}
	owners := make(map[int]string)
	var out []localListener
	for _, family := range []uintptr{windows.AF_INET, windows.AF_INET6} {
		rows, e := tcpOwners(family)
		if e != nil {
			return nil, e
		}
		for _, r := range rows {
			if _, ok := owners[r.PID]; !ok {
				owners[r.PID] = listenerProcess(uint32(r.PID), user)
			}
			r.Process = owners[r.PID]
			if r.Process != "" {
				out = append(out, r)
			}
		}
	}
	return out, nil
}
