package social

import (
	"encoding/json"
	"io"
	"net"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func must(t *testing.T, c *Client, q Request, r ...Room) Screen {
	t.Helper()
	v, e := c.Handle(q, r)
	if e != nil {
		t.Fatal(q.Op, e)
	}
	return v
}
func fail(t *testing.T, c *Client, q Request) {
	t.Helper()
	if _, e := c.Handle(q, nil); e == nil {
		t.Fatal("unexpected acceptance", q.Op)
	}
}
func people(t *testing.T, code string) []*Client {
	var out []*Client
	for _, name := range []string{"alex", "sam", "pat"} {
		c := &Client{Home: t.TempDir()}
		t.Cleanup(c.Close)
		must(t, c, Request{Op: "register", Key: code, Name: name})
		out = append(out, c)
	}
	return out
}
func friends(t *testing.T, a, b *Client, an, bn string) {
	must(t, a, Request{Op: "request", Target: bn})
	must(t, b, Request{Op: "accept", Target: an})
}
func TestAccounts(t *testing.T) {
	root := t.TempDir()
	s, e := Start(root, "127.0.0.1:0", "")
	if e != nil {
		t.Fatal(e)
	}
	defer func() { s.Close() }()
	p := people(t, s.Code)
	a, b, c := p[0], p[1], p[2]
	friends(t, a, b, "alex", "sam")
	must(t, b, Request{Op: "profile", Avatar: "🌊", Visible: true, Minecraft: "Sam_123"})
	poll := Request{Op: "poll"}
	if !must(t, a, poll).Friends[0].Online {
		t.Fatal("presence")
	}
	chat := must(t, a, Request{Op: "chat", Target: "sam"}).Current
	fail(t, c, Request{Op: "say", ID: chat, Text: "bad"})
	must(t, a, Request{Op: "say", ID: chat, Text: "Hi"})
	if must(t, b, poll).Unread != 1 || len(must(t, c, poll).Threads) > 0 {
		t.Fatal("privacy")
	}
	must(t, b, Request{Op: "read", ID: chat})
	friends(t, b, c, "sam", "pat")
	friends(t, a, c, "alex", "pat")
	group := must(t, c, Request{Op: "chat", Target: "alex,sam", Text: "Weekend"}).Current
	must(t, c, Request{Op: "say", ID: group, Text: "Ready"})
	if must(t, b, poll).Alerts != 1 {
		t.Fatal("group notifications")
	}
	code := must(t, a, Request{Op: "device"}).Secret
	d := &Client{Home: t.TempDir()}
	must(t, d, Request{Op: "link", Key: code})
	fail(t, &Client{Home: t.TempDir()}, Request{Op: "link", Key: code})
	if len(must(t, d, poll).Threads) != 2 {
		t.Fatal("multi device")
	}
	saved := must(t, d, Request{Op: "backup"}).Secret
	bind := s.listener.Addr().String()
	s.Close()
	next, e := Start(root, bind, "")
	if e != nil {
		t.Fatal(e)
	}
	s = next
	if len(must(t, d, poll).Threads) != 2 {
		t.Fatal("restart")
	}
	f := &Client{Home: t.TempDir()}
	must(t, f, Request{Op: "recover", Key: saved})
	fail(t, a, poll)
	fail(t, d, poll)
	if got := must(t, d, poll); got.Me.Name != "" {
		t.Fatal("revoked client still signed in")
	}
	fresh := must(t, f, Request{Op: "device"}).Secret
	if got := must(t, d, Request{Op: "link", Key: fresh}); got.Me.Name != "alex" {
		t.Fatal("could not link again")
	}
	fail(t, &Client{Home: t.TempDir()}, Request{Op: "recover", Key: saved})
	must(t, b, Request{Op: "block", Target: "alex"})
	fail(t, f, Request{Op: "say", ID: chat, Text: "no"})
	fail(t, f, Request{Op: "request", Target: "sam"})
}
func testGame(t *testing.T, code string) {
	p := people(t, code)
	a, b, c := p[0], p[1], p[2]
	friends(t, a, b, "alex", "sam")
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
			go func() { defer sock.Close(); io.Copy(sock, sock) }()
		}
	}()
	room := Room{Game: "Minecraft", Address: ln.Addr().String(), Version: "26.3", Pack: "Fabulously Optimized 15.0.0", Session: secret()}
	invite := Request{Op: "invite", Target: "sam", Room: Room{Session: room.Session, Relay: true}}
	id := must(t, a, invite, room).Invites[0].ID
	fail(t, c, Request{Op: "join", ID: id})
	if must(t, b, Request{Op: "poll"}).Invites[0].Room.Address != "" {
		t.Fatal("leaked address")
	}
	details := must(t, b, Request{Op: "join", ID: id}).Invites[0].Room
	if details.Version != "26.3" || details.Pack != room.Pack {
		t.Fatal("pack mismatch")
	}
	must(t, a, Request{Op: "poll"}, room)
	for range 2 {
		conn, e := net.DialTimeout("tcp", details.Address, 2*time.Second)
		if e != nil {
			t.Fatal(e)
		}
		conn.SetDeadline(time.Now().Add(7 * time.Second))
		data := strings.Repeat("game", 32000)
		if _, e = io.WriteString(conn, data); e != nil {
			t.Fatal(e)
		}
		got := make([]byte, len(data))
		if _, e = io.ReadFull(conn, got); e != nil || string(got) != data {
			t.Fatal("relay", e)
		}
		conn.Close()
		time.Sleep(450 * time.Millisecond)
	}
	must(t, a, Request{Op: "poll"})
	if len(must(t, b, Request{Op: "poll"}).Invites) != 0 {
		t.Fatal("stale invitation")
	}
}
func TestMinecraftRelay(t *testing.T) {
	code := os.Getenv("GH_TEST_COMMUNITY")
	if code == "" {
		s, e := Start(t.TempDir(), "127.0.0.1:0", "")
		if e != nil {
			t.Fatal(e)
		}
		defer s.Close()
		code = s.Code
	}
	testGame(t, code)
}
func TestRejectWrongCertificate(t *testing.T) {
	s, e := Start(t.TempDir(), "127.0.0.1:0", "")
	if e != nil {
		t.Fatal(e)
	}
	defer s.Close()
	p := strings.Split(s.Code, "/")
	p[2] = strings.Repeat("0", 64)
	c := Client{Home: t.TempDir()}
	fail(t, &c, Request{Op: "register", Name: "sam", Key: strings.Join(p, "/")})
	if _, e = os.Stat(filepath.Join(c.Home, "community-login.json")); !os.IsNotExist(e) {
		t.Fatal("wrong service")
	}
	raw, _ := json.Marshal(s.hub.db.Users)
	if string(raw) != "{}" {
		t.Fatal("unexpected registration")
	}
}
func TestDatagramGame(t *testing.T) {
	service, e := Start(t.TempDir(), "127.0.0.1:0", "")
	if e != nil {
		t.Fatal(e)
	}
	defer service.Close()
	p := people(t, service.Code)
	a, b := p[0], p[1]
	friends(t, a, b, "alex", "sam")
	server, e := net.ListenPacket("udp4", "127.0.0.1:0")
	if e != nil {
		t.Fatal(e)
	}
	defer server.Close()
	go func() {
		data := make([]byte, 5000)
		for {
			n, who, e := server.ReadFrom(data)
			if e != nil {
				return
			}
			server.WriteTo(data[:n], who)
		}
	}()
	room := Room{Game: "Palworld", Address: server.LocalAddr().String(), Session: secret()}
	invite := Request{Op: "invite", Target: "sam", Room: Room{Session: room.Session, Relay: true}}
	if _, err := a.Handle(invite, []Room{room}); err == nil {
		t.Fatal("relayed an unverified game")
	}
	var live atomic.Bool
	a.GameRunning = func(r Room) bool { return r == room && live.Load() }
	state := must(t, a, Request{Op: "poll"}, room)
	if len(state.HomeSessions) != 1 || state.HomeSessions[0] != room.Session {
		t.Fatal("missing home-only warning")
	}
	live.Store(true)
	id := must(t, a, invite, room).Invites[0].ID
	addr := must(t, b, Request{Op: "join", ID: id}).Invites[0].Room.Address
	must(t, a, Request{Op: "poll"}, room)
	c, e := net.Dial("udp4", addr)
	if e != nil {
		t.Fatal(e)
	}
	defer c.Close()
	c.SetDeadline(time.Now().Add(4 * time.Second))
	for _, size := range []int{17, 1200, 6} {
		want := strings.Repeat("q", size)
		if _, e = io.WriteString(c, want); e != nil {
			t.Fatal(e)
		}
		buf := make([]byte, 5000)
		n, e := c.Read(buf)
		if e != nil || string(buf[:n]) != want {
			t.Fatal("UDP failed", e)
		}
	}
	live.Store(false)
	c.SetDeadline(time.Now().Add(250 * time.Millisecond))
	if _, e = c.Write([]byte("stale")); e != nil {
		t.Fatal(e)
	}
	if _, e = c.Read(make([]byte, 128)); !isTimeoutMC(e) {
		t.Fatal("relay survived a change of session", e)
	}
	must(t, a, Request{Op: "close", ID: id}, room)
}
