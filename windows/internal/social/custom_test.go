package social

import (
	"bytes"
	"context"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"io"
	"math/rand/v2"
	"net"
	"net/http"
	"net/netip"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

const gamePID = 1 << 24 // above any real PID

// customService starts a relay on 32 free loopback ports.
func customService(t *testing.T) *Service {
	t.Helper()
	for range 40 {
		first := 20000 + 32*rand.IntN(370)
		s, e := StartGuestService(t.TempDir(), "127.0.0.1:0", "", "", false, "127.0.0.1:0", "play.example.org", first)
		if e == nil {
			t.Cleanup(s.Close)
			return s
		}
	}
	t.Fatal("no free guest range")
	return nil
}

// fakeGame echoes on every mapping, on an address the relay does not use.
type fakeGame struct {
	maps []GuestMapping
	mu   sync.Mutex
	seen []localListener
	fail bool
	open []io.Closer
}

const gameIP = "127.0.0.2"

func at(ip string, port int) string { return net.JoinHostPort(ip, strconv.Itoa(port)) }

func (g *fakeGame) list() ([]localListener, error) {
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.fail {
		return nil, denied
	}
	return slices.Clone(g.seen), nil
}
func (g *fakeGame) closeAll() {
	for _, c := range g.open {
		c.Close()
	}
}
func (g *fakeGame) change(f func([]localListener) []localListener) {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.seen = f(slices.Clone(g.seen))
}

// startGame listens on the given ports. Replies start with "protocol+port:".
func startGame(t *testing.T, maps []GuestMapping) *fakeGame {
	t.Helper()
	g := &fakeGame{maps: maps}
	t.Cleanup(g.closeAll)
	for _, m := range maps {
		addr := at(gameIP, m.Port)
		tag := fmt.Sprintf("%s%d:", m.Proto, m.Port)
		if m.Proto == "tcp" {
			ln, e := net.Listen("tcp4", addr)
			if e != nil {
				t.Skip("port in use on this PC:", e)
			}
			g.open = append(g.open, ln)
			go func() {
				for {
					c, e := ln.Accept()
					if e != nil {
						return
					}
					go func() { defer c.Close(); io.WriteString(c, tag); io.Copy(c, c) }()
				}
			}()
		} else {
			u, e := net.ListenPacket("udp4", addr)
			if e != nil {
				t.Skip("port in use on this PC:", e)
			}
			g.open = append(g.open, u)
			go func() {
				buf := make([]byte, 65535)
				for {
					n, from, e := u.ReadFrom(buf)
					if e != nil {
						return
					}
					u.WriteTo(append([]byte(tag), buf[:n]...), from)
				}
			}()
		}
		g.seen = append(g.seen, localListener{m.Proto, netip.MustParseAddr(gameIP), m.Port, gamePID, "mygame"})
	}
	return g
}

func customHost(t *testing.T, s *Service, name string, g *fakeGame) *Client {
	t.Helper()
	c := &Client{checks: guestChecks{off: true}, Home: t.TempDir(), listeners: g.list}
	t.Cleanup(c.Close)
	if v := must(t, c, Request{Op: "register", Name: name, Key: s.Code}); v.Mappings == nil || v.Mappings.Max != maxMappings || !v.GuestPorts {
		t.Fatal("mappings not advertised")
	}
	return c
}
func shareRequest(g *fakeGame) Request {
	return Request{Op: "shareCustom", Custom: &CustomRequest{Name: "Our server", PID: gamePID, Ports: g.maps, Confirm: true}}
}

var satisfactory = []GuestMapping{{Proto: "tcp", Port: 7777}, {Proto: "udp", Port: 7777}, {Proto: "tcp", Port: 8888}}

func confirmNetwork(t *testing.T, page string) {
	t.Helper()
	r, _ := http.NewRequest("POST", page, nil)
	r.Header.Set("Origin", page[:strings.Index(page, joinPath)])
	res, e := http.DefaultClient.Do(r)
	if e != nil {
		t.Fatal(e)
	}
	res.Body.Close()
	if res.StatusCode != 200 {
		t.Fatal(res.Status)
	}
}

type player struct {
	tcp []net.Conn
	udp *net.UDPConn
}

// joinShare uses every port once and checks that the right one answers.
func joinShare(v *CustomShare) (*player, error) {
	p := &player{}
	for _, m := range v.Ports {
		tag := fmt.Sprintf("%s%d:", m.Proto, m.Port)
		addr := at(v.IP, m.Public)
		if m.Proto == "tcp" {
			c, e := net.DialTimeout("tcp4", addr, 3*time.Second)
			if e != nil {
				return p, e
			}
			p.tcp = append(p.tcp, c)
			c.SetDeadline(time.Now().Add(8 * time.Second))
			io.WriteString(c, "hi")
			buf := make([]byte, len(tag)+2)
			if _, e = io.ReadFull(c, buf); e != nil || string(buf) != tag+"hi" {
				return p, fmt.Errorf("%s: %q %v", addr, buf, e)
			}
			continue
		}
		if p.udp == nil {
			p.udp, _ = net.ListenUDP("udp4", &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1)})
		}
		to := netip.MustParseAddrPort(addr)
		if e := p.ask(to, tag); e != nil {
			return p, fmt.Errorf("%s: %w", addr, e)
		}
	}
	return p, nil
}
func (p *player) ask(to netip.AddrPort, tag string) error {
	msg := strings.Repeat("u", 1300)
	p.udp.SetDeadline(time.Now().Add(8 * time.Second))
	if _, e := p.udp.WriteToUDPAddrPort([]byte(msg), to); e != nil {
		return e
	}
	buf := make([]byte, 2048)
	n, from, e := p.udp.ReadFromUDPAddrPort(buf)
	if e != nil || from != to || string(buf[:n]) != tag+msg {
		return fmt.Errorf("reply %d from %v: %w", n, from, e)
	}
	return nil
}
func (p *player) close() {
	for _, c := range p.tcp {
		c.Close()
	}
	if p.udp != nil {
		p.udp.Close()
	}
}

