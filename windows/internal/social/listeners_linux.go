package social

import (
	"encoding/hex"
	"net/netip"
	"os"
	"path/filepath"
	"strconv"
	"strings"
)

// localListeners reads /proc only. Sockets of other accounts have no PID.
func localListeners() ([]localListener, error) {
	var out []localListener
	var inodes []string
	for _, name := range []string{"tcp", "tcp6", "udp", "udp6"} {
		data, err := os.ReadFile("/proc/net/" + name)
		if os.IsNotExist(err) && strings.HasSuffix(name, "6") {
			continue // IPv6 is turned off
		}
		if err != nil {
			return nil, err
		}
		found, ids := parseProcNet(string(data), name[:3])
		out, inodes = append(out, found...), append(inodes, ids...)
	}
	owners := socketOwners(inodes)
	names := map[int]string{}
	for n := range out {
		pid := owners[inodes[n]]
		if pid == 0 {
			continue
		}
		if _, ok := names[pid]; !ok {
			names[pid] = processName(pid)
		}
		out[n].PID, out[n].Process = pid, names[pid]
	}
	return out, nil
}

// parseProcNet keeps listening TCP sockets and UDP sockets without a fixed
// peer. The second result holds the socket inode of each.
func parseProcNet(data, proto string) (out []localListener, inodes []string) {
	want := "0A"
	if proto == "udp" {
		want = "07"
	}
	for _, line := range strings.Split(data, "\n") {
		f := strings.Fields(line)
		if len(f) < 10 || f[3] != want {
			continue
		}
		addr, port, ok := strings.Cut(f[1], ":")
		raw, err := hex.DecodeString(addr)
		n, e := strconv.ParseUint(port, 16, 16)
		if !ok || err != nil || e != nil || len(raw)%4 != 0 {
			continue
		}
		// Each 32-bit word is printed in this machine's (little-endian) order.
		for i := 0; i < len(raw); i += 4 {
			raw[i], raw[i+1], raw[i+2], raw[i+3] = raw[i+3], raw[i+2], raw[i+1], raw[i]
		}
		ip, ok := netip.AddrFromSlice(raw)
		if !ok {
			continue
		}
		out = append(out, localListener{Proto: proto, IP: ip.Unmap(), Port: int(n)})
		inodes = append(inodes, f[9])
	}
	return out, inodes
}

// socketOwners finds the lowest PID that holds each socket. A child that
// inherited a socket must not make the answer change between calls.
func socketOwners(inodes []string) map[string]int {
	want := make(map[string]string, len(inodes))
	for _, id := range inodes {
		want["socket:["+id+"]"] = id
	}
	owners := map[string]int{}
	entries, _ := os.ReadDir("/proc")
	for _, entry := range entries {
		pid, err := strconv.Atoi(entry.Name())
		if err != nil {
			continue
		}
		dir := filepath.Join("/proc", entry.Name(), "fd")
		files, err := os.ReadDir(dir)
		if err != nil {
			continue
		}
		for _, file := range files {
			target, _ := os.Readlink(filepath.Join(dir, file.Name()))
			if id, ok := want[target]; ok && (owners[id] == 0 || pid < owners[id]) {
				owners[id] = pid
			}
		}
	}
	return owners
}

func processName(pid int) string {
	dir := filepath.Join("/proc", strconv.Itoa(pid))
	if exe, err := os.Readlink(filepath.Join(dir, "exe")); err == nil {
		return filepath.Base(strings.TrimSuffix(exe, " (deleted)"))
	}
	name, _ := os.ReadFile(filepath.Join(dir, "comm"))
	return strings.TrimSpace(string(name))
}
