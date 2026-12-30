package social

import (
	"net"
	"os"
	"strings"
	"testing"
)

// Reads the real system tables. Sockets stay on loopback: no firewall prompt.
func TestWindowsListeners(t *testing.T) {
	want := map[string]int{}
	for _, addr := range []string{"127.0.0.1:0", "[::1]:0"} {
		ln, e := net.Listen("tcp", addr)
		if e != nil {
			t.Log("skipping", addr, e)
			continue
		}
		defer ln.Close()
		want["tcp"+ln.Addr().(*net.TCPAddr).IP.String()] = ln.Addr().(*net.TCPAddr).Port
		u, e := net.ListenPacket("udp", addr)
		if e != nil {
			t.Fatal(e)
		}
		defer u.Close()
		want["udp"+u.LocalAddr().(*net.UDPAddr).IP.String()] = u.LocalAddr().(*net.UDPAddr).Port
	}
	got, e := localListeners()
	if e != nil {
		t.Fatal(e)
	}
	for key, port := range want {
		found := false
		for _, l := range got {
			if l.Proto+l.IP.String() == key && l.Port == port {
				found = l.PID == os.Getpid() && strings.HasSuffix(l.Process, ".exe")
			}
		}
		if !found {
			t.Error("missing", key, port)
		}
	}
}