// cut checks that open game connections end and UDP goes silent.
func (p *player) cut(t *testing.T, v *CustomShare, within time.Duration) {
	t.Helper()
	end := time.Now().Add(within)
	for _, c := range p.tcp {
		c.SetDeadline(end)
		if _, e := io.Copy(io.Discard, c); isTimeoutMC(e) {
			t.Fatal("TCP connection survived")
		}
	}
	for _, m := range v.Ports {
		if m.Proto != "udp" {
			continue
		}
		to := netip.AddrPortFrom(netip.MustParseAddr(v.IP), uint16(m.Public))
		for quiet := false; !quiet; {
			if time.Now().After(end) {
				t.Fatal("UDP still answered")
			}
			p.udp.WriteToUDPAddrPort([]byte("still there?"), to)
			p.udp.SetReadDeadline(time.Now().Add(250 * time.Millisecond))
			_, _, e := p.udp.ReadFromUDPAddrPort(make([]byte, 2048))
			quiet = e != nil
		}
	}
}

// The acceptance shape: TCP and UDP on one number plus another TCP port, for
// four complete players at once.
func TestCustomSatisfactoryShape(t *testing.T) {
	s, g := customService(t), startGame(t, satisfactory)
	c := customHost(t, s, "host1", g)
	v := must(t, c, shareRequest(g)).Custom
	if v == nil || v.Game != "Satisfactory" || v.Ports[0].Public != v.Ports[1].Public || v.Ports[2].Public != v.Ports[0].Public+1 || v.Page == "" {
		t.Fatalf("share %+v", v)
	}
	if other := must(t, c, Request{Op: "poll"}).Custom; other == nil || other.Page != v.Page {
		t.Fatal("poll lost the share")
	}
	// Nothing answers before the network is confirmed.
	early, e := net.DialTimeout("tcp4", at(v.IP, v.Ports[0].Public), time.Second)
	if e == nil {
		early.SetDeadline(time.Now().Add(2 * time.Second))
		if n, e := early.Read(make([]byte, 8)); n != 0 || isTimeoutMC(e) {
			t.Fatal("reached the game without confirming", n, e)
		}
		early.Close()
	}
	confirmNetwork(t, v.Page)
	players := make([]*player, guestPlayers)
	var wg sync.WaitGroup
	for n := range players {
		wg.Go(func() {
			p, e := joinShare(v)
			players[n] = p
			if e != nil {
				t.Error("player", n, e)
			}
		})
	}
	wg.Wait()
	for _, p := range players {
		defer p.close()
	}
	if t.Failed() {
		return
	}
	// A thirteenth stream does not fit.
	extra, e := net.DialTimeout("tcp4", at(v.IP, v.Ports[0].Public), time.Second)
	if e == nil {
		extra.SetDeadline(time.Now().Add(2 * time.Second))
		if n, e := extra.Read(make([]byte, 8)); n != 0 || isTimeoutMC(e) {
			t.Fatal("over budget", n, e)
		}
		extra.Close()
	}
	if after := must(t, c, Request{Op: "stopSharing"}); after.Custom != nil {
		t.Fatal("still shown")
	}
	for _, p := range players {
		p.cut(t, v, 5*time.Second)
	}
	if res, e := http.Get(v.Page); e != nil || res.StatusCode != 404 {
		t.Fatal("page outlived the share", e)
	}
}

