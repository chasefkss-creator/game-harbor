package social

import (
	"bufio"
	"bytes"
	"crypto/rsa"
	"crypto/x509"
	"encoding/binary"
	"errors"
	"io"
	"math/big"
	"net"
	"net/netip"
	"os"
	"runtime"
	"sync/atomic"
	"testing"
	"time"
)

func TestLANLocalOwner(t *testing.T) {
	if runtime.GOOS != "linux" && runtime.GOOS != "windows" {
		t.Skip("desktop")
	}
	ln, e := net.Listen("tcp4", "127.0.0.1:0")
	if e != nil {
		t.Fatal(e)
	}
	defer ln.Close()
	addr := ln.Addr().(*net.TCPAddr).AddrPort()
	rows, e := localListeners()
	if e != nil {
		t.Fatal(e)
	}
	for _, r := range rows {
		if r.PID == os.Getpid() && r.Proto == "tcp" && r.IP == addr.Addr() && r.Port == int(addr.Port()) && r.Process != "" {
			return
		}
	}
	t.Fatal("own TCP listener missing")
}

func TestLANPortFilter(t *testing.T) {
	ip := netip.MustParseAddr("192.168.1.2")
	all := netip.IPv4Unspecified()
	rows := []localListener{
		{"tcp", all, 1, 1, "java"},
		{"tcp", ip, 2, 2, "javaw.exe"},
		{"tcp", ip, 3, 3, "javahelper.exe"},
		{"tcp", netip.IPv6Unspecified(), 4, 4, "JAVA.EXE"},
		{"tcp", netip.MustParseAddr("127.0.0.1"), 5, 5, "java"},
		{"udp", ip, 6, 6, "java"},
		{"tcp", all, 7, 7, "java"},
		{"tcp", ip, 7, 8, "other"},
	}
	ports := javaPorts(ip, rows, []Room{{Game: "Minecraft", Address: "192.168.1.2:1"}})
	for _, port := range []int{1, 3, 5, 6, 7} {
		if ports[port] != 0 {
			t.Fatal("unsafe port", port)
		}
	}
	if ports[2] != 2 || ports[4] != 4 {
		t.Fatal(ports)
	}
	if lanIP("192.0.2.1").IsValid() {
		t.Fatal("accepted remote address")
	}
}

func encryptionRequest(t *testing.T) []byte {
	t.Helper()
	key, e := x509.MarshalPKIXPublicKey(&rsa.PublicKey{N: new(big.Int).SetBytes(bytes.Repeat([]byte{0xab}, 128)), E: 65537})
	if e != nil {
		t.Fatal(e)
	}
	return append(append([]byte{1, 0}, lanField(key)...), 4, 1, 2, 3, 4)
}

func TestLANAuthentication(t *testing.T) {
	req := encryptionRequest(t)
	req = req[:len(req):len(req)]
	if !lanRequiresLogin(req, 754) || !lanRequiresLogin(append(req, 1), 766) {
		t.Fatal("valid requests refused")
	}
	for _, bad := range [][]byte{nil, {1}, {0}, {2}, {3, 1}, {1, 0, 1, 1, 1, 1, 1}, req, append(req, 0), append(req, 1, 1)} {
		if lanRequiresLogin(bad, 766) {
			t.Fatal("unconfirmed world accepted")
		}
	}
	for proto, extra := range map[int]int{754: 0, 759: 1, 760: 2, 761: 1, 763: 1, 764: 16, 766: 16} {
		start := lanLoginStart(proto)
		if start[0] != 0 || int(start[1])+2+extra != len(start) {
			t.Fatal("login start", proto)
		}
	}
}

type lanFixture struct {
	addr                netip.AddrPort
	pid, logins, status atomic.Int32
	auth                atomic.Bool
	listener            net.Listener
}

func testLAN(t *testing.T, c *Client) *lanFixture {
	t.Helper()
	l, e := net.Listen("tcp4", "127.0.0.1:0")
	if e != nil {
		t.Fatal(e)
	}
	t.Cleanup(func() { l.Close() })
	f := &lanFixture{addr: l.Addr().(*net.TCPAddr).AddrPort(), listener: l}
	f.pid.Store(42)
	c.LANHost = func() string { return "127.0.0.1" }
	c.lan.list = func() ([]localListener, error) {
		return []localListener{{"tcp", f.addr.Addr(), int(f.addr.Port()), int(f.pid.Load()), "java"}}, nil
	}
	req := append(encryptionRequest(t), 1)
	go func() {
		for {
			sock, e := l.Accept()
			if e != nil {
				return
			}
			go func() {
				defer sock.Close()
				sock.SetDeadline(time.Now().Add(12 * time.Second))
				r := bufio.NewReader(sock)
				hello, e := lanReadField(r, 512)
				if e != nil || len(hello) < 5 {
					return
				}
				// Forwarded game sockets echo the original bytes for the live cut-off checks.
				if !bytes.Contains(hello, []byte("127.0.0.1")) {
					sock.Write(lanField(hello))
					io.Copy(sock, r)
					return
				}
				if binary.BigEndian.Uint16(hello[len(hello)-3:]) != f.addr.Port() {
					return
				}
				packet, e := lanReadField(r, 64)
				if e != nil || len(packet) == 0 || packet[0] != 0 {
					return
				}
				if hello[len(hello)-1] == 1 {
					f.status.Add(1)
					data := []byte(`{"version":{"name":"1.20.5","protocol":766},"description":"Test world"}`)
					sock.Write(lanField(append([]byte{0}, lanField(data)...)))
					return
				}
				f.logins.Add(1)
				if f.auth.Load() {
					sock.Write(lanField(req))
				} else {
					sock.Write(lanField([]byte{2}))
				}
			}()
		}
	}()
	return f
}

