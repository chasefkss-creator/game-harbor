package social

import (
	"encoding/binary"
	"net/netip"
)

// localListener is one TCP listener or bound UDP socket on this PC. PID is 0
// and Process is empty when the system does not say who owns it.
type localListener struct {
	Proto   string // "tcp" or "udp"
	IP      netip.Addr
	Port    int
	PID     int
	Process string
}

// parseOwnerTable reads the tables of GetExtendedTcpTable (listeners) and
// GetExtendedUdpTable. Every field is a little-endian DWORD except addresses
// and ports, which are in network order.
func parseOwnerTable(data []byte, proto string, v6 bool) []localListener {
	row, addr, port, pid := 24, 4, 8, 20 // MIB_TCPROW_OWNER_PID
	switch {
	case proto == "tcp" && v6:
		row, addr, port, pid = 56, 0, 20, 52
	case proto == "udp" && v6:
		row, addr, port, pid = 28, 0, 20, 24
	case proto == "udp":
		row, addr, port, pid = 12, 0, 4, 8
	}
	if len(data) < 4 {
		return nil
	}
	count := int(binary.LittleEndian.Uint32(data))
	data = data[4:]
	var out []localListener
	for ; count > 0 && len(data) >= row; count-- {
		size := 4
		if v6 {
			size = 16
		}
		ip, _ := netip.AddrFromSlice(data[addr : addr+size])
		out = append(out, localListener{Proto: proto, IP: ip.Unmap(),
			Port: int(binary.BigEndian.Uint16(data[port:])), PID: int(binary.LittleEndian.Uint32(data[pid:]))})
		data = data[row:]
	}
	return out
}