func TestCustomShapes(t *testing.T) {
	for name, maps := range map[string][]GuestMapping{
		"tcp":      {{Proto: "tcp", Port: 23451}},
		"udp":      {{Proto: "udp", Port: 23452}},
		"udp pair": {{Proto: "udp", Port: 23453}, {Proto: "udp", Port: 23454}},
		"both":     {{Proto: "tcp", Port: 23455}, {Proto: "udp", Port: 23455}},
		"four":     {{Proto: "udp", Port: 23456}, {Proto: "tcp", Port: 23457}, {Proto: "udp", Port: 23457}, {Proto: "udp", Port: 23470}},
	} {
		t.Run(name, func(t *testing.T) {
			s, g := customService(t), startGame(t, maps)
			c := customHost(t, s, "host1", g)
			v := must(t, c, shareRequest(g)).Custom
			if v.Page != "" {
				confirmNetwork(t, v.Page)
			}
			if (v.Page == "") != (name == "tcp") {
				t.Fatal("page", v.Page)
			}
			p, e := joinShare(v)
			defer p.close()
			if e != nil {
				t.Fatal(e)
			}
		})
	}
}

// Each way the shared program can change ends live traffic of both protocols
// without any help from the page.
func TestCustomCutoff(t *testing.T) {
	for name, change := range map[string]func(*Client, *fakeGame){
		"restarted": func(_ *Client, g *fakeGame) {
			g.change(func(l []localListener) []localListener {
				for n := range l {
					l[n].PID++
				}
				return l
			})
		},
		"one port gone": func(_ *Client, g *fakeGame) {
			g.change(func(l []localListener) []localListener { return l[:2] })
		},
		"taken over": func(_ *Client, g *fakeGame) {
			g.change(func(l []localListener) []localListener {
				other := l[1]
				other.PID = 7
				return append(l, other)
			})
		},
		"unreadable": func(_ *Client, g *fakeGame) { g.mu.Lock(); g.fail = true; g.mu.Unlock() },
		"signed out": func(c *Client, _ *fakeGame) { c.Handle(Request{Op: "logout"}, nil) },
	} {
		t.Run(name, func(t *testing.T) {
			s, g := customService(t), startGame(t, satisfactory)
			c := customHost(t, s, "host1", g)
			v := must(t, c, shareRequest(g)).Custom
			confirmNetwork(t, v.Page)
			p, e := joinShare(v)
			defer p.close()
			if e != nil {
				t.Fatal(e)
			}
			change(c, g)
			p.cut(t, v, 6*time.Second)
		})
	}
}

// The relay's side: a revoked login and a closing service also cut players.
func TestCustomRelayCutoff(t *testing.T) {
	s, g := customService(t), startGame(t, satisfactory)
	c := customHost(t, s, "host1", g)
	v := must(t, c, shareRequest(g)).Custom
	confirmNetwork(t, v.Page)
	p, e := joinShare(v)
	defer p.close()
	if e != nil {
		t.Fatal(e)
	}
	s.hub.mu.Lock()
	for _, m := range s.gate.hosts {
		s.hub.drop(m.key)
	}
	s.hub.mu.Unlock()
	p.cut(t, v, 14*time.Second)

	s2 := customService(t)
	c2 := customHost(t, s2, "host1", g)
	v = must(t, c2, shareRequest(g)).Custom
	confirmNetwork(t, v.Page)
	p2, e := joinShare(v)
	defer p2.close()
	if e != nil {
		t.Fatal(e)
	}
	s2.Close()
	p2.cut(t, v, 5*time.Second)
}

// Players arrive, leave and confirm while the host starts and stops.
func TestCustomRaces(t *testing.T) {
	s, g := customService(t), startGame(t, satisfactory)
	c := customHost(t, s, "host1", g)
	var share atomic.Pointer[CustomShare]
	ctx, cancel := context.WithCancel(context.Background())
	var wg sync.WaitGroup
	for range 6 {
		wg.Go(func() {
			for ctx.Err() == nil {
				v := share.Load()
				if v == nil {
					time.Sleep(time.Millisecond)
					continue
				}
				r, _ := http.NewRequest("POST", v.Page, nil)
				r.Header.Set("Origin", v.Page[:strings.Index(v.Page, joinPath)])
				if res, e := http.DefaultClient.Do(r); e == nil {
					res.Body.Close()
				}
				if d, e := net.DialTimeout("tcp4", at(v.IP, v.Ports[2].Public), time.Second); e == nil {
					d.SetDeadline(time.Now().Add(100 * time.Millisecond))
					io.WriteString(d, "x")
					io.ReadAll(d)
					d.Close()
				}
				if u, e := net.Dial("udp4", at(v.IP, v.Ports[1].Public)); e == nil {
					u.SetDeadline(time.Now().Add(20 * time.Millisecond))
					u.Write([]byte("x"))
					u.Read(make([]byte, 64))
					u.Close()
				}
			}
		})
	}
	for range 5 {
		var v Screen
		var e error
		for range 50 { // the relay may still be closing the last share
			if v, e = c.Handle(shareRequest(g), nil); e == nil {
				break
			}
			time.Sleep(50 * time.Millisecond)
		}
		if e != nil {
			t.Fatal(e)
		}
		share.Store(v.Custom)
		time.Sleep(150 * time.Millisecond)
		must(t, c, Request{Op: "stopSharing"})
	}
	cancel()
	wg.Wait()
	// Every stream and lease was given back.
	for end := time.Now().Add(5 * time.Second); ; time.Sleep(20 * time.Millisecond) {
		s.hub.mu.Lock()
		hosts, pending := len(s.gate.hosts), len(s.gate.pending)
		s.hub.mu.Unlock()
		s.hub.relay.mu.Lock()
		pairs := len(s.hub.relay.pairs)
		s.hub.relay.mu.Unlock()
		if hosts+pending+pairs == 0 {
			break
		}
		if time.Now().After(end) {
			t.Fatal("left behind", hosts, pending, pairs)
		}
	}
}

