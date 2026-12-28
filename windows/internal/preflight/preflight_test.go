package preflight

import (
	"net"
	"net/netip"
	"testing"
)

func TestHomeNetwork(t *testing.T) {
	for _, address := range []string{"10.7.0.4/24", "192.168.50.7/24", "172.16.12.3/20"} {
		test, ok := homeNetwork("Ethernet", address)
		if !ok || !test.Subnet.Contains(test.Address) || test.Name != "Ethernet" {
			t.Fatalf("rejected %s", address)
		}
	}
	for _, address := range []string{"10.7.0.4/6", "127.0.0.1/24", "100.64.1.2/24", "169.254.1.2/16", "::1/128", "0.0.0.0/0", "192.168.1.1/32", "8.8.8.8/24"} {
		if _, ok := homeNetwork("Unknown", address); ok {
			t.Fatalf("accepted %s", address)
		}
	}
}

func TestJavaMajor(t *testing.T) {
	for output, major := range map[string]int{
		"Property settings:\n    java.version = 21.0.3\n": 21,
		"    java.version = 27-ea\r\n":                    27,
		"    java.version = 1.8.0_442\n":                  1,
		"garbage":                                         0,
	} {
		if got := javaMajor([]byte(output)); got != major {
			t.Errorf("javaMajor(%q) = %d, want %d", output, got, major)
		}
	}
}

func TestConflictKeepsExistingListenerAndChoosesAnotherPort(t *testing.T) {
	blocker, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer blocker.Close()
	busy := uint16(blocker.Addr().(*net.TCPAddr).Port)
	listener, err := tryPorts(netip.MustParseAddr("127.0.0.1"), busy, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()
	if listener.Addr().(*net.TCPAddr).Port == int(busy) {
		t.Fatal("reused occupied port")
	}
}
