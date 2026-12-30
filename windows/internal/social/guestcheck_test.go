package social

import (
	"bufio"
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"net"
	"net/netip"
	"os"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func loopbackName(context.Context, string) ([]netip.Addr, error) {
	return []netip.Addr{netip.MustParseAddr("127.0.0.1")}, nil
}

// checkHost shares room through a relay in this process.
func checkHost(t *testing.T, room Room) (*Client, *Service, Screen) {
	t.Helper()
	s, e := StartGuestService(t.TempDir(), "127.0.0.1:0", "", "", false, "127.0.0.1:0", "play.example.org", 32000)
	if e != nil {
		t.Fatal(e)
	}
	t.Cleanup(s.Close)
	c := &Client{Home: t.TempDir(), checks: guestChecks{resolve: loopbackName}}
	t.Cleanup(c.Close)
	op := "shareGame"
	if room.Game == "Minecraft" {
		op = "shareMinecraft"
		c.MinecraftRunning = func(r Room, anyone bool) bool { return !anyone && r == room }
	} else {
		c.GameRunning = func(r Room) bool { return r == room }
	}
	must(t, c, Request{Op: "register", Name: "host1", Key: s.Code}, room)
	c.checks.off = true
	v := must(t, c, Request{Op: op, Room: room}, room)
	c.checks.off = false
	return c, s, v
}

// waitCheck polls as the page does.
func waitCheck(t *testing.T, c *Client, room Room, op string) GuestCheck {
	t.Helper()
	v := must(t, c, Request{Op: op}, room)
	if v.GuestCheck == nil || v.GuestCheck.State != checkRunning || v.GuestCheck.At != 0 {
		t.Fatalf("did not start: %+v", v.GuestCheck)
	}
	for end := time.Now().Add(checkTotal + 2*time.Second); time.Now().Before(end); time.Sleep(20 * time.Millisecond) {
		v = must(t, c, Request{Op: "poll"}, room)
		if v.GuestCheck == nil {
			t.Fatal("lost the check")
		}
		if v.GuestCheck.State != checkRunning {
			if v.GuestCheck.At == 0 {
				t.Fatal("no time")
			}
			return *v.GuestCheck
		}
	}
	t.Fatal("never finished")
	return GuestCheck{}
}
func wantCheck(t *testing.T, got GuestCheck, state, reason string) {
	t.Helper()
	if got.State != state || got.Reason != reason {
		t.Fatalf("got %+v, want %s %s", got, state, reason)
	}
}

func tcpGame(t *testing.T, serve func(net.Conn)) net.Listener {
	t.Helper()
	ln, e := net.Listen("tcp4", "127.0.0.1:0")
	if e != nil {
		t.Fatal(e)
	}
	t.Cleanup(func() { ln.Close() })
	go func() {
		for {
			c, e := ln.Accept()
			if e != nil {
				return
			}
			go func() { defer c.Close(); serve(c) }()
		}
	}()
	return ln
}

// javaGame answers a status request, and fails the test on anything else.
func javaGame(t *testing.T, status func() string) net.Listener {
	return javaGameAt(t, ".play.example.org", status)
}
func javaGameAt(t *testing.T, suffix string, status func() string) net.Listener {
	return tcpGame(t, func(c net.Conn) {
		host, replay, e := minecraftHello(c)
		if e != nil {
			return
		}
		in := bufio.NewReader(replay) // starts again from the hello
		size, _ := binary.ReadUvarint(in)
		in.Discard(int(size))
		var ask [2]byte
		if _, e = io.ReadFull(in, ask[:]); e != nil || ask != [2]byte{1, 0} || !strings.HasSuffix(host, suffix) {
			t.Errorf("not a status request: %q %v %v", host, ask, e)
			return
		}
		text := status()
		body := append(binary.AppendUvarint([]byte{0}, uint64(len(text))), text...)
		c.Write(append(binary.AppendUvarint(nil, uint64(len(body))), body...))
	})
}
func javaText(motd string) string {
	return `{"version":{"name":"1.21","protocol":767},"players":{"max":20,"online":1},"description":"` + motd + `"}`
}
func javaRoom(ln net.Listener) Room {
	return Room{Game: "Minecraft", Session: "world", Address: ln.Addr().String()}
}

func TestGuestCheckStartsWithAddress(t *testing.T) {
	ln := javaGame(t, func() string { return javaText("home") })
	room := javaRoom(ln)
	c, _, _ := checkHost(t, room)
	must(t, c, Request{Op: "stopSharing"}, room)
	v := must(t, c, Request{Op: "shareMinecraft", Room: room}, room)
	if v.MinecraftAddress == "" || v.GuestCheck == nil || v.GuestCheck.State != checkRunning {
		t.Fatalf("no check with the address: %+v", v.GuestCheck)
	}
	first := c.checks.last
	<-first.done
	v = must(t, c, Request{Op: "poll"}, room)
	wantCheck(t, *v.GuestCheck, checkOK, "")
	if c.checks.last != first {
		t.Fatal("a poll repeated the check")
	}
	wantCheck(t, waitCheck(t, c, room, "testGuest"), checkOK, "")
	if v = must(t, c, Request{Op: "stopSharing"}, room); v.GuestCheck != nil {
		t.Fatal("result outlived the address")
	}
	if v = must(t, c, Request{Op: "testGuest"}, room); v.GuestCheck != nil {
		t.Fatal("tested without an address")
	}
}

func TestGuestCheckJavaDynamic(t *testing.T) {
	var n atomic.Int32
	ln := javaGame(t, func() string { return javaText(fmt.Sprint("tip ", n.Add(1))) })
	room := javaRoom(ln)
	c, _, _ := checkHost(t, room)
	wantCheck(t, waitCheck(t, c, room, "poll"), checkOK, "")
}

func TestGuestCheckJavaFailures(t *testing.T) {
	closed := func() string {
		ln, e := net.Listen("tcp4", "127.0.0.1:0")
		if e != nil {
			t.Fatal(e)
		}
		defer ln.Close()
		return ln.Addr().String()
	}
	// remake points the test at another address while the share stays real.
	remake := func(t *testing.T, c *Client, room Room, address string) {
		t.Helper()
		c.mu.Lock()
		m := c.sharing
		c.sharing = &mcShare{ctx: m.ctx, cancel: m.cancel, address: address, room: m.room}
		c.mu.Unlock()
	}
	home := func(t *testing.T) (net.Listener, Room) {
		ln := javaGame(t, func() string { return javaText("home") })
		return ln, javaRoom(ln)
	}
	t.Run("dns", func(t *testing.T) {
		_, room := home(t)
		c, _, _ := checkHost(t, room)
		c.checks.resolve = func(context.Context, string) ([]netip.Addr, error) { return nil, errors.New("no such host") }
		wantCheck(t, waitCheck(t, c, room, "poll"), checkFailed, whyDNS)
	})
	t.Run("blocked port", func(t *testing.T) {
		_, room := home(t)
		c, _, v := checkHost(t, room)
		host, _, _ := net.SplitHostPort(v.MinecraftAddress)
		_, port, _ := net.SplitHostPort(closed())
		remake(t, c, room, net.JoinHostPort(host, port))
		wantCheck(t, waitCheck(t, c, room, "poll"), checkFailed, whyBlocked)
	})
	t.Run("relay drops it", func(t *testing.T) {
		_, room := home(t)
		c, _, v := checkHost(t, room)
		_, port, _ := net.SplitHostPort(v.MinecraftAddress)
		remake(t, c, room, "gone.play.example.org:"+port)
		wantCheck(t, waitCheck(t, c, room, "poll"), checkFailed, whyRelay)
	})
	t.Run("server dies", func(t *testing.T) {
		ln, room := home(t)
		c, _, _ := checkHost(t, room)
		ln.Close()
		wantCheck(t, waitCheck(t, c, room, "poll"), checkFailed, whyServer)
	})
	t.Run("server hangs", func(t *testing.T) {
		ln := tcpGame(t, func(c net.Conn) { io.Copy(io.Discard, c) })
		room := javaRoom(ln)
		c, _, _ := checkHost(t, room)
		start := time.Now()
		wantCheck(t, waitCheck(t, c, room, "poll"), checkFailed, whyServer)
		if time.Since(start) > checkTotal+time.Second {
			t.Fatal("too slow")
		}
	})
	t.Run("hidden status", func(t *testing.T) {
		ln := tcpGame(t, func(c net.Conn) { minecraftHello(c) })
		room := javaRoom(ln)
		c, _, _ := checkHost(t, room)
		wantCheck(t, waitCheck(t, c, room, "poll"), checkUnverified, "")
	})
	t.Run("not a status", func(t *testing.T) {
		ln := javaGame(t, func() string { return "null" })
		room := javaRoom(ln)
		c, _, _ := checkHost(t, room)
		if got := waitCheck(t, c, room, "poll"); got.State == checkOK {
			t.Fatal("accepted an invalid status")
		}
	})
	t.Run("wrong world", func(t *testing.T) {
		_, room := home(t)
		c, _, v := checkHost(t, room)
		other := javaGame(t, func() string { return javaText("someone else") })
		host, _, _ := net.SplitHostPort(v.MinecraftAddress)
		_, port, _ := net.SplitHostPort(other.Addr().String())
		remake(t, c, room, net.JoinHostPort(host, port))
		wantCheck(t, waitCheck(t, c, room, "poll"), checkFailed, whyWorld)
	})
}

func TestGuestCheckStops(t *testing.T) {
	arrived := make(chan struct{}, 8)
	ln := tcpGame(t, func(c net.Conn) { arrived <- struct{}{}; io.Copy(io.Discard, c) })
	room := javaRoom(ln)
	c, _, _ := checkHost(t, room)
	must(t, c, Request{Op: "poll"}, room)
	k := c.checks.last
	<-arrived
	if must(t, c, Request{Op: "testGuest"}, room); c.checks.last != k {
		t.Fatal("two at once")
	}
	start := time.Now()
	v := must(t, c, Request{Op: "stopSharing"}, room)
	select {
	case <-k.done:
	case <-time.After(2 * time.Second):
		t.Fatal("kept running")
	}
	if v.GuestCheck != nil || time.Since(start) > 2*time.Second || k.result.State != checkRunning {
		t.Fatalf("stale result %+v", k.result)
	}
}

func TestGuestCheckRefusesPrivateNames(t *testing.T) {
	m := &mcShare{address: "a.play.example.org", room: Room{Game: "Minecraft"}}
	for relay, ok := range map[string]bool{"155.138.135.102:18880": false, "192.168.1.9:18880": true} {
		target := newGuestTarget(m, relay, func(context.Context, string) ([]netip.Addr, error) {
			return []netip.Addr{netip.MustParseAddr("192.168.1.1")}, nil
		})
		if ap, got := target.locate(t.Context(), target.ports[0].address); got != ok || ap.Port() != 25565 {
			t.Fatal(relay, ap, got)
		}
	}
}

func TestGuestCheckTerraria(t *testing.T) {
	var early, bad, mute atomic.Bool
	ln := tcpGame(t, func(c net.Conn) {
		if early.Load() {
			c.Write([]byte("hello"))
			return
		}
		var size [2]byte
		if _, e := io.ReadFull(c, size[:]); e != nil {
			return
		}
		body := make([]byte, binary.LittleEndian.Uint16(size[:])-2)
		if _, e := io.ReadFull(c, body); e != nil || string(body) != "\x01\x09Terraria0" {
			t.Errorf("not a version hello: %q %v", body, e)
			return
		}
		if mute.Load() {
			io.Copy(io.Discard, c)
		} else if bad.Load() {
			c.Write([]byte("HTTP/1.1 400"))
		} else {
			c.Write([]byte{6, 0, 2, 0, 1, 'x'})
		}
		io.Copy(io.Discard, c)
	})
	room := Room{Game: "Terraria", Session: "t", Address: ln.Addr().String()}
	c, _, _ := checkHost(t, room)
	wantCheck(t, waitCheck(t, c, room, "poll"), checkOK, "")
	early.Store(true)
	wantCheck(t, waitCheck(t, c, room, "testGuest"), checkOK, "")
	early.Store(false)
	bad.Store(true)
	wantCheck(t, waitCheck(t, c, room, "testGuest"), checkReachable, "")
	bad.Store(false)
	mute.Store(true)
	wantCheck(t, waitCheck(t, c, room, "testGuest"), checkFailed, whyServer)
	ln.Close()
	wantCheck(t, waitCheck(t, c, room, "testGuest"), checkFailed, whyServer)
}

// steamGame counts packets and answers with a challenge first, as Steam does.
type steamGame struct {
	*net.UDPConn
	mu      sync.Mutex
	name    string
	packets int
}

func startSteamGame(t *testing.T, name string) *steamGame {
	t.Helper()
	c, e := net.ListenUDP("udp4", &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1)})
	if e != nil {
		t.Fatal(e)
	}
	t.Cleanup(func() { c.Close() })
	g := &steamGame{UDPConn: c, name: name}
	go func() {
		buf := make([]byte, 2048)
		for {
			n, from, e := c.ReadFromUDPAddrPort(buf)
			if e != nil {
				return
			}
			if !isSteamInfo(buf[:n]) {
				t.Errorf("sent %q to a live game", buf[:n])
			}
			g.mu.Lock()
			g.packets++
			name := g.name
			g.mu.Unlock()
			switch {
			case name == "":
			case n == len(steamInfo):
				c.WriteToUDPAddrPort([]byte("\xff\xff\xff\xffA1234"), from)
			case bytes.HasSuffix(buf[:n], []byte("1234")):
				c.WriteToUDPAddrPort([]byte("\xff\xff\xff\xffI\x11"+name+"\x00map\x00zomboid\x00Project Zomboid\x00\x00\x00"), from)
			}
		}
	}()
	return g
}
func (g *steamGame) set(name string) { g.mu.Lock(); defer g.mu.Unlock(); g.name = name }