func findWorld(t *testing.T, c *Client) Request {
	t.Helper()
	s := must(t, c, Request{Op: "findLAN", Room: Room{Address: "127.0.0.1:1"}})
	if len(s.LANChoices) != 1 || !s.LANSearched || s.LANSession != "" || len(s.Rooms) != 0 {
		t.Fatal("missing candidate or premature sharing", s.LANChoices)
	}
	return Request{Op: "selectLAN", ID: s.LANChoices[0].ID, Room: Room{Address: "127.0.0.1:1"}}
}

func TestLANSelection(t *testing.T) {
	svc, e := Start(t.TempDir(), "127.0.0.1:0", "")
	if e != nil {
		t.Fatal(e)
	}
	defer svc.Close()
	host := people(t, svc.Code)[0]
	f := testLAN(t, host)
	managed := Room{Game: "Minecraft", Session: "owned", Address: f.addr.String()}
	s := must(t, host, Request{Op: "findLAN"}, managed)
	if len(s.LANChoices) != 0 || f.status.Load() != 0 {
		t.Fatal("probed managed game")
	}
	host.LANManaged = func(pid, port int) bool { return pid == 42 && port == int(f.addr.Port()) }
	if len(must(t, host, Request{Op: "findLAN"}).LANChoices) != 0 || f.status.Load() != 0 {
		t.Fatal("managed launch still starting")
	}
	host.LANManaged = nil
	q := findWorld(t, host)
	if f.logins.Load() != 0 {
		t.Fatal("login before selection")
	}
	fail(t, host, Request{Op: "selectLAN", ID: "fake"})
	f.pid.Add(1)
	fail(t, host, q)
	if f.logins.Load() != 0 {
		t.Fatal("probed replacement")
	}
	q = findWorld(t, host)
	if _, err := host.Handle(q, nil); !errors.Is(err, errLANAuth) {
		t.Fatal("offline login", err)
	}
	fail(t, host, q)
	if f.logins.Load() != 1 || host.lan.world != nil {
		t.Fatal("repeated or accepted rejected login")
	}
	f.auth.Store(true)
	q = findWorld(t, host)
	s = must(t, host, q)
	if len(s.Rooms) != 1 || s.Rooms[0].Address != f.addr.String() || s.Rooms[0].Game != "Minecraft" || s.LANSession == "" || !s.GuestAnyone || s.MinecraftAddress != "" {
		t.Fatal("bad room", s.Rooms)
	}
	w := host.lan.world
	must(t, host, Request{Op: "poll"})
	must(t, host, Request{Op: "stopLAN"})
	if w.ctx.Err() == nil || f.logins.Load() != 2 {
		t.Fatal("stop or repeated probe")
	}
	must(t, host, findWorld(t, host))
	w = host.lan.world
	must(t, host, Request{Op: "logout"})
	if w.ctx.Err() == nil {
		t.Fatal("logout")
	}
}

func TestLANLiveCutoff(t *testing.T) {
	svc, e := StartMinecraftService(t.TempDir(), "127.0.0.1:0", "", "", false, "127.0.0.1:0", "play.example.org")
	if e != nil {
		t.Fatal(e)
	}
	defer svc.Close()
	players := people(t, svc.Code)
	host, guest := players[0], players[1]
	friends(t, host, guest, "alex", "sam")
	f := testLAN(t, host)
	f.auth.Store(true)
	s := must(t, host, findWorld(t, host))
	r := Room{Session: s.LANSession, Relay: true, Address: "127.0.0.1:1"}
	fail(t, host, Request{Op: "shareMinecraft", Room: r})
	s = must(t, host, Request{Op: "sharePublicMinecraft", Room: r})
	name, _, e := net.SplitHostPort(s.MinecraftAddress)
	if e != nil {
		t.Fatal(e)
	}
	id := must(t, host, Request{Op: "invite", Target: "sam", Room: r}).Invites[0].ID
	address := must(t, guest, Request{Op: "join", ID: id}).Invites[0].Room.Address
	must(t, host, Request{Op: "poll"})
	var sockets []net.Conn
	for _, addr := range []string{svc.gate.Addr().String(), address} {
		sock, err := net.Dial("tcp4", addr)
		if err != nil {
			t.Fatal(err)
		}
		defer sock.Close()
		sock.SetDeadline(time.Now().Add(5 * time.Second))
		hello := javaHello(name, 2)
		sock.Write(hello)
		got := make([]byte, len(hello))
		if _, err = io.ReadFull(sock, got); err != nil || !bytes.Equal(got, hello) {
			t.Fatal("relay", err)
		}
		sockets = append(sockets, sock)
	}
	f.listener.Close() // established sockets remain open
	f.pid.Add(1)
	for _, sock := range sockets {
		sock.SetReadDeadline(time.Now().Add(4 * time.Second))
		if n, e := sock.Read(make([]byte, 1)); n != 0 || e == nil || isTimeoutMC(e) {
			t.Fatal("live traffic survived", n, e)
		}
	}
	s = must(t, host, Request{Op: "poll"})
	if len(s.Rooms) != 0 || s.MinecraftAddress != "" || len(s.Invites) != 0 || f.logins.Load() != 1 {
		t.Fatal("stale room", s.Rooms, s.Invites)
	}
}