func TestCustomRefusals(t *testing.T) {
	s := customService(t)
	g := startGame(t, []GuestMapping{{Proto: "udp", Port: 23461}, {Proto: "tcp", Port: 23462}})
	c := customHost(t, s, "host1", g)
	ip := netip.MustParseAddr(gameIP)
	g.change(func(l []localListener) []localListener {
		return append(l, localListener{"tcp", ip, 25575, gamePID, "mygame"}, localListener{"tcp", ip, 23470, 0, ""},
			localListener{"tcp", ip, 23480, 77, "java"}, localListener{"tcp", ip, 23481, 77, "java"},
			localListener{"udp", ip, 23490, gamePID, "mygame"}, localListener{"udp", netip.IPv4Unspecified(), 23490, 78, "other"}, localListener{"udp", ip, 23490, 79, "third"})
	})
	room := Room{Game: "Minecraft", Session: "s", Address: "192.168.1.2:23480"}
	base := func() *CustomRequest { return shareRequest(g).Custom }
	for name, edit := range map[string]func(*CustomRequest){
		"unconfirmed":   func(q *CustomRequest) { q.Confirm = false },
		"no name":       func(q *CustomRequest) { q.Name = " " },
		"no ports":      func(q *CustomRequest) { q.Ports = nil },
		"duplicate":     func(q *CustomRequest) { q.Ports = append(q.Ports, q.Ports[0]) },
		"other program": func(q *CustomRequest) { q.PID++ },
		"console":       func(q *CustomRequest) { q.Ports = []GuestMapping{{Proto: "tcp", Port: 25575}} },
		"unknown":       func(q *CustomRequest) { q.PID, q.Ports = 0, []GuestMapping{{Proto: "tcp", Port: 23470}} },
		"own server":    func(q *CustomRequest) { q.PID, q.Ports = 77, []GuestMapping{{Proto: "tcp", Port: 23480}} },
		"own console":   func(q *CustomRequest) { q.PID, q.Ports = 77, []GuestMapping{{Proto: "tcp", Port: 23481}} },
		"ambiguous":     func(q *CustomRequest) { q.Ports = []GuestMapping{{Proto: "udp", Port: 23490}} },
		"same number":   func(q *CustomRequest) { q.Same = true },
		"five": func(q *CustomRequest) {
			for n := range 3 {
				q.Ports = append(q.Ports, GuestMapping{Proto: "tcp", Port: 23470 + n})
			}
		},
	} {
		q := base()
		edit(q)
		if v, e := c.Handle(Request{Op: "shareCustom", Custom: q}, []Room{room}); e == nil {
			t.Error("accepted", name, v.Custom)
		}
	}
	q := base()
	q.PID, q.Ports, q.Unknown = 0, []GuestMapping{{Proto: "tcp", Port: 23470}}, true
	if v := must(t, c, Request{Op: "shareCustom", Custom: q}); v.Custom.Process != "" {
		t.Fatal("unknown program named")
	}
	if _, e := c.Handle(shareRequest(g), nil); e == nil {
		t.Fatal("two shares")
	}
	fail(t, c, Request{Op: "guestMap", Mappings: satisfactory})
	phone := &Client{Home: t.TempDir(), Companion: true, listeners: g.list}
	fail(t, phone, Request{Op: "findServers"})
	fail(t, phone, shareRequest(g))
}