// slotsFree waits for the relay to give the test's place back.
func slotsFree(t *testing.T, s *Service) {
	t.Helper()
	used := -1
	for end := time.Now().Add(3 * time.Second); time.Now().Before(end); time.Sleep(20 * time.Millisecond) {
		used = 0
		s.hub.mu.Lock()
		for _, m := range s.gate.hosts {
			used += m.sockets
		}
		s.hub.mu.Unlock()
		if used == 0 {
			return
		}
	}
	t.Fatal("still holding relay connections: ", used)
}

func TestGuestCheckZomboid(t *testing.T) {
	g := startSteamGame(t, "Safe house")
	room := Room{Game: "Project Zomboid", Session: "z", Address: g.LocalAddr().String()}
	c, s, _ := checkHost(t, room)
	// More runs than the relay has connections for this host.
	wantCheck(t, waitCheck(t, c, room, "poll"), checkOK, "")
	for range mcConnections + 1 {
		slotsFree(t, s)
		wantCheck(t, waitCheck(t, c, room, "testGuest"), checkOK, "")
	}
	g.set("") // Steam queries off
	wantCheck(t, waitCheck(t, c, room, "testGuest"), checkReachable, "")
	slotsFree(t, s)
	g.Close()
	wantCheck(t, waitCheck(t, c, room, "testGuest"), checkFailed, whyServer)
}

