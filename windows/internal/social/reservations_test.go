package social

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/netip"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"
)

func addressService(t *testing.T, root string, first int) *Service {
	t.Helper()
	s, e := StartGuestService(root, "127.0.0.1:0", "", "", false, "127.0.0.1:0", "play.example.org", first)
	if e != nil {
		t.Fatal(e)
	}
	t.Cleanup(s.Close)
	return s
}

// member signs up without a client. ask sends one request for it.
func member(t *testing.T, s *Service, name string) string {
	t.Helper()
	s.hub.mu.Lock()
	s.hub.registrations = nil
	s.hub.mu.Unlock()
	v, e := s.hub.apply("", Request{Op: "register", Name: name, Device: "test", Key: s.hub.registration}, "test")
	if e != nil {
		t.Fatal(e)
	}
	return v.Token
}
func ask(s *Service, token, op, name string) (View, error) {
	s.hub.mu.Lock()
	clear(s.hub.rate)
	s.hub.mu.Unlock()
	return s.hub.apply(token, Request{Op: op, Name: name}, "test")
}
func granted(t *testing.T, s *Service, token, op, name string) View {
	t.Helper()
	v, e := ask(s, token, op, name)
	if e != nil {
		t.Fatal(op, name, e)
	}
	return v
}
func refused(t *testing.T, s *Service, token, op, name string, want error) {
	t.Helper()
	if _, e := ask(s, token, op, name); e == nil || want != nil && e.Error() != want.Error() {
		t.Fatalf("%s %q: got %v, want %v", op, name, e, want)
	}
}
func edit(s *Service, owner string, f func(*reservation)) {
	s.hub.mu.Lock()
	defer s.hub.mu.Unlock()
	f(s.hub.db.Users[owner].Permanent)
}

func echoGame(t *testing.T) string {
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
			go func() { defer c.Close(); io.Copy(c, c) }()
		}
	}()
	return ln.Addr().String()
}

