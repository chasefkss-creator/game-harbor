//go:build linux && !android

package social

import (
	"bufio"
	"encoding/binary"
	"errors"
	"net/netip"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
)

func procTCP(path string, sockets map[string]localListener) error {
	f, err := os.Open(path)
	if err != nil {
		return err
	}
	defer f.Close()
	scan := bufio.NewScanner(f)
	uid := strconv.Itoa(os.Geteuid())
	for scan.Scan() {
		cols := strings.Fields(scan.Text())
		if len(cols) < 10 || cols[3] != "0A" || cols[7] != uid || cols[9] == "0" {
			continue
		}
		raw, p, _ := strings.Cut(cols[1], ":")
		port, e := strconv.ParseUint(p, 16, 16)
		if e != nil || port == 0 || len(raw) != 8 && len(raw) != 32 {
			continue
		}
		var addr []byte
		for len(raw) > 0 {
			word, e := strconv.ParseUint(raw[:8], 16, 32)
			if e != nil {
				return errors.New("Invalid local TCP table.")
			}
			addr = binary.NativeEndian.AppendUint32(addr, uint32(word))
			raw = raw[8:]
		}
		ip, _ := netip.AddrFromSlice(addr)
		sockets["socket:["+cols[9]+"]"] = localListener{Proto: "tcp", IP: ip.Unmap(), Port: int(port)}
	}
	return scan.Err()
}

func localListeners() ([]localListener, error) {
	sockets := make(map[string]localListener)
	if err := procTCP("/proc/net/tcp", sockets); err != nil {
		return nil, err
	}
	if err := procTCP("/proc/net/tcp6", sockets); err != nil && !os.IsNotExist(err) {
		return nil, err
	}
	entries, err := os.ReadDir("/proc")
	if err != nil {
		return nil, err
	}
	var out []localListener
	for _, entry := range entries {
		pid, e := strconv.Atoi(entry.Name())
		if e != nil || pid <= 0 {
			continue
		}
		dir := "/proc/" + entry.Name()
		var st syscall.Stat_t
		if syscall.Stat(dir, &st) != nil || int(st.Uid) != os.Geteuid() {
			continue
		}
		exe, e := os.Readlink(dir + "/exe")
		if e != nil {
			continue
		}
		fds, e := os.ReadDir(dir + "/fd")
		if e != nil {
			continue
		}
		seen := map[string]bool{}
		for _, fd := range fds {
			link, e := os.Readlink(dir + "/fd/" + fd.Name())
			if e != nil || seen[link] {
				continue
			}
			if row, ok := sockets[link]; ok {
				row.PID = pid
				row.Process = filepath.Base(exe)
				out = append(out, row)
				seen[link] = true
			}
		}
	}
	return out, nil
}
