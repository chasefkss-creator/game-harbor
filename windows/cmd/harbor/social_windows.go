package main

import (
	"errors"
	"gameharbor/windows/internal/preflight"
	"net/netip"
	"os"
	"path/filepath"
	"regexp"
	"strings"
)

var friendURL = regexp.MustCompile(`^http://([0-9.]+):(8798|8808)/friends(#join=[A-Za-z0-9_-]{43})?$`)

var nightURL = regexp.MustCompile(`^http://([0-9.]+):(1888[0-9])/(#(?:move=)?[A-Z2-7]{26,64})?$`)

func friendsTarget(value string, n preflight.Network, first bool) (string, error) {
	value = strings.TrimSpace(value)
	match := friendURL.FindStringSubmatch(value)
	if match == nil {
		match = nightURL.FindStringSubmatch(value)
	}
	if match != nil && (match[3] != "") == first {
		ip, e := netip.ParseAddr(match[1])
		if e == nil && ip.Is4() && ip.IsPrivate() && n.Subnet.Contains(ip) {
			return value, nil
		}
	}
	return "", errors.New("Use a private Friends or Game Night invitation from a Game Harbor host on your selected home network.")
}

func (a *app) openFriends(value string) error {
	conf, e := preflight.Load(a.home)
	if e != nil || preflight.ValidateNetwork(conf.Network) != nil {
		return errors.New("Select your home network first.")
	}
	file := filepath.Join(a.home, "friends-host.txt")
	first := value != ""
	if !first {
		data, e := os.ReadFile(file)
		if e != nil {
			return errors.New("Paste a private Friends link first.")
		}
		value = string(data)
	}
	target, e := friendsTarget(value, conf.Network, first)
	if e != nil {
		return e
	}
	if e = a.open(target); e != nil {
		return e
	}
	if first {
		base, _, _ := strings.Cut(target, "#")
		return os.WriteFile(file, []byte(base), 0600)
	}
	return nil
}