// knock returns what a guest using this hostname sees.
func knock(t *testing.T, s *Service, host string) (net.Conn, bool) {
	t.Helper()
	c, e := net.Dial("tcp4", s.gate.Addr().String())
	if e != nil {
		t.Fatal(e)
	}
	t.Cleanup(func() { c.Close() })
	c.SetDeadline(time.Now().Add(5 * time.Second))
	hello := javaHello(host, 2)
	c.Write(hello)
	n, e := io.ReadFull(c, make([]byte, len(hello)))
	if e != nil && (n != 0 || isTimeoutMC(e)) {
		t.Fatal("not a clean refusal", n, e)
	}
	return c, e == nil
}
func ended(t *testing.T, c net.Conn) {
	t.Helper()
	c.SetDeadline(time.Now().Add(3 * time.Second))
	if _, e := c.Read(make([]byte, 1)); e == nil || isTimeoutMC(e) {
		t.Fatal("guest still connected", e)
	}
}
func idle(t *testing.T, s *Service) {
	t.Helper()
	for range 300 {
		s.hub.mu.Lock()
		n := len(s.gate.hosts)
		s.hub.mu.Unlock()
		if n == 0 {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatal("share did not end")
}

func hostClient(t *testing.T, s *Service, name string, room Room) *Client {
	t.Helper()
	c := &Client{Home: t.TempDir(),
		MinecraftRunning: func(r Room, anyone bool) bool { return !anyone && r == room },
		GameRunning:      func(r Room) bool { return r == room }}
	t.Cleanup(c.Close)
	must(t, c, Request{Op: "register", Name: name, Key: s.Code}, room)
	return c
}

func savedLogin(t *testing.T, c *Client) (l login) {
	t.Helper()
	b, e := os.ReadFile(filepath.Join(c.Home, "community-login.json"))
	if e == nil {
		e = json.Unmarshal(b, &l)
	}
	if e != nil {
		t.Fatal(e)
	}
	return l
}
func savedToken(t *testing.T, c *Client) string { return savedLogin(t, c).Token }

func TestLabels(t *testing.T) {
	for _, name := range []string{"abc", "chase", "my-world-2", "123", strings.Repeat("a", 24)} {
		if !validLabel(name) {
			t.Error("refused", name)
		}
	}
	for _, name := range []string{"", "ab", "-abc", "abc-", "Chase", "a.b", "a_b", "abc\n", "xn--abc", "a-xn--b", "chäse", strings.Repeat("a", 25), strings.ToLower(secret())} {
		if validLabel(name) {
			t.Error("accepted", name)
		}
	}
	for _, name := range reservedLabels {
		if len(name) > 2 && !validLabel(name) {
			t.Error("reserved word can never match", name)
		}
	}
	s := addressService(t, t.TempDir(), 0)
	a := member(t, s, "alex")
	for _, name := range []string{"www", "mail", "admin", "api", "status", "play", "guest", "support", "harbor"} {
		refused(t, s, a, "claimName", name, errReserved)
	}
	refused(t, s, a, "claimName", "Chase", errLabel)
	refused(t, s, a, "releaseName", "", errNoName)
	refused(t, s, a, "claimPort", "", nil)
}

func TestPermanentNameRules(t *testing.T) {
	root := t.TempDir()
	s := addressService(t, root, 0)
	a, b := member(t, s, "alex"), member(t, s, "blair")
	if v := granted(t, s, a, "claimName", "chase"); !strings.HasPrefix(v.PermanentAddress, "chase.play.example.org:") {
		t.Fatal(v.PermanentAddress)
	}
	// Active and held names give others the same answer, without an owner.
	refused(t, s, b, "claimName", "chase", errTaken)
	granted(t, s, a, "claimName", "second")
	refused(t, s, b, "claimName", "chase", errTaken)
	v := granted(t, s, b, "claimName", "blair-world")
	if text, _ := json.Marshal(v); strings.Contains(string(text), "alex") || strings.Contains(string(text), "second") {
		t.Fatal("another owner's reservation is visible", string(text))
	}
	granted(t, s, a, "claimName", "chase")
	granted(t, s, a, "releaseName", "")
	granted(t, s, a, "claimName", "third")
	refused(t, s, a, "claimName", "fourth", errNames)
	granted(t, s, a, "claimName", "chase") // taking a name back is not limited
	granted(t, s, a, "releaseName", "")

	// The hold survives a restart and ends on time.
	s.Close()
	s = addressService(t, root, 0)
	refused(t, s, b, "claimName", "chase", errTaken)
	edit(s, "alex", func(r *reservation) { r.Retired["chase"] = time.Now().Unix() - 1 })
	granted(t, s, b, "claimName", "chase")
	refused(t, s, a, "claimName", "chase", errTaken)
	edit(s, "alex", func(r *reservation) {
		for i := range r.Chosen {
			r.Chosen[i] -= addressHold + 1
		}
	})
	granted(t, s, a, "claimName", "fourth")
}

func TestCompetingClaims(t *testing.T) {
	s := addressService(t, t.TempDir(), 32100)
	var tokens []string
	for i := range 12 {
		tokens = append(tokens, member(t, s, fmt.Sprint("member", i)))
	}
	var wg sync.WaitGroup
	var mu sync.Mutex
	names, ports := 0, map[string]bool{}
	for _, token := range tokens {
		wg.Go(func() {
			_, e := s.hub.apply(token, Request{Op: "claimName", Name: "popular"}, "test")
			v, pe := s.hub.apply(token, Request{Op: "claimPort"}, "test")
			mu.Lock()
			defer mu.Unlock()
			if e == nil {
				names++
			} else if !errors.Is(e, errTaken) {
				t.Error(e)
			}
			if pe == nil {
				if ports[v.PermanentPort] || v.PermanentPort == "" {
					t.Error("shared port", v.PermanentPort)
				}
				ports[v.PermanentPort] = true
			} else if !errors.Is(pe, errPortsOut) {
				t.Error(pe)
			}
		})
	}
	wg.Wait()
	if names != 1 || len(ports) != permanentPairs {
		t.Fatal(names, "owners,", len(ports), "ports")
	}
}

func TestPermanentMinecraftAddress(t *testing.T) {
	root := t.TempDir()
	s := addressService(t, root, 0)
	room := Room{Game: "Minecraft", Session: "world", Address: echoGame(t)}
	c := hostClient(t, s, "alex", room)
	q := Request{Op: "shareMinecraft", Room: room, Permanent: true}
	if _, e := c.Handle(q, []Room{room}); !errors.Is(e, errNoName) {
		t.Fatal(e)
	}
	address := must(t, c, Request{Op: "claimName", Name: " Chase "}, room).PermanentAddress
	const host = "chase.play.example.org"
	if gateHost(address) != host {
		t.Fatal(address)
	}
	offline := func() {
		t.Helper()
		for _, name := range []string{host, "nobody.play.example.org"} {
			if _, ok := knock(t, s, name); ok {
				t.Fatal("reachable without a share", name)
			}
		}
	}
	offline()

	// The same address each session. Stop cuts the player and the name.
	for range 2 {
		if v := must(t, c, q, room); v.MinecraftAddress != address {
			t.Fatal(v.MinecraftAddress)
		}
		player, ok := knock(t, s, host)
		if !ok {
			t.Fatal("not reachable")
		}
		must(t, c, Request{Op: "stopSharing"}, room)
		ended(t, player)
		idle(t, s)
		offline()
	}

	// A random address stays available and does not open the name.
	q.Permanent = false
	random := gateHost(must(t, c, q, room).MinecraftAddress)
	if random == host {
		t.Fatal("random share used the name")
	}
	if _, ok := knock(t, s, host); ok {
		t.Fatal("name opened by a random share")
	}
	player, ok := knock(t, s, random)
	if !ok {
		t.Fatal("random address")
	}
	// Giving up the name leaves an unrelated random share alone.
	must(t, c, Request{Op: "releaseName"}, room)
	if _, e := player.Write([]byte("x")); e != nil {
		t.Fatal(e)
	}
	if _, e := io.ReadFull(player, make([]byte, 1)); e != nil {
		t.Fatal("random share ended", e)
	}
	must(t, c, Request{Op: "stopSharing"}, room)
	idle(t, s)

	// Release and change cut live players at once.
	q.Permanent = true
	for _, op := range []Request{{Op: "releaseName"}, {Op: "claimName", Name: "other"}} {
		must(t, c, Request{Op: "claimName", Name: "chase"}, room)
		must(t, c, q, room)
		player, ok := knock(t, s, host)
		if !ok {
			t.Fatal("not reachable")
		}
		if v := must(t, c, op, room); v.MinecraftAddress != "" {
			t.Fatal("still shown", v.MinecraftAddress)
		}
		ended(t, player)
		idle(t, s)
		offline()
	}
	must(t, c, Request{Op: "claimName", Name: "chase"}, room)

	// So does releasing from another device, without help from this client.
	must(t, c, q, room)
	player, ok = knock(t, s, host)
	if !ok {
		t.Fatal("not reachable")
	}
	granted(t, s, savedToken(t, c), "releaseName", "")
	ended(t, player)
	idle(t, s)
	offline()
	must(t, c, Request{Op: "claimName", Name: "chase"}, room)

	// Revoking the device elsewhere cuts at once, not at the next check.
	must(t, c, q, room)
	player, ok = knock(t, s, host)
	if !ok {
		t.Fatal("not reachable")
	}
	s.hub.mu.Lock()
	for key := range s.hub.db.Devices {
		s.hub.drop(key)
	}
	s.hub.mu.Unlock()
	ended(t, player)
	idle(t, s)
	offline()
}

func TestPermanentAddressRestart(t *testing.T) {
	root := t.TempDir()
	s := addressService(t, root, 32200)
	a := member(t, s, "alex")
	granted(t, s, a, "claimName", "chase")
	port := granted(t, s, a, "claimPort", "").PermanentPort
	s.Close()

	s = addressService(t, root, 32200)
	v := granted(t, s, a, "poll", "")
	if gateHost(v.PermanentAddress) != "chase.play.example.org" || v.PermanentPort != port || port == "" {
		t.Fatal("lost after restart", v.PermanentAddress, v.PermanentPort)
	}
	if _, ok := knock(t, s, "chase.play.example.org"); ok {
		t.Fatal("reachable after restart without a share")
	}
	refused(t, s, member(t, s, "blair"), "claimName", "chase", errTaken)
	s.Close()

	// Another port base disables the port. It never becomes a different number.
	s = addressService(t, root, 32300)
	if v = granted(t, s, a, "poll", ""); v.PermanentPort != "" {
		t.Fatal(v.PermanentPort)
	}
	s.Close()
	s = addressService(t, root, 32200)
	if v = granted(t, s, a, "poll", ""); v.PermanentPort != port {
		t.Fatal(v.PermanentPort)
	}
}

func TestReservedPortsAreNeverLeased(t *testing.T) {
	root := t.TempDir()
	s := addressService(t, root, 32400)
	a, b := member(t, s, "alex"), member(t, s, "blair")
	port := granted(t, s, a, "claimPort", "").PermanentPort
	if again := granted(t, s, a, "claimPort", "").PermanentPort; again != port {
		t.Fatal("second pair", again)
	}
	drain := func(want int) {
		t.Helper()
		var leases []*guestLease
		for {
			l, e := s.hub.leasePair("blair", "Terraria", false)
			if e != nil {
				break
			}
			leases = append(leases, l)
			if l.address == port {
				t.Fatal("leased a reserved pair")
			}
		}
		for _, l := range leases {
			l.close()
		}
		if len(leases) != want {
			t.Fatal(len(leases), "temporary pairs, want", want)
		}
	}
	// The first allocations after a restart already respect it.
	s.Close()
	s = addressService(t, root, 32400)
	drain(guestPairs - 1)
	refused(t, s, b, "claimPort", "", errPortsOut) // everything else is cooling down
	if _, e := s.hub.leasePair("blair", "Terraria", true); !errors.Is(e, errNoPort) {
		t.Fatal(e)
	}
	granted(t, s, a, "releasePort", "")
	if _, e := s.hub.leasePair("alex", "Terraria", true); !errors.Is(e, errNoPort) {
		t.Fatal(e)
	}
	s.Close()
	s = addressService(t, root, 32400)
	drain(guestPairs - 1) // still held
	if again := granted(t, s, a, "claimPort", "").PermanentPort; again != port {
		t.Fatal("owner got another port", again)
	}
	granted(t, s, a, "releasePort", "")
	edit(s, "alex", func(r *reservation) { r.PortHeld = 1 })
	if v := granted(t, s, b, "claimPort", ""); v.PermanentPort != port {
		t.Fatal("expired hold not returned", v.PermanentPort)
	}
	refused(t, s, a, "claimPort", "", errPortsOut)
}

func TestPermanentPortSessions(t *testing.T) {
	s := addressService(t, t.TempDir(), 32500)
	room := Room{Game: "Terraria", Session: "world", Address: echoGame(t)}
	c := hostClient(t, s, "alex", room)
	answer := []netip.Addr{netip.MustParseAddr("127.0.0.1")}
	c.lookup = func(_ context.Context, _, host string) ([]netip.Addr, error) {
		if host != "chase.play.example.org." {
			t.Error(host)
		}
		return answer, nil
	}
	q := Request{Op: "shareGame", Room: room, Permanent: true}
	if _, e := c.Handle(q, []Room{room}); !errors.Is(e, errNoPort) {
		t.Fatal(e)
	}
	must(t, c, Request{Op: "claimName", Name: "chase"}, room)
	port := must(t, c, Request{Op: "claimPort"}, room).PermanentPort
	join := func() net.Conn {
		t.Helper()
		sock, e := net.Dial("tcp4", port)
		if e != nil {
			t.Fatal(e)
		}
		t.Cleanup(func() { sock.Close() })
		sock.SetDeadline(time.Now().Add(5 * time.Second))
		sock.Write([]byte("hi"))
		if _, e = io.ReadFull(sock, make([]byte, 2)); e != nil {
			t.Fatal(e)
		}
		return sock
	}
	closed := func() {
		t.Helper()
		if sock, e := net.Dial("tcp4", port); e == nil {
			sock.Close()
			t.Fatal("port open while offline")
		}
	}
	closed()
	for n := range 3 {
		if n == 2 { // a name that leads elsewhere is not offered
			answer = append(answer, netip.MustParseAddr("192.0.2.9"))
		}
		v := must(t, c, q, room)
		_, number, _ := net.SplitHostPort(port)
		if v.GuestAddress != port || (v.GuestName == "chase.play.example.org:"+number) != (n < 2) {
			t.Fatal(v.GuestAddress, v.GuestName)
		}
		sock := join()
		must(t, c, Request{Op: "stopSharing"}, room)
		ended(t, sock)
		idle(t, s)
		closed()
	}
	q.Permanent = false
	if v := must(t, c, q, room); v.GuestAddress == port || v.GuestName != "" {
		t.Fatal("temporary share", v.GuestAddress, v.GuestName)
	}
	must(t, c, Request{Op: "stopSharing"}, room)
	idle(t, s)
	q.Permanent = true
	must(t, c, q, room)
	sock := join()
	granted(t, s, savedToken(t, c), "releasePort", "")
	if v := must(t, c, Request{Op: "poll"}, room); v.PermanentPort != "" {
		t.Fatal(v.PermanentPort)
	}
	ended(t, sock)
	idle(t, s)
	closed()
}

func TestPermanentAddressRefused(t *testing.T) {
	check := func(t *testing.T, s *Service, token string) {
		t.Helper()
		for _, op := range []string{"claimName", "releaseName", "claimPort", "releasePort"} {
			refused(t, s, token, op, "chase", nil)
		}
		if v := granted(t, s, token, "poll", ""); v.PermanentDomain != "" {
			t.Fatal("advertised")
		}
	}
	t.Run("no gateway", func(t *testing.T) {
		s, e := Start(t.TempDir(), "127.0.0.1:0", "")
		if e != nil {
			t.Fatal(e)
		}
		defer s.Close()
		check(t, s, member(t, s, "alex"))
	})
	t.Run("public", func(t *testing.T) {
		if runtime.GOOS != "linux" {
			t.Skip("public service is Linux only")
		}
		s, e := StartMinecraftService(t.TempDir(), "127.0.0.1:0", "", "", true, "127.0.0.1:0", "play.example.org")
		if e != nil {
			t.Fatal(e)
		}
		defer s.Close()
		room := Room{Game: "Minecraft", Session: "world", Address: echoGame(t)}
		c := hostClient(t, s, "alex", room)
		check(t, s, savedLogin(t, c).Token)
		// Even a saved name and a modified client get nothing here.
		s.hub.mu.Lock()
		s.hub.db.Users["alex"].Permanent = &reservation{Name: "chase"}
		s.hub.mu.Unlock()
		if _, e := savedLogin(t, c).call(Request{Op: "mcShare", Permanent: true}); e == nil {
			t.Fatal("public service opened a permanent name")
		}
	})
}

func TestOldDatabase(t *testing.T) {
	root := t.TempDir()
	s := addressService(t, root, 32600)
	a := member(t, s, "alex")
	s.Close()
	file := filepath.Join(root, "community.json")
	b, e := os.ReadFile(file)
	if e != nil || strings.Contains(string(b), "Permanent") {
		t.Fatal("not an old database", e)
	}
	s = addressService(t, root, 32600)
	if v := granted(t, s, a, "poll", ""); v.Me.Name != "alex" || v.PermanentDomain != "play.example.org" || v.PermanentAddress != "" || v.PermanentPort != "" {
		t.Fatal(v)
	}
	granted(t, s, a, "claimName", "chase")

	// A failed save leaves nothing claimed.
	s.hub.mu.Lock()
	s.hub.file = filepath.Join(root, "missing", "community.json")
	s.hub.mu.Unlock()
	refused(t, s, a, "claimPort", "", nil)
	refused(t, s, a, "claimName", "second", nil)
	s.hub.mu.Lock()
	s.hub.file = file
	s.hub.mu.Unlock()
	if v := granted(t, s, a, "poll", ""); gateHost(v.PermanentAddress) != "chase.play.example.org" || v.PermanentPort != "" {
		t.Fatal(v.PermanentAddress, v.PermanentPort)
	}
}

func TestClientChecksReservation(t *testing.T) {
	l := login{Address: "192.0.2.1:18880"}
	good := View{MinecraftSharing: true, GuestPorts: true, PermanentDomain: "play.example.org", PermanentAddress: "chase.play.example.org:25570", PermanentPort: "192.0.2.1:32000"}
	c := &Client{}
	v := good
	if e := c.checkReservation(l, Request{Op: "claimName", Name: "chase"}, &v); e != nil || v.PermanentAddress != good.PermanentAddress || v.PermanentPort != good.PermanentPort {
		t.Fatal(e, v)
	}
	if c.checkReservation(l, Request{Op: "claimName", Name: "other"}, &v) == nil || c.checkReservation(l, Request{Op: "releaseName"}, &v) == nil {
		t.Fatal("accepted another name")
	}
	for _, address := range []string{"chase.evil.example", "a.b.play.example.org", "play.example.org", "chase.play.example.org:0", "chase.play.example.org/x", "<b>.play.example.org"} {
		v = good
		v.PermanentAddress = address
		if c.checkReservation(l, Request{Op: "poll"}, &v); v.PermanentAddress != "" {
			t.Error("kept", address)
		}
	}
	for _, port := range []string{"192.0.2.2:32000", "192.0.2.1:80", "name:32000", "[::1]:32000"} {
		v = good
		v.PermanentPort = port
		if c.checkReservation(l, Request{Op: "poll"}, &v); v.PermanentPort != "" {
			t.Error("kept", port)
		}
	}
	v = good
	v.Public = true
	if c.checkReservation(l, Request{Op: "poll"}, &v); v.PermanentDomain+v.PermanentAddress+v.PermanentPort != "" {
		t.Error("public service")
	}
	if agreed(true, "x", "y") || agreed(false, "x", "x") || !agreed(true, "x", "x") || !agreed(false, "x", "") {
		t.Error("share kind")
	}
}