func TestCustomSameNumbers(t *testing.T) {
	s := customService(t)
	first := s.gate.ports.first
	g := startGame(t, []GuestMapping{{Proto: "tcp", Port: first + 3}, {Proto: "udp", Port: first + 3}, {Proto: "tcp", Port: first + 9}})
	for n := range g.seen {
		g.seen[n].Process = "FactoryServer-Win64-Shipping-Cmd.exe"
	}
	c := customHost(t, s, "host1", g)
	v := must(t, c, shareRequest(g)).Custom // forced by the program, not asked for
	for _, p := range v.Ports {
		if p.Public != p.Port {
			t.Fatal("number changed", p)
		}
	}
	confirmNetwork(t, v.Page)
	p, e := joinShare(v)
	p.close()
	if e != nil {
		t.Fatal(e)
	}
	must(t, c, Request{Op: "stopSharing"})
	// Its owner may return during the cooling time. Nobody else may.
	again := false
	for range 50 { // the relay may still be closing the last share
		v2, e := c.Handle(shareRequest(g), nil)
		if again = e == nil; again {
			if v2.Custom.Page == v.Page {
				t.Fatal("old confirmation link still valid")
			}
			must(t, c, Request{Op: "stopSharing"})
			break
		}
		time.Sleep(50 * time.Millisecond)
	}
	if !again {
		t.Fatal("the owner could not return")
	}
	other := customHost(t, s, "host2", g)
	if _, e := other.Handle(shareRequest(g), nil); e == nil || !strings.Contains(e.Error(), "recently") {
		t.Fatal("reused another host's ports", e)
	}
	real := startGame(t, satisfactory)
	real.seen[0].Process, real.seen[1].Process, real.seen[2].Process = "FactoryServer", "FactoryServer", "FactoryServer"
	third := customHost(t, s, "host3", real)
	if _, e := third.Handle(shareRequest(real), nil); e == nil || !strings.Contains(e.Error(), "same port numbers") {
		t.Fatal("standard Satisfactory ports cannot work", e)
	}
}

// testPorts returns a port pool whose page is bound but not served.
func testPorts(t *testing.T) *guestPorts {
	for range 40 {
		first := 20000 + 32*rand.IntN(370)
		ip := netip.MustParseAddr("127.0.0.1")
		if page, e := openJoinPage(ip, first+2*guestPairs-1); e == nil {
			t.Cleanup(func() { page.Close() })
			return &guestPorts{ip: ip, first: first, page: page}
		}
	}
	t.Fatal("no free guest range")
	return nil
}

func TestMappedAllOrNothing(t *testing.T) {
	g := testPorts(t)
	at := func(o int) GuestMapping { return GuestMapping{Proto: "tcp", Port: g.first + o} }
	block, e := net.Listen("tcp4", fmt.Sprintf("127.0.0.1:%d", g.first+5))
	if e != nil {
		t.Skip(e)
	}
	defer block.Close()
	maps := []GuestMapping{at(4), {Proto: "udp", Port: g.first + 4}, at(5)}
	if _, e := g.acquireMapped(maps, true, "a", [guestPairs]bool{}, -1); e == nil {
		t.Fatal("partial share")
	}
	if len(g.page.leases) != 0 || !g.next[2].IsZero() {
		t.Fatal("failed share kept something")
	}
	block.Close()
	l, e := g.acquireMapped(maps, true, "a", [guestPairs]bool{}, -1)
	if e != nil {
		t.Fatal("ports leaked by the failed share:", e)
	}
	l.close()
	if len(g.page.leases) != 0 {
		t.Fatal("page kept a closed share")
	}
	if _, e = g.acquireMapped([]GuestMapping{at(31)}, true, "a", [guestPairs]bool{}, -1); e == nil {
		t.Fatal("shared the page's port")
	}
	// A cooling pool runs out, and never repeats a number.
	seen := map[int]bool{4: true, 5: true}
	for {
		l, e := g.acquireMapped([]GuestMapping{{Proto: "udp", Port: 9000}, {Proto: "udp", Port: 9001}}, false, "b", [guestPairs]bool{}, -1)
		if e != nil {
			break
		}
		for _, m := range l.maps {
			if o := m.Public - g.first; seen[o] || o > 30 {
				t.Fatal("repeated or reserved", o)
			} else {
				seen[o] = true
			}
		}
		l.close()
	}
	if len(seen) < 20 {
		t.Fatal("pool ended early", len(seen))
	}
}

