package social

import (
	"context"
	"testing"
)

// The public service neither offers nor accepts guest ports, with or without
// Minecraft addresses.
func TestPublicHasNoMappings(t *testing.T) {
	plain, e := StartPublic(t.TempDir(), "127.0.0.1:0", "")
	if e != nil {
		t.Fatal(e)
	}
	defer plain.Close()
	java, e := StartGuestService(t.TempDir(), "127.0.0.1:0", "", "", true, "127.0.0.1:0", "play.example.org", 0)
	if e != nil {
		t.Fatal(e)
	}
	defer java.Close()
	for _, s := range []*Service{plain, java} {
		g := startGame(t, []GuestMapping{{Proto: "tcp", Port: 23499}})
		c := &Client{checks: guestChecks{off: true}, Home: t.TempDir(), listeners: g.list}
		defer c.Close()
		v := must(t, c, Request{Op: "register", Name: "host1", Key: s.Code})
		if !v.Public || v.Mappings != nil || v.GuestPorts {
			t.Fatal("public service advertises guest ports")
		}
		fail(t, c, Request{Op: "findServers"})
		fail(t, c, shareRequest(g))
		var l login
		readLogin(t, c, &l)
		for _, q := range []Request{{Op: "guestMap", Mappings: g.maps}, {Op: "guestShare", Room: Room{Game: "Terraria"}}} {
			if v, e := l.ask(context.Background(), q); e == nil {
				t.Fatal("public service gave a port", v)
			}
		}
		g.closeAll()
	}
}
