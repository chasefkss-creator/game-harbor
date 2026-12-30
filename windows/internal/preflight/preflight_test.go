package preflight

import (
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
		"java.version = 25\r\n":                           25,
		"Property settings:\n    java.version = 21.0.3\n": 21,
		"    java.version = 27-ea\r\n":                    27,
		"    java.version = 1.8.0_442\n":                  8,
		"garbage":                                         0,
	} {
		if got := javaMajor([]byte(output)); got != major {
			t.Errorf("javaMajor(%q) = %d, want %d", output, got, major)
		}
	}
}

func TestNetworkSetup(t *testing.T) {
	n, _ := homeNetwork("Ethernet", "192.168.1.125/24")
	s := Settings{Network: n, Port: 25566, Forward: true}
	home := t.TempDir()
	ok := func(Network) error { return nil }
	if s.save(home, false, ok) == nil {
		t.Fatal("untrusted connection")
	}
	if err := s.save(home, true, ok); err != nil {
		t.Fatal(err)
	}
	saved, err := Load(home)
	if err != nil || saved.Network != n || saved.Port != 25566 || !saved.Forward {
		t.Fatal(saved, err)
	}
	for _, port := range []int{0, 80, 8798, 8799, 8808, 8818, 65536} {
		if ValidPort(port) {
			t.Fatal(port)
		}
	}
}

func TestSetupDefersFreePortSelectionUntilHosting(t *testing.T) {
	n, _ := homeNetwork("Ethernet", "192.168.1.125/24")
	s := Settings{Network: n, Port: 25565}
	dir := t.TempDir()
	validate := func(Network) error { return nil }
	check := func(ip netip.Addr, port int) error {
		if ip != n.Address {
			t.Fatalf("checked a different adapter: %v", ip)
		}
		if port == 25565 {
			return ErrBusy
		}
		return nil
	}
	if err := s.save(dir, true, validate); err != nil {
		t.Fatal(err)
	}
	saved, err := Load(dir)
	if err != nil || saved.Port != 25565 || saved.Network != n || saved.Forward {
		t.Fatalf("unexpected settings: %+v, %v", saved, err)
	}
	port, err := GamePort(n.Address, saved.Port, check)
	if err != nil || port != 25566 {
		t.Fatalf("host did not pick the next free port: %d, %v", port, err)
	}
}
