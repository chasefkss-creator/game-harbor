package social

import (
	"net"
	"net/netip"
	"testing"
	"time"
)

// A share of any game stays out of every reserved pair, in both modes.
func TestMappedSharesAvoidReservedPairs(t *testing.T) {
	g := testPorts(t)
	h := &Hub{gate: &minecraftGate{ports: g}}
	h.db.Users = map[string]*account{"other": {Permanent: &reservation{Port: g.first}}, "me": {Permanent: &reservation{Port: g.first + 2}}, "guest": {}}
	now := time.Now()
	for i := 3; i < guestPairs; i++ {
		g.next[i] = now.Add(time.Hour)
	}
	g.next[1] = now.Add(time.Hour) // cooling after the claim opened it
	one := func(port int) []GuestMapping { return []GuestMapping{{Proto: "udp", Port: port}} }
	for _, owner := range []string{"me", "guest"} {
		if l, e := h.leaseMapped(owner, one(g.first+1), true); e == nil {
			l.close()
			t.Fatal(owner, "took another host's reserved port")
		}
	}
	if l, e := h.leaseMapped("guest", one(g.first+2), true); e == nil {
		l.close()
		t.Fatal("took a reserved port by number")
	}
	l, e := h.leaseMapped("me", one(g.first+2), true)
	if e != nil {
		t.Fatal("owner refused on their own port:", e)
	}
	l.close()
	l, e = h.leaseMapped("me", one(9000), false)
	if e != nil {
		t.Fatal(e)
	}
	l.close()
	if p := l.maps[0].Public; p < g.first+4 || p > g.first+5 {
		t.Fatal("temporary share landed on a reserved pair", p-g.first)
	}
	// A block two pairs wide must not run into a reserved one either.
	g.next[2] = time.Time{}
	wide := []GuestMapping{{Proto: "tcp", Port: 7777}, {Proto: "tcp", Port: 7778}, {Proto: "tcp", Port: 7779}}
	h.db.Users["guest"].Permanent = &reservation{Port: g.first + 6, PortHeld: now.Add(time.Hour).Unix()}
	g.next[3] = time.Time{}
	if l, e := h.leaseMapped("me", wide, false); e == nil {
		l.close()
		t.Fatal("block crossed a held pair")
	}
}

func settled(t *testing.T, c *Client) *GuestCheck {
	t.Helper()
	for range 120 {
		v := must(t, c, Request{Op: "poll"})
		if v.Custom == nil {
			t.Fatal("share ended during its test")
		}
		if v.GuestCheck != nil && v.GuestCheck.State != checkRunning {
			return v.GuestCheck
		}
		time.Sleep(100 * time.Millisecond)
	}
	t.Fatal("test never finished")
	return nil
}

func TestCustomShareIsTested(t *testing.T) {
	for name, tc := range map[string]struct {
		maps  []GuestMapping
		state string
	}{
		"tcp":   {[]GuestMapping{{Proto: "tcp", Port: 17177}}, checkReachable},
		"udp":   {[]GuestMapping{{Proto: "udp", Port: 17178}}, checkUnverified},
		"mixed": {[]GuestMapping{{Proto: "tcp", Port: 17277}, {Proto: "udp", Port: 17277}, {Proto: "tcp", Port: 18388}}, checkUnverified},
	} {
		t.Run(name, func(t *testing.T) {
			g := startGame(t, tc.maps)
			c := customHost(t, customService(t), "host1", g)
			c.checks = guestChecks{}
			v := must(t, c, shareRequest(g))
			if v.GuestCheck == nil || v.GuestCheck.State != checkRunning {
				t.Fatal("no test started", v.GuestCheck)
			}
			if r := settled(t, c); r.State != tc.state || r.Reason != "" {
				t.Fatalf("%+v", *r)
			}
			// The test must give its connections back.
			for n := 0; c.sharing.open.Load() != 0; n++ {
				if n > 50 {
					t.Fatal("test kept a connection")
				}
				time.Sleep(100 * time.Millisecond)
			}
		})
	}
}

func TestOwnListeners(t *testing.T) {
	ln, e := net.Listen("tcp4", "127.0.0.1:0")
	if e != nil {
		t.Fatal(e)
	}
	defer ln.Close()
	at := netip.MustParseAddrPort(ln.Addr().String())
	all, e := ownListeners()
	if e != nil {
		t.Fatal(e)
	}
	found := false
	for _, l := range all {
		if l.Proto != "tcp" || l.PID == 0 && l.Process != "" {
			t.Fatalf("%+v", l)
		}
		found = found || l.Port == int(at.Port()) && l.Process != ""
	}
	if !found {
		t.Fatal("missing own listener")
	}
}