func TestGuestCheckPalworld(t *testing.T) {
	g := startSteamGame(t, "")
	room := Room{Game: "Palworld", Session: "p", Address: g.LocalAddr().String()}
	c, s, _ := checkHost(t, room)
	wantCheck(t, waitCheck(t, c, room, "poll"), checkReachable, "")
	slotsFree(t, s)
	g.mu.Lock()
	if g.packets < 1 || g.packets > 3 {
		t.Fatal("packets", g.packets)
	}
	g.mu.Unlock()
	g.set("answers") // even so, this is not proof of the game itself
	wantCheck(t, waitCheck(t, c, room, "testGuest"), checkReachable, "")
	g.Close()
	wantCheck(t, waitCheck(t, c, room, "testGuest"), checkFailed, whyServer)
}

// The page opens but UDP goes nowhere, as behind a TCP-only firewall rule.
func TestGuestCheckUDPBlocked(t *testing.T) {
	for _, silent := range []bool{true, false} {
		g := startSteamGame(t, "Safe house")
		sink, e := net.ListenUDP("udp4", &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1)})
		if e != nil {
			t.Fatal(e)
		}
		defer sink.Close()
		address := sink.LocalAddr().String()
		page, e := net.Listen("tcp4", address)
		if e != nil {
			t.Skip("port in use")
		}
		defer page.Close()
		if !silent {
			sink.Close()
		}
		go func() {
			for {
				c, e := page.Accept()
				if e != nil {
					return
				}
				bufio.NewReader(c).ReadString('\n')
				io.WriteString(c, "HTTP/1.1 200 OK\r\nConnection: close\r\n\r\nGame Harbor")
				c.(*net.TCPConn).CloseWrite()
				time.AfterFunc(time.Second, func() { c.Close() })
			}
		}()
		m := &mcShare{ctx: t.Context(), address: address, room: Room{Game: "Project Zomboid", Address: g.LocalAddr().String()}}
		ctx, cancel := context.WithTimeout(t.Context(), checkTotal)
		defer cancel()
		wantCheck(t, newGuestTarget(m, address, nil).run(ctx), checkFailed, whyBlocked)
	}
}