func TestJoinPage(t *testing.T) {
	s, g := customService(t), startGame(t, []GuestMapping{{Proto: "udp", Port: 23465}})
	c := customHost(t, s, "host1", g)
	v := must(t, c, shareRequest(g)).Custom
	origin := v.Page[:strings.Index(v.Page, joinPath)]
	ask := func(method, url, host, origin string) int {
		r, _ := http.NewRequest(method, url, nil)
		r.Host = host
		if origin != "" {
			r.Header.Set("Origin", origin)
		}
		res, e := http.DefaultClient.Do(r)
		if e != nil {
			t.Fatal(e)
		}
		defer res.Body.Close()
		body, _ := io.ReadAll(res.Body)
		if bytes.Contains(body, []byte("Our server")) || res.StatusCode != 200 && bytes.Contains(body, []byte("23465")) {
			t.Fatal("page leaked", string(body))
		}
		return res.StatusCode
	}
	for _, tc := range []struct {
		method, url, host, origin string
		want                      int
	}{
		{"GET", v.Page, "", "", 200},
		{"GET", origin + "/join/" + secret(), "", "", 404},
		{"GET", origin + "/join", "", "", 404},
		{"GET", origin + "/", "", "", 404},
		{"GET", v.Page, "evil.example", "", 404},
		{"POST", v.Page, "", "", 403},
		{"POST", v.Page, "", "http://evil.example", 403},
		{"POST", v.Page, "", "null", 403},
		{"PUT", v.Page, "", origin, 403},
	} {
		if got := ask(tc.method, tc.url, tc.host, tc.origin); got != tc.want {
			t.Fatal(tc, got)
		}
	}
	p := s.gate.ports.page
	p.mu.Lock()
	l := p.leases[strings.TrimPrefix(v.Page, origin+joinPath)]
	p.mu.Unlock()
	if l.allowed(netip.MustParseAddr("127.0.0.1")) {
		t.Fatal("approved by a bad request")
	}
	if got := ask("POST", v.Page, "", origin); got != 200 || !l.allowed(netip.MustParseAddr("127.0.0.1")) {
		t.Fatal("not approved", got)
	}
	last := 0
	for range pageRequests {
		last = ask("GET", v.Page, "", "")
	}
	if last != 429 {
		t.Fatal("no rate limit", last)
	}
	// A full visitor table refuses newcomers and recovers.
	now := time.Now()
	p2 := &joinPage{seen: map[netip.Addr]*pageVisits{}}
	ip := func(n int) netip.Addr { return netip.AddrFrom4([4]byte{10, 0, byte(n >> 8), byte(n)}) }
	for n := range pageSources {
		if !p2.visit(ip(n), now) {
			t.Fatal("refused early")
		}
	}
	if p2.visit(ip(pageSources), now) || !p2.visit(ip(pageSources), now.Add(2*time.Minute)) || len(p2.seen) != 1 {
		t.Fatal("visitor table", len(p2.seen))
	}
}

func TestMappedLimits(t *testing.T) {
	for want, maps := range map[int][]GuestMapping{12: satisfactory, 4: {{Proto: "udp"}, {Proto: "udp"}}, 16: {{Proto: "tcp"}, {Proto: "tcp"}, {Proto: "tcp"}, {Proto: "udp"}}} {
		if got := guestBudget(maps); got != want {
			t.Fatal(got, want)
		}
	}
	g := &minecraftGate{hosts: map[string]*mcHost{"a": {limit: 12}, "b": {limit: 4}}}
	if !g.roomLocked(12) {
		t.Fatal("two large shares must fit")
	}
	g.hosts["c"] = &mcHost{limit: 12}
	if g.roomLocked(12) || g.roomLocked(8) || !g.roomLocked(4) {
		t.Fatal("budget")
	}
	total := 0
	for range 8 - len(g.hosts) {
		g.hosts[secret()] = &mcHost{limit: 4}
	}
	for _, m := range g.hosts {
		total += m.limit
	}
	if total != 8*mcConnections+extraStreams {
		t.Fatal("total", total)
	}
}

// A guest that sends faster than the host reads cannot fill the relay.
func TestPeerQueueBytes(t *testing.T) {
	s := customService(t)
	pool := testPorts(t)
	l, e := pool.acquireMapped([]GuestMapping{{Proto: "udp", Port: 9000}}, false, "a", [guestPairs]bool{}, -1)
	if e != nil {
		t.Fatal(e)
	}
	ctx, cancel := context.WithCancel(context.Background())
	m := &mcHost{direct: true, limit: 4, device: device{Owner: "a", ID: "a", Expires: time.Now().Unix() + 60}, key: "k", ctx: ctx, requests: make(chan guestCall, 4)}
	s.hub.mu.Lock()
	s.hub.db.Devices["k"] = m.device
	s.gate.hosts["n"] = m
	s.hub.mu.Unlock()
	done := make(chan struct{})
	go func() { l.serve(ctx, s, "n"); close(done) }()
	l.approve(netip.MustParseAddr("127.0.0.1"))
	u, _ := net.Dial("udp4", fmt.Sprintf("127.0.0.1:%d", l.maps[0].Public))
	defer u.Close()
	big := make([]byte, 60000)
	for range 40 {
		u.Write(big)
		time.Sleep(2 * time.Millisecond)
	}
	if call := <-m.requests; !call.UDP || call.Map != 0 || call.ID == "" {
		t.Fatal("call", call)
	}
	l.mu.Lock()
	if len(l.peers) != 1 {
		t.Error("peers", len(l.peers))
	}
	for _, p := range l.peers {
		if n := p.held.Load(); n == 0 || n > maxPeerBytes {
			t.Error("queued bytes", n)
		}
	}
	l.mu.Unlock()
	cancel()
	<-done
}

