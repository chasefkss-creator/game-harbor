package main

import (
	"gameharbor/windows/internal/preflight"
	"net/netip"
	"strings"
	"testing"
)

func TestHomeFriendsLink(t *testing.T) {
	n := preflight.Network{Subnet: netip.MustParsePrefix("192.168.1.0/24")}
	base := "http://192.168.1.22:8798/friends"
	link := base + "#join=" + strings.Repeat("A", 43)
	for _, x := range []string{link, strings.Replace(link, "8798", "8808", 1)} {
		if _, e := friendsTarget(x, n, true); e != nil {
			t.Fatal(e)
		}
	}
	if _, e := friendsTarget(base, n, false); e != nil {
		t.Fatal(e)
	}
	for _, bad := range []string{base, link + "=", link + "?x", strings.Replace(link, ".1.22", ".2.22", 1), strings.Replace(link, "8798", "9000", 1), "file:///test", link + "@example.com"} {
		if _, e := friendsTarget(bad, n, true); e == nil {
			t.Fatal("accepted invalid invitation")
		}
	}
	if _, e := friendsTarget(link, n, false); e == nil {
		t.Fatal("reused token")
	}
}