func TestGuestCheckFull(t *testing.T) {
	g := startSteamGame(t, "Safe house")
	room := Room{Game: "Project Zomboid", Session: "z", Address: g.LocalAddr().String()}
	c, _, _ := checkHost(t, room)
	c.sharing.open.Store(mcConnections)
	wantCheck(t, waitCheck(t, c, room, "poll"), checkUnverified, whyFull)
	if g.packets != 0 {
		t.Fatal("took a player's place")
	}
}

func TestGuestCheckGeneric(t *testing.T) {
	game := tcpGame(t, func(c net.Conn) {
		if n, _ := c.Read(make([]byte, 1)); n != 0 {
			t.Error("sent data to an unknown game")
		}
	})
	drop := tcpGame(t, func(net.Conn) {})
	gone := tcpGame(t, func(net.Conn) {})
	gone.Close()
	at := func(l net.Listener) string { return l.Addr().String() }
	good := guestPort{"tcp", at(game), at(game)}
	for _, tc := range []struct {
		ports         []guestPort
		state, reason string
	}{
		{[]guestPort{good, good}, checkReachable, ""},
		{[]guestPort{good, {"udp", at(gone), at(gone)}}, checkUnverified, ""},
		{[]guestPort{good, {"tcp", at(gone), at(game)}}, checkFailed, whyBlocked},
		{[]guestPort{{"tcp", at(drop), at(game)}}, checkFailed, whyRelay},
		{[]guestPort{{"tcp", at(drop), at(gone)}}, checkFailed, whyServer},
	} {
		m := &mcShare{ctx: t.Context(), address: at(game), room: Room{Game: "Something new"}}
		target := newGuestTarget(m, "127.0.0.1:1", nil)
		target.ports = tc.ports
		ctx, cancel := context.WithTimeout(t.Context(), checkTotal)
		wantCheck(t, target.run(ctx), tc.state, tc.reason)
		cancel()
	}
}

