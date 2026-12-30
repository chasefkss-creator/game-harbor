package social

import (
	"fmt"
	"io"
	"net"
	"net/http"
	"net/netip"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func guestTest(t *testing.T, room Room) (*Client, string, *atomic.Bool) {
	t.Helper()
	s, e := StartGuestService(t.TempDir(), "127.0.0.1:0", "", "", false, "127.0.0.1:0", "play.example.org", 32000)
	if e != nil {
		t.Fatal(e)
	}
	t.Cleanup(s.Close)
	var live atomic.Bool
	c := &Client{checks: guestChecks{off: true}, Home: t.TempDir(), GameRunning: func(r Room) bool { return r == room && live.Load() }}
	t.Cleanup(c.Close)
	v := must(t, c, Request{Op: "register", Name: "host1", Key: s.Code}, room)
	if !v.GuestPorts || len(v.GuestGames) != 0 {
		t.Fatal("unverified room")
	}
	q := Request{Op: "shareGame", Room: Room{Game: room.Game, Session: room.Session, Address: "127.0.0.1:1"}}
	if _, e = c.Handle(q, []Room{room}); e == nil {
		t.Fatal("unverified game shared")
	}
	live.Store(true)
	v = must(t, c, q, room)
	if v.GuestSession != room.Session || len(v.GuestGames) != 1 || v.GuestAddress == "" || v.MinecraftAddress != "" {
		t.Fatalf("guest state %+v", v.GuestGames)
	}
	return c, v.GuestAddress, &live
}

func TestTerrariaGuests(t *testing.T) {
	ln, e := net.Listen("tcp4", "127.0.0.1:0")
	if e != nil {
		t.Fatal(e)
	}
	defer ln.Close()
	go func() {
		for {
			sock, e := ln.Accept()
			if e != nil {
				return
			}
			go func() { defer sock.Close(); sock.Write([]byte("hello")); io.Copy(sock, sock) }()
		}
	}()
	room := Room{Game: "Terraria", Session: "local", Address: ln.Addr().String()}
	c, addr, live := guestTest(t, room)
	var sockets []net.Conn
	for i := 0; i < 2; i++ {
		sock, e := net.DialTimeout("tcp4", addr, time.Second)
		if e != nil {
			t.Fatal(e)
		}
		defer sock.Close()
		sockets = append(sockets, sock)
		sock.SetDeadline(time.Now().Add(5 * time.Second))
		greeting := make([]byte, 5)
		if _, err := io.ReadFull(sock, greeting); err != nil || string(greeting) != "hello" {
			t.Fatal("server-first greeting", err)
		}
		msg := fmt.Sprintf("player%d", i)
		sock.Write([]byte(msg))
		buf := make([]byte, len(msg))
		if _, e = io.ReadFull(sock, buf); e != nil || string(buf) != msg {
			t.Fatal("unexpected game data", e)
		}
	}
	live.Store(false)
	if v := must(t, c, Request{Op: "poll"}, room); v.GuestAddress != "" {
		t.Fatal("stale address")
	}
	for _, sock := range sockets {
		if _, e = sock.Read(make([]byte, 1)); e == nil || isTimeoutMC(e) {
			t.Fatal("still open", e)
		}
	}
}

func allowGuest(t *testing.T, addr string) {
	t.Helper()
	client := http.Client{Timeout: 3 * time.Second}
	url := "http://" + addr + "/join"
	for _, tc := range []struct {
		method, origin string
		status         int
	}{{"GET", "", 200}, {"POST", "http://bad.invalid", 403}, {"POST", "http://" + addr, 200}} {
		r, _ := http.NewRequest(tc.method, url, nil)
		r.Header.Set("Origin", tc.origin)
		res, e := client.Do(r)
		if e != nil {
			t.Fatal(e)
		}
		io.Copy(io.Discard, res.Body)
		res.Body.Close()
		if res.StatusCode != tc.status {
			t.Fatal(res.Status)
		}
	}
}
func udpGameEcho(t *testing.T, n int) string {
	t.Helper()
	for i := 0; i < 32; i++ {
		var ports []*net.UDPConn
		for j := 0; j < n; j++ {
			port := 0
			if j != 0 {
				port = ports[0].LocalAddr().(*net.UDPAddr).Port + j
			}
			sock, e := net.ListenUDP("udp4", &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1), Port: port})
			if e != nil {
				break
			}
			ports = append(ports, sock)
		}
		if len(ports) != n {
			for _, s := range ports {
				s.Close()
			}
			continue
		}
		for j, s := range ports {
			t.Cleanup(func() { s.Close() })
			go func() {
				buf := make([]byte, 2048)
				for {
					size, addr, e := s.ReadFromUDP(buf)
					if e != nil {
						return
					}
					s.WriteToUDP(append([]byte{byte(j)}, buf[:size]...), addr)
				}
			}()
		}
		return ports[0].LocalAddr().String()
	}
	t.Fatal("no local ports")
	return ""
}
func TestDatagramGuests(t *testing.T) {
	for game, n := range map[string]int{"Project Zomboid": 2, "Palworld": 1} {
		t.Run(game, func(t *testing.T) {
			room := Room{Game: game, Session: "active", Address: udpGameEcho(t, n)}
			c, addr, _ := guestTest(t, room)
			ip := netip.MustParseAddrPort(addr)
			peer := func() *net.UDPConn {
				p, e := net.ListenUDP("udp4", &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1)})
				if e != nil {
					t.Fatal(e)
				}
				t.Cleanup(func() { p.Close() })
				return p
			}
			first, second := peer(), peer()
			quiet := func() {
				first.SetDeadline(time.Now().Add(180 * time.Millisecond))
				first.WriteToUDPAddrPort([]byte("drop"), ip)
				if _, _, err := first.ReadFromUDP(make([]byte, 128)); !isTimeoutMC(err) {
					t.Fatal("unexpected access", err)
				}
			}
			quiet()
			allowGuest(t, addr)
			for i, p := range []*net.UDPConn{first, second, first, second} {
				for j := 0; j < n; j++ {
					dst := netip.AddrPortFrom(ip.Addr(), ip.Port()+uint16(j))
					msg := fmt.Sprintf("guest%d%s", i, strings.Repeat("x", 1200))
					p.SetDeadline(time.Now().Add(3 * time.Second))
					if _, e := p.WriteToUDPAddrPort([]byte(msg), dst); e != nil {
						t.Fatal(e)
					}
					buf := make([]byte, 2048)
					size, src, e := p.ReadFromUDPAddrPort(buf)
					if e != nil || src != dst || size != len(msg)+1 || buf[0] != byte(j) || string(buf[1:size]) != msg {
						t.Fatal("wrong peer, payload or port", size, src, e)
					}
				}
			}
			must(t, c, Request{Op: "stopSharing"}, room)
			quiet()
		})
	}
}