func TestLegacyShapes(t *testing.T) {
	udp := func(p int) GuestMapping { return GuestMapping{Proto: "udp", Port: p} }
	tcp := func(p int) GuestMapping { return GuestMapping{Proto: "tcp", Port: p} }
	for _, tc := range []struct {
		want string
		maps []GuestMapping
	}{
		{"Terraria", []GuestMapping{tcp(5000)}}, {"Palworld", []GuestMapping{udp(5000)}}, {"Project Zomboid", []GuestMapping{udp(5000), udp(5001)}},
		{"", []GuestMapping{udp(5000), udp(5002)}}, {"", []GuestMapping{tcp(5000), udp(5000)}}, {"", satisfactory},
	} {
		if got := legacyShape(tc.maps); got != tc.want {
			t.Fatal(tc, got)
		}
	}
	// The protocol of a service without mappings, against today's service.
	for name, maps := range map[string][]GuestMapping{"tcp": {tcp(23491)}, "udp": {udp(23492)}, "pair": {udp(23493), udp(23494)}, "both": {tcp(23495), udp(23495)}} {
		t.Run(name, func(t *testing.T) {
			s, g := customService(t), startGame(t, maps)
			c := customHost(t, s, "host1", g)
			var l login
			readLogin(t, c, &l)
			screen := Screen{View: View{GuestPorts: true}}
			c.mu.Lock()
			all, _ := g.list()
			custom, e := c.confirmed(all, shareRequest(g).Custom, &screen)
			if e == nil {
				e = c.startCustom(l, false, custom, &screen)
			}
			c.mu.Unlock()
			if name == "both" {
				if e == nil {
					t.Fatal("unsupported shape sent to an older service")
				}
				return
			}
			if e != nil {
				t.Fatal(e)
			}
			v := screen.Custom
			if name != "tcp" {
				allowGuest(t, strings.TrimSuffix(strings.TrimPrefix(v.Page, "http://"), "/join"))
			}
			p, e := joinShare(v)
			defer p.close()
			if e != nil {
				t.Fatal(e)
			}
			must(t, c, Request{Op: "stopSharing"})
			p.cut(t, v, 5*time.Second)
		})
	}
}

func TestCustomAnswerChecked(t *testing.T) {
	l := login{Address: "192.0.2.1:18881"}
	page := "http://192.0.2.1:32031/join/" + secret()
	good := func() *MappedShare {
		return &MappedShare{IP: "192.0.2.1", Page: page, Ports: []GuestMapping{{"tcp", 7777, 32000}, {"udp", 7777, 32000}, {"tcp", 8888, 32001}}}
	}
	for name, edit := range map[string]func(*MappedShare){
		"":             func(*MappedShare) {},
		"address":      func(m *MappedShare) { m.IP = "198.51.100.1" },
		"missing":      func(m *MappedShare) { m.Ports = m.Ports[:2] },
		"moved":        func(m *MappedShare) { m.Ports[1].Public = 32002 },
		"low":          func(m *MappedShare) { m.Ports[0].Public, m.Ports[1].Public = 80, 80 },
		"swapped":      func(m *MappedShare) { m.Ports[0].Proto = "udp" },
		"overlap":      func(m *MappedShare) { m.Ports[2].Public = 32000 },
		"page host":    func(m *MappedShare) { m.Page = "http://198.51.100.1:32031/join/" + secret() },
		"page path":    func(m *MappedShare) { m.Page = page + "\nhttp://evil.example" },
		"page missing": func(m *MappedShare) { m.Page = "" },
	} {
		a := good()
		edit(a)
		if got := (&customShare{maps: satisfactory}).accept(l, View{Mapped: a}, true, false); got != (name == "") {
			t.Error(name, got)
		}
	}
	if (&customShare{maps: satisfactory}).accept(l, View{Mapped: good()}, true, true) || (&customShare{maps: satisfactory}).accept(l, View{}, true, false) {
		t.Error("accepted changed numbers or no answer")
	}
}

func TestResolveTarget(t *testing.T) {
	ip := netip.MustParseAddr
	l := func(at string, pid int) localListener { return localListener{"udp", ip(at), 9000, pid, "g"} }
	for _, tc := range []struct {
		want string
		all  []localListener
	}{
		{"127.0.0.1:9000", []localListener{l("0.0.0.0", 1)}},
		{"[::1]:9000", []localListener{l("::", 1)}},
		{"127.0.0.1:9000", []localListener{l("::", 1), l("0.0.0.0", 1)}},
		{"192.168.1.5:9000", []localListener{l("192.168.1.5", 1)}},
		{"127.0.0.1:9000", []localListener{l("192.168.1.5", 1), l("127.0.0.1", 1)}},
		{"", []localListener{l("0.0.0.0", 1), l("127.0.0.1", 2)}},
		{"", []localListener{l("0.0.0.0", 1), l("0.0.0.0", 2)}},
		{"127.0.0.1:9000", []localListener{l("0.0.0.0", 1), l("::", 2)}},
		{"", []localListener{l("224.0.0.251", 1)}},
		{"", nil},
	} {
		got, ok := resolveTarget(tc.all, GuestMapping{Proto: "udp", Port: 9000}, 1)
		if ok != (tc.want != "") || ok && got.String() != tc.want {
			t.Error(tc, got, ok)
		}
	}
}