// Opt in with a real Terraria server on a loopback port.
func TestGuestCheckLiveTerraria(t *testing.T) {
	port := os.Getenv("HARBOR_QA_TERRARIA_PORT")
	if port == "" {
		t.Skip("set HARBOR_QA_TERRARIA_PORT for a local Terraria server")
	}
	room := Room{Game: "Terraria", Session: "t", Address: net.JoinHostPort("127.0.0.1", port)}
	c, s, _ := checkHost(t, room)
	wantCheck(t, waitCheck(t, c, room, "poll"), checkOK, "")
	slotsFree(t, s)
}

func TestJoinGameCount(t *testing.T) {
	ln := javaGameAt(t, "127.0.0.1", func() string { return `{"players":{"online":2,"max":8,"sample":[{"name":"private"}]}}` })
	b := &bridge{guest: true, minecraft: true, listener: ln}
	c := Client{streams: map[string]*bridge{"accepted": b}}
	for _, id := range []string{"", "127.0.0.1:25565", "expired"} {
		if _, err := c.Handle(Request{Op: "gameStatus", ID: id}, nil); err == nil {
			t.Fatal("accepted unowned target")
		}
	}
	q := Request{Op: "gameStatus", ID: "accepted"}
	v, err := c.Handle(q, nil)
	if err != nil || v.PlayerCount != "2 / 8 players" || v.Connection != "online" {
		t.Fatal(v, err)
	}
	b.state = linkReady
	if _, err = c.Handle(q, nil); err == nil {
		t.Fatal("interrupted a game")
	}
	b.state = linkWaiting
	b.minecraft = false
	if _, err = c.Handle(q, nil); err == nil {
		t.Fatal("contacted another game")
	}
}