func TestGuestConfiguration(t *testing.T) {
	for _, tc := range []struct {
		public    bool
		base      int
		advertise string
	}{
		{true, 32000, ""}, {false, 1023, ""}, {false, 65505, ""}, {false, 25564, ""}, {false, 32000, "127.0.0.2:10000"},
	} {
		s, err := StartGuestService(t.TempDir(), "127.0.0.1:0", "", tc.advertise, tc.public, "127.0.0.1:25565", "play.example.org", tc.base)
		if err == nil {
			s.Close()
			t.Fatal("accepted invalid configuration", tc)
		}
	}
	s, e := StartMinecraftService(t.TempDir(), "127.0.0.1:0", "", "", false, "127.0.0.1:0", "play.example.org")
	if e != nil {
		t.Fatal(e)
	}
	defer s.Close()
	c := &Client{Home: t.TempDir(), GameRunning: func(Room) bool { return true }}
	defer c.Close()
	r := Room{Game: "Terraria", Session: "active", Address: "127.0.0.1:7777"}
	v := must(t, c, Request{Op: "register", Name: "host1", Key: s.Code}, r)
	if v.GuestPorts || len(v.GuestGames) != 0 {
		t.Fatal("guest ports enabled by default")
	}
	if _, err := c.Handle(Request{Op: "shareGame", Room: r}, []Room{r}); err == nil {
		t.Fatal("shared despite disabled ports")
	}
	var pool guestPorts
	for i := range pool.next {
		pool.next[i] = time.Now().Add(time.Minute)
	}
	if _, err := pool.acquire("Terraria"); err == nil {
		t.Fatal("reused cooling port")
	}
}
