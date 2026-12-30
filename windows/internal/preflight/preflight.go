// Package preflight inspects a Windows host before the setup wizard writes settings.
package preflight

import (
	"bufio"
	"context"
	"errors"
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

var versionLine = regexp.MustCompile(`(?m)^[ \t]*java\.version[ \t]*=[ \t]*(?:1\.)?([0-9]+)(?:[. +\r-]|$)`)

func javaMajor(output []byte) int {
	match := versionLine.FindSubmatch(output)
	if len(match) < 2 {
		return 0
	}
	major, _ := strconv.Atoi(string(match[1]))
	return major
}

// JavaVersion tries the configured runtime first. A standalone Java install
// under Program Files also works when it hasn't been added to PATH. Probe
// with the caller's required JVM flags so an incompatible VM is skipped.
func JavaVersion(ctx context.Context, needed int, required ...string) (string, int) {
	var candidates []string
	if path, err := exec.LookPath("java.exe"); err == nil {
		candidates = append(candidates, path)
	}
	if home := os.Getenv("JAVA_HOME"); filepath.IsAbs(home) {
		candidates = append(candidates, filepath.Join(home, "bin", "java.exe"))
	}
	if pf := os.Getenv("ProgramFiles"); filepath.IsAbs(pf) {
		for _, vendor := range []string{"Eclipse Adoptium", "Java", "Microsoft", "Amazon Corretto"} {
			for _, prefix := range []string{"jdk*", "jre*"} {
				matches, _ := filepath.Glob(filepath.Join(pf, vendor, prefix, "bin", "java.exe"))
				for i := len(matches) - 1; i >= 0; i-- {
					candidates = append(candidates, matches[i])
				}
			}
		}
	}
	if appdata := os.Getenv("APPDATA"); filepath.IsAbs(appdata) {
		bundled, _ := filepath.Glob(filepath.Join(appdata, "PrismLauncher", "java", "*", "bin", "java.exe"))
		candidates = append(candidates, bundled...)
	}
	var fallback string
	var version int
	args := append(required, "-XshowSettings:properties", "-version")
	for _, path := range candidates {
		if ctx.Err() != nil {
			break
		}
		if !filepath.IsAbs(path) {
			continue
		}
		if exe, major := probe(ctx, path, args); major == needed {
			return exe, major
		} else if major > needed && fallback == "" {
			fallback, version = exe, major
		}
	}
	return fallback, version
}

func probe(ctx context.Context, executable string, args []string) (string, int) {
	ctx, cancel := context.WithTimeout(ctx, 4*time.Second)
	defer cancel()
	command := exec.CommandContext(ctx, executable, args...)
	hideProcess(command)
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
