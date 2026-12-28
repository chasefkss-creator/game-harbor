// Package preflight inspects a Windows host before the setup wizard writes settings.
package preflight

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/netip"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"time"
)

type Network struct {
	Name    string
	Address netip.Addr
	Subnet  netip.Prefix
}

type Report struct {
	DataDirectory string
	JavaMajor     int
	JavaReady     bool
	JavaPath      string `json:"-"`
	Networks      []Network
}

var versionLine = regexp.MustCompile(`(?m)^[ \t]*java\.version[ \t]*=[ \t]*([0-9]+)(?:[. +-]|$)`)

func javaMajor(output []byte) int {
	match := versionLine.FindSubmatch(output)
	if len(match) < 2 {
		return 0
	}
	major, _ := strconv.Atoi(string(match[1]))
	return major
}

// javaVersion checks the executable found on PATH. It uses no network or shell.
func javaVersion(ctx context.Context) (string, int) {
	executable, err := exec.LookPath("java.exe")
	if err != nil {
		return "", 0
	}
	ctx, cancel := context.WithTimeout(ctx, 4*time.Second)
	defer cancel()
	command := exec.CommandContext(ctx, executable, "-XshowSettings:properties", "-version")
	reader, err := command.StderrPipe()
	if err != nil || command.Start() != nil {
		return "", 0
	}
	output, readErr := io.ReadAll(io.LimitReader(bufio.NewReader(reader), 65537))
	reader.Close()
	if waitErr := command.Wait(); waitErr != nil || readErr != nil || len(output) > 65536 {
		return "", 0
	}
	return executable, javaMajor(output)
}

var homePrefixes = [...]netip.Prefix{
	netip.MustParsePrefix("10.0.0.0/8"),
	netip.MustParsePrefix("172.16.0.0/12"),
	netip.MustParsePrefix("192.168.0.0/16"),
}

func homeNetwork(name, raw string) (Network, bool) {
	prefix, err := netip.ParsePrefix(raw)
	if err != nil || !prefix.Addr().Is4() || prefix.Bits() > 30 {
		return Network{}, false
	}
	subnet := prefix.Masked()
	for _, private := range homePrefixes {
		if private.Contains(subnet.Addr()) && subnet.Bits() >= private.Bits() {
			return Network{Name: name, Address: prefix.Addr(), Subnet: subnet}, true
		}
	}
	return Network{}, false
}

// Networks lists candidate private IPv4 interfaces. Setup still asks the
// host to choose and confirm the trusted connection before binding it.
func Networks() ([]Network, error) {
	interfaces, err := net.Interfaces()
	if err != nil {
		return nil, err
	}
	found := []Network{}
	for _, adapter := range interfaces {
		if adapter.Flags&net.FlagUp == 0 || adapter.Flags&(net.FlagLoopback|net.FlagPointToPoint) != 0 {
			continue
		}
		addresses, err := adapter.Addrs()
		if err != nil {
			continue
		}
		for _, address := range addresses {
			if network, ok := homeNetwork(adapter.Name, address.String()); ok {
				found = append(found, network)
			}
		}
	}
	return found, nil
}

// GuestListener tries the two Game Harbor guest ports on the explicitly
// selected address. Keep the returned listener open to reserve the port.
func ValidateNetwork(network Network) error {
	candidate, ok := homeNetwork(network.Name,
		netip.PrefixFrom(network.Address, network.Subnet.Bits()).String())
	if !ok || network.Subnet != candidate.Subnet {
		return errors.New("choose a private IPv4 network")
	}
	available, err := Networks()
	if err != nil {
		return err
	}
	for _, current := range available {
		if current == network {
			return nil
		}
	}
	return errors.New("the chosen network changed")
}

func GuestListener(network Network) (net.Listener, error) {
	if err := ValidateNetwork(network); err != nil {
		return nil, err
	}
	return tryPorts(network.Address, 8798, 8808)
}

func tryPorts(address netip.Addr, primary, fallback uint16) (net.Listener, error) {
	for _, port := range []uint16{primary, fallback} {
		listener, err := net.Listen("tcp4", netip.AddrPortFrom(address, port).String())
		if err == nil {
			return listener, nil
		}
	}
	return nil, fmt.Errorf("dashboard ports %d and %d are unavailable on the selected network", primary, fallback)
}

// Inspect makes no filesystem changes. The first Windows build targets
// Minecraft releases that run on Java 21 or newer.
func Inspect(ctx context.Context) (Report, error) {
	base := os.Getenv("LOCALAPPDATA")
	if !filepath.IsAbs(base) {
		return Report{}, errors.New("Windows could not locate your local app data folder")
	}
	networks, err := Networks()
	if err != nil {
		return Report{}, err
	}
	java, major := javaVersion(ctx)
	return Report{DataDirectory: filepath.Join(base, "Game Harbor Host"), JavaMajor: major,
		JavaReady: major >= 21, JavaPath: java, Networks: networks}, nil
}