func TestListServers(t *testing.T) {
	any4 := netip.IPv4Unspecified()
	got := listServers([]localListener{
		{"tcp", any4, 22, 0, ""}, {"tcp", any4, 9999, 0, ""}, {"tcp", any4, 5432, 5, "postgres"},
		{"udp", any4, 41000, 9, "zgame"}, {"tcp", any4, 8888, 8, "FactoryServer.exe"}, {"udp", any4, 7777, 8, "FactoryServer.exe"},
		{"tcp", any4, 7777, 8, "FactoryServer.exe"}, {"tcp", netip.IPv6Unspecified(), 7777, 8, "FactoryServer.exe"},
	}, nil)
	if len(got) != 4 || got[0].Game != "Satisfactory" || !got[0].Same || len(got[0].Ports) != 3 || got[0].Ports[1] != (LocalPort{Proto: "udp", Port: 7777, Hint: true}) ||
		got[1].Process != "zgame" || got[2].PID != 0 || got[2].Ports[0].Refused == "" || got[2].Ports[1].Refused != "" || got[3].Ports[0].Refused == "" {
		t.Fatalf("%+v", got)
	}
	none := func(localListener) bool { return false }
	for _, port := range []int{22, 1023, 3389, 5900, 5903, 5985, 5986, 3306, 5432, 6379, 27017, 2375, 2376, 8212, 25575, 8798, 18879} {
		if refuseTarget(localListener{"tcp", any4, port, 5, "x"}, none) == "" {
			t.Error("allowed", port)
		}
	}
	for _, m := range []localListener{{"udp", any4, 27015, 5, "srcds"}, {"udp", any4, 34197, 5, "factorio"}, {"tcp", any4, 7777, 5, "x"}, {"tcp", any4, 8888, 5, "x"}} {
		if why := refuseTarget(m, none); why != "" {
			t.Error("refused", m, why)
		}
	}
	for _, m := range []localListener{{"tcp", any4, 27015, 5, "srcds"}, {"tcp", any4, 7000, 5, "sshd"}, {"tcp", any4, 7000, 5, "GameHarbor.exe"}} {
		if refuseTarget(m, none) == "" {
			t.Error("allowed", m)
		}
	}
}

func TestParseOwnerTable(t *testing.T) {
	d := binary.LittleEndian.AppendUint32
	port := func(b []byte, p uint16) []byte { return append(binary.BigEndian.AppendUint16(b, p), 0, 0) }
	four := func(b []byte, ip string) []byte { return append(b, netip.MustParseAddr(ip).AsSlice()...) }
	tcp := d(nil, 1)
	tcp = d(tcp, 2)
	tcp = port(four(tcp, "192.168.1.5"), 7777)
	tcp = d(d(d(tcp, 0), 0), 4321)
	tcp6 := d(nil, 1)
	tcp6 = port(d(four(tcp6, "::1"), 0), 7777)
	tcp6 = d(d(port(d(four(tcp6, "::"), 0), 0), 2), 4321)
	udp := d(port(four(d(nil, 9), "0.0.0.0"), 34197), 77) // a count beyond the data
	udp6 := d(port(d(four(d(nil, 1), "::"), 0), 19132), 78)
	for _, tc := range []struct {
		data  []byte
		proto string
		v6    bool
		want  string
	}{{tcp, "tcp", false, "192.168.1.5:7777 4321"}, {tcp6, "tcp", true, "[::1]:7777 4321"}, {udp, "udp", false, "0.0.0.0:34197 77"}, {udp6, "udp", true, "[::]:19132 78"}} {
		got := parseOwnerTable(tc.data, tc.proto, tc.v6)
		if len(got) != 1 || fmt.Sprint(netip.AddrPortFrom(got[0].IP, uint16(got[0].Port)), " ", got[0].PID) != tc.want {
			t.Error(tc.want, got)
		}
	}
	if parseOwnerTable(nil, "tcp", false) != nil {
		t.Error("empty table")
	}
}

func readLogin(t *testing.T, c *Client, l *login) {
	t.Helper()
	data, e := os.ReadFile(filepath.Join(c.Home, "community-login.json"))
	if e == nil {
		e = json.Unmarshal(data, l)
	}
	if e != nil {
		t.Fatal(e)
	}
}
