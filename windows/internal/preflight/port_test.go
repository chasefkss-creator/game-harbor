package preflight

import (
	"net"
	"net/netip"
	"testing"
)

func TestPortCheck(t *testing.T) {
	l, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	port := l.Addr().(*net.TCPAddr).Port
	ip := netip.MustParseAddr("127.0.0.1")
	if CheckPort(ip, port) == nil {
		t.Error("did not detect busy port")
	}
	alternative, err := GamePort(ip, port, CheckPort)
	if err != nil || alternative == port || CheckPort(ip, alternative) != nil {
		t.Fatalf("busy local port %d, alternative %d, error %v", port, alternative, err)
	}
	l.Close()
	if err := CheckPort(ip, port); err != nil {
		t.Fatal(err)
	}
}
