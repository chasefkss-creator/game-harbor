package main

import (
	"crypto/rand"
	"errors"
	"gameharbor/windows/internal/preflight"
	"gameharbor/windows/internal/social"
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

func TestWindowsHomeLink(t *testing.T) {
	n := preflight.Network{Subnet: netip.MustParsePrefix("192.168.1.0/24")}
	key := rand.Text()
	for _, base := range []string{"http://192.168.1.22:18880/", "http://192.168.1.22:18889/"} {
		for _, fragment := range []string{"#" + key, "#move=" + key} {
			if v, e := friendsTarget(base+fragment, n, true); e != nil || v != base+fragment {
				t.Fatal("rejected home invitation", e)
			}
			if _, e := friendsTarget(base+fragment, n, false); e == nil {
				t.Fatal("reopened secret")
			}
		}
		if v, e := friendsTarget(base, n, false); e != nil || v != base {
			t.Fatal("lost home host")
		}
	}
	for _, bad := range []string{"http://192.168.1.22:18890/#" + key, "http://192.168.1.22:18880/#short", "http://192.168.2.22:18880/#" + key, "http://192.168.1.22:18880/#" + key + "?junk", "http://192.168.1.22:18880/evil#" + key} {
		if _, err := friendsTarget(bad, n, true); err == nil {
			t.Fatal("accepted wrong link")
		}
	}
}

func TestInvitationBeforeWhitelist(t *testing.T) {
	q := social.Request{Op: "invite", Target: "alex", Room: social.Room{Session: "room"}}
	called, closed := false, false
	fail := errors.New("denied")
	approve := func() error { called = true; return fail }
	_, err := sendCommunityRequest(q, approve, func(q social.Request) (social.Screen, error) { return social.Screen{}, fail })
	if err == nil || called {
		t.Fatal("allowlist changed on failed invite")
	}
	_, err = sendCommunityRequest(q, approve, func(q social.Request) (social.Screen, error) {
		if q.Op == "close" {
			closed = q.ID == "new"
			return social.Screen{}, nil
		}
		var s social.Screen
		s.Me.Name = "owner"
		s.Invites = []social.Invite{{From: "owner", To: "alex", Source: "device", ID: "new", Room: social.Room{Game: "Minecraft", Session: "room"}}}
		return s, nil
	})
	if !called || err != fail || !closed {
		t.Fatal("failed approval did not close invite")
	}
}

// A guest who pastes a Discord link here has not chosen a network yet.
func TestDiscordLinkInHomeInvitation(t *testing.T) {
	a := &app{home: t.TempDir()}
	link := "https://boof.life/play/#v1/" + strings.Repeat("a", 26) + ".play.boof.life/1.12.2/tekkit-2"
	for _, value := range []string{link, "  " + link + "\n", "https://boof.life/play"} {
		if err := a.openFriends(value); !errors.Is(err, errPlayLink) {
			t.Fatal("no guidance for an invite link", err)
		}
	}
	for _, value := range []string{"https://boof.life.example.org/play/#v1", "https://boof.life/playground", "http://192.168.1.22:8798/friends"} {
		if err := a.openFriends(value); err == nil || errors.Is(err, errPlayLink) {
			t.Fatal("mistook another link for an invite", value, err)
		}
	}
	if strings.Contains(errPlayLink.Error(), "play.boof.life") {
		t.Fatal("message repeats the private address")
	}
}
