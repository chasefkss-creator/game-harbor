//go:build linux

package social

import (
	"bytes"
	"context"
	"crypto/tls"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

// harbor is a public service with accounts and invites put in directly, so
// tests are not slowed by signup limits. Player n uses token and device "n".
type harbor struct {
	*Service
	t    *testing.T
	root string
}

func newHarbor(t *testing.T, also string) *harbor {
	t.Helper()
	root := t.TempDir()
	s, err := StartPublicAlso(root, "127.0.0.1:0", also, "")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(s.Close)
	return &harbor{s, t, root}
}

// invite adds an accepted relay invite from one player to another.
func (h *harbor) invite(id, from, to, game string) {
	h.hub.mu.Lock()
	defer h.hub.mu.Unlock()
	now := time.Now().Unix()
	for _, name := range []string{from, to} {
		h.hub.db.Users[name] = &account{Person: Person{Name: name}, Relations: map[string]string{}, Muted: map[string]bool{}}
		h.hub.db.Devices[hash(name)] = device{Owner: name, ID: name, Expires: now + 179*86400}
		h.hub.last[hash(name)] = now
	}
	h.hub.db.Invites[id] = &Invite{ID: id, From: from, To: to, Source: from, Recipient: to, Accepted: true, Until: now + 3600,
		Room: Room{Game: game, Relay: true, Session: id}}
}

func (h *harbor) dial(l net.Listener, ip string) net.Conn {
	h.t.Helper()
	d := net.Dialer{LocalAddr: &net.TCPAddr{IP: net.ParseIP(ip)}, Timeout: 2 * time.Second}
	c, err := tls.DialWithDialer(&d, "tcp4", l.Addr().String(), &tls.Config{InsecureSkipVerify: true})
	if err != nil {
		h.t.Fatal(err)
	}
	h.t.Cleanup(func() { c.Close() })
	c.SetDeadline(time.Now().Add(15 * time.Second))
	return c
}

// stream returns the first frame exactly as the service sent it.
func (h *harbor) stream(ip, token, id string, reasons bool) (net.Conn, string) {
	h.t.Helper()
	c := h.dial(h.listener, ip)
	var raw json.RawMessage
	if err := frame(c, packet{token, Request{Op: "stream", ID: id, Reasons: reasons}}); err != nil {
		h.t.Fatal(err)
	}
	if err := read(c, &raw, 200); err != nil {
		h.t.Fatal(token, id, err)
	}
	return c, string(raw)
}
func (h *harbor) admitted(ip, token, id string) net.Conn {
	h.t.Helper()
	c, got := h.stream(ip, token, id, true)
	if got != `{"OK":true}` {
		h.t.Fatal(token, id, got)
	}
	return c
}
func (h *harbor) refused(ip, token, id, reason string) {
	h.t.Helper()
	if _, got := h.stream(ip, token, id, true); got != `{"OK":false,"Reason":"`+reason+`"}` {
		h.t.Fatal(token, id, got, "want", reason)
	}
}
func (h *harbor) link(token, id string) string {
	h.t.Helper()
	v, err := h.hub.apply(token, Request{Op: "poll", Active: []string{id}}, "test")
	if err != nil {
		h.t.Fatal(err)
	}
	for _, i := range v.Invites {
		if i.ID == id {
			return i.Link
		}
	}
	return "missing"
}
func (h *harbor) waitLink(token, id, want string) {
	h.t.Helper()
	got := ""
	for range 100 {
		if got = h.link(token, id); got == want {
			return
		}
		time.Sleep(20 * time.Millisecond)
	}
	h.t.Fatalf("link for %s = %q, want %q", token, got, want)
}
func (h *harbor) use(owner string, left int64) {
	m := h.hub.meter
	m.mu.Lock()
	defer m.mu.Unlock()
	if owner == "" {
		m.usage.Reserved, m.credit = publicMonthly-publicControlReserve-left, 0
		return
	}
	if m.usage.Accounts == nil {
		m.usage.Accounts = map[string]int64{}
	}
	m.usage.Accounts[m.relayAccount(owner)] = publicRelayAccount - left
	delete(m.accountCredit, m.relayAccount(owner))
}
func (h *harbor) idleHosts() {
	h.t.Helper()
	for i := range publicWaiting {
		id := fmt.Sprint("idle", i)
		h.invite(id, fmt.Sprint("h", i), fmt.Sprint("g", i), "Minecraft")
		h.admitted(fmt.Sprintf("127.0.1.%d", i/8+1), fmt.Sprint("h", i), id)
	}
}

func TestRealGameGetsPastIdleHosts(t *testing.T) {
	h := newHarbor(t, "")
	h.idleHosts()
	h.invite("game", "alex", "sam", "Minecraft")
	h.refused("127.0.2.1", "alex", "game", linkBusy)
	h.waitLink("alex", "game", linkWaiting) // nobody is shut out yet

	guest := h.admitted("127.0.2.2", "sam", "game")
	io.WriteString(guest, "hello")
	h.refused("127.0.1.1", "h0", "idle0", linkBusy)
	host := h.admitted("127.0.2.1", "alex", "game")
	expect(t, host, "hello")
	send(t, host, guest, "welcome")
	h.waitLink("sam", "game", linkReady)
	h.waitLink("h1", "idle1", linkWaiting)
	h.waitLink("h0", "idle0", linkWaiting)
}

// New apps connect only when the game sends a packet, for UDP games too.
func TestUDPPlayerGetsPastIdleHosts(t *testing.T) {
	h := newHarbor(t, "")
	h.idleHosts()
	h.invite("game", "alex", "sam", "Project Zomboid")
	guest := h.admitted("127.0.2.2", "sam", "game")
	io.WriteString(guest, "hello")
	expect(t, h.admitted("127.0.2.1", "alex", "game"), "hello")
	h.admitted("127.0.1.1", "h0", "idle0") // full again
	h.invite("other", "kim", "lee", "Project Zomboid")
	if _, got := h.stream("127.0.2.3", "lee", "other", false); got != "false" {
		t.Fatal("an older app connects before anyone plays", got)
	}
}

func TestEveryRefusalKeepsTheOldReply(t *testing.T) {
	h := newHarbor(t, "")
	h.idleHosts()
	h.invite("full", "a1", "b1", "Palworld")
	h.invite("month", "a2", "b2", "Minecraft")
	h.invite("away", "a3", "b3", "Minecraft")
	h.invite("pending", "a4", "b4", "Minecraft")
	h.invite("late", "a5", "b5", "Minecraft")
	h.use("b2", 0)
	h.hub.mu.Lock()
	h.hub.resuming["away"] = time.Now().Unix() + hostGrace
	h.hub.db.Invites["pending"].Accepted = false
	h.hub.db.Invites["late"].Until = 0
	h.hub.mu.Unlock()
	cases := []struct{ token, id, reason string }{
		{"a1", "full", linkBusy}, {"a2", "month", linkMonth}, {"b2", "month", linkMonth},
		{"b3", "away", linkOffline}, {"h3", "idle3", linkBusy}, {"a4", "pending", linkDenied}, {"b4", "pending", linkDenied},
		{"a5", "late", linkDenied}, {"a1", "month", linkDenied}, {"a1", "unknown", linkDenied}, {"nobody", "month", linkDenied},
	}
	start := time.Now()
	var wg sync.WaitGroup
	for n, c := range cases {
		h.refused(fmt.Sprintf("127.0.3.%d", n+1), c.token, c.id, c.reason)
		wg.Go(func() {
			conn := h.dial(h.listener, fmt.Sprintf("127.0.4.%d", n+1))
			frame(conn, packet{c.token, Request{Op: "stream", ID: c.id}})
			ok := true
			if err := read(conn, &ok, 20); err != nil || ok {
				t.Error("old app", c, ok, err)
			}
			if held := time.Since(start) >= publicHold; held != (c.token != "nobody") {
				t.Error("redial not slowed", c, time.Since(start))
			}
		})
	}
	wg.Wait()
	// Admitted old apps get the bare boolean too.
	h.invite("good", "a6", "b6", "Minecraft")
	if _, got := h.stream("127.0.5.1", "b6", "good", false); got != "true" {
		t.Fatal(got)
	}
}

func TestOutsidersLearnNothing(t *testing.T) {
	h := newHarbor(t, "")
	h.invite("game", "alex", "sam", "Minecraft")
	h.invite("other", "pat", "kim", "Minecraft")
	h.use("alex", 0)
	h.hub.mu.Lock()
	h.hub.db.Devices[hash("tablet")] = device{Owner: "sam", ID: "tablet", Expires: time.Now().Unix() + 179*86400}
	h.hub.mu.Unlock()
	for n, token := range []string{"pat", "tablet", "stolen", ""} {
		h.refused(fmt.Sprintf("127.0.2.%d", n+1), token, "game", linkDenied)
		h.refused(fmt.Sprintf("127.0.2.%d", n+1), token, "none", linkDenied)
	}
	if got := h.link("tablet", "game"); got != "" {
		t.Fatal("another device sees the link", got)
	}
	h.hub.relay.mu.Lock()
	defer h.hub.relay.mu.Unlock()
	if len(h.hub.relay.failures) != 0 {
		t.Fatal("an outsider changed the link", h.hub.relay.failures)
	}
}

func TestAcknowledgementAlwaysPrecedesPeerData(t *testing.T) {
	h := newHarbor(t, "")
	for i := range 40 {
		id := fmt.Sprint("game", i)
		h.invite(id, "alex", "sam", "Minecraft")
		ip := fmt.Sprintf("127.0.6.%d", i+1)
		first, second := "alex", "sam"
		if i%2 == 1 {
			first, second = second, first
		}
		a := h.admitted(ip, first, id)
		// Bytes that are already waiting go out the moment the pair is complete.
		io.WriteString(a, "peer bytes")
		b, got := h.stream(ip, second, id, i%4 < 2)
		if got != "true" && got != `{"OK":true}` {
			t.Fatalf("first frame %q", got)
		}
		expect(t, b, "peer bytes")
		h.hub.mu.Lock()
		h.hub.removeInvite(id)
		h.hub.mu.Unlock()
	}
}

func TestRefusedOldAppsLeaveRoomForLogins(t *testing.T) {
	h := newHarbor(t, "")
	h.idleHosts()
	const ip = "127.0.2.9"
	ctx, stop := context.WithCancel(t.Context())
	defer stop()
	var wg sync.WaitGroup
	l, _ := parse(h.Code)
	// Seven old hosts behind one router, redialling the way Preview 15 does.
	for i := range 7 {
		id := fmt.Sprint("old", i)
		h.invite(id, "alex", fmt.Sprint("friend", i), "Minecraft")
		wg.Go(func() {
			for ctx.Err() == nil {
				d := net.Dialer{LocalAddr: &net.TCPAddr{IP: net.ParseIP(ip)}, Timeout: time.Second}
				if c, err := tls.DialWithDialer(&d, "tcp4", l.Address, &tls.Config{InsecureSkipVerify: true}); err == nil {
					end := context.AfterFunc(ctx, func() { c.Close() })
					var ok bool
					frame(c, packet{"alex", Request{Op: "stream", ID: id}})
					read(c, &ok, 20)
					end()
					c.Close()
				}
				time.Sleep(250 * time.Millisecond)
			}
		})
	}
	for range 24 {
		time.Sleep(500 * time.Millisecond)
		c := h.dial(h.listener, ip)
		var v View
		if err := frame(c, packet{"sam", Request{Op: "heartbeat"}}); err != nil {
			t.Fatal(err)
		}
		if err := read(c, &v, 1<<20); err != nil {
			t.Fatal("chat was shut out", err)
		}
		c.Close()
	}
	stop()
	wg.Wait()
}

func TestHeldRefusalsAreBounded(t *testing.T) {
	l := &publicListener{sources: map[string]*trafficWindow{}}
	now := time.Now()
	var held []*publicConn
	for i := range publicHeld + 10 {
		a, b := net.Pipe()
		defer b.Close()
		s := l.admit(fmt.Sprint(i/20), now)
		c := &publicConn{Conn: a, parent: l, source: s}
		if ok := c.hold(); ok != (i%20 < publicHeldBySource && len(held) < publicHeld) {
			t.Fatal(i, ok)
		} else if ok {
			held = append(held, c)
		}
		if !c.held {
			c.Close()
		}
	}
	if l.global.open != 0 {
		t.Fatal("held refusals use login places")
	}
	for _, c := range held {
		c.Close()
		c.Close()
	}
	if l.global.held != 0 || l.global.open != 0 {
		t.Fatal("places leaked")
	}
}

func TestMonthlyLimit(t *testing.T) {
	h := newHarbor(t, "")
	h.invite("game", "alex", "sam", "Minecraft")
	for n, owner := range []string{"alex", "sam", ""} {
		ip := fmt.Sprintf("127.0.2.%d", n+1)
		h.use(owner, copyBuffer-1)
		h.refused(ip, "alex", "game", linkMonth)
		h.refused(ip, "sam", "game", linkMonth)
		h.waitLink("alex", "game", linkMonth)
		h.waitLink("sam", "game", linkMonth)
		if v, err := h.hub.apply("sam", Request{Op: "capacity"}, ""); err != nil || v.Capacity == linkMonth != (owner != "alex") {
			t.Fatal(owner, v.Capacity, err)
		}
		// A new month starts with a full allowance.
		m := h.hub.meter
		m.mu.Lock()
		m.usage.Month = time.Now().UTC().AddDate(0, -2, 0).Format("2006-01")
		m.mu.Unlock()
		host, guest := h.admitted(ip, "alex", "game"), h.admitted(ip, "sam", "game")
		send(t, host, guest, "new month")
		h.waitLink("sam", "game", linkReady)
		host.Close()
		h.waitLink("sam", "game", linkWaiting)
	}

	// The allowance of the receiving side runs out in the middle of a game.
	host, guest := h.admitted("127.0.2.8", "alex", "game"), h.admitted("127.0.2.8", "sam", "game")
	send(t, host, guest, "playing")
	h.use("sam", 1000)
	go io.WriteString(host, strings.Repeat("x", 5000))
	h.waitLink("alex", "game", linkMonth)
	h.waitLink("sam", "game", linkMonth)
	h.refused("127.0.2.9", "sam", "game", linkMonth)
}

func TestSpentFollowsTheCalendar(t *testing.T) {
	now := time.Date(2026, 12, 31, 23, 0, 0, 0, time.UTC)
	m := &publicMeter{seal: "test", usage: publicUsage{Month: "2026-12", Reserved: publicRelayAccount, Accounts: map[string]int64{}}}
	m.usage.Accounts[m.relayAccount("sam")] = publicRelayAccount
	if !m.spent(now, "alex", "sam") || m.spent(now, "alex") || m.spent(now) {
		t.Fatal("account limit")
	}
	m.accountCredit = map[string]int64{m.relayAccount("sam"): copyBuffer}
	if m.spent(now, "sam") {
		t.Fatal("ignored what is already reserved")
	}
	m.accountCredit = nil
	m.usage.Reserved = publicMonthly - publicControlReserve
	if !m.spent(now) {
		t.Fatal("service limit")
	}
	if m.spent(now.Add(2*time.Hour), "sam") || !m.spent(now.AddDate(0, -1, 0)) {
		t.Fatal("month change")
	}
}

func TestMonthRollsOverDuringGame(t *testing.T) {
	h := newHarbor(t, "")
	h.invite("game", "alex", "sam", "Minecraft")
	host, guest := h.admitted("127.0.2.1", "alex", "game"), h.admitted("127.0.2.1", "sam", "game")
	send(t, host, guest, "december")
	h.use("sam", 0)
	m := h.hub.meter
	m.mu.Lock()
	m.usage.Month = time.Now().UTC().AddDate(0, -2, 0).Format("2006-01")
	m.mu.Unlock()
	send(t, host, guest, "january")
	h.waitLink("sam", "game", linkReady)
}

func TestLinkFollowsTheRelayAndIsNeverSaved(t *testing.T) {
	h := newHarbor(t, "")
	h.invite("game", "alex", "sam", "Palworld")
	h.waitLink("alex", "game", linkWaiting)
	h.hub.mu.Lock()
	h.hub.last[hash("alex")] -= 60
	h.hub.mu.Unlock()
	h.waitLink("sam", "game", linkOffline)
	host := h.admitted("127.0.2.1", "alex", "game")
	h.waitLink("sam", "game", linkWaiting) // its socket is proof enough
	h.waitLink("alex", "game", linkWaiting)
	guest := h.admitted("127.0.2.1", "sam", "game")
	h.waitLink("alex", "game", linkWaiting) // paired, but no game has used it
	send(t, host, guest, "first")
	h.waitLink("alex", "game", linkReady)
	h.waitLink("sam", "game", linkReady)

	// A quiet game that cannot get its slot back ends as busy.
	h.hub.relay.mu.Lock()
	h.hub.relay.pairs["game"].lastPacket = time.Now().Add(-time.Hour)
	h.hub.relay.mu.Unlock()
	for i := range publicPairs {
		id := fmt.Sprint("busy", i)
		h.invite(id, fmt.Sprint("x", i), fmt.Sprint("y", i), "Minecraft")
		ip := fmt.Sprintf("127.0.3.%d", i+1)
		a, b := h.admitted(ip, fmt.Sprint("x", i), id), h.admitted(ip, fmt.Sprint("y", i), id)
		send(t, a, b, "game")
	}
	io.WriteString(host, "resume")
	h.waitLink("alex", "game", linkBusy)
	h.waitLink("sam", "game", linkBusy)
	expectClosed(t, guest)

	host = h.admitted("127.0.2.1", "alex", "game")
	h.waitLink("sam", "game", linkWaiting)
	h.refused("127.0.2.1", "sam", "game", linkBusy)
	h.waitLink("sam", "game", linkBusy)

	// Write the database while every kind of link exists.
	if _, err := h.hub.apply("sam", Request{Op: "profile", Avatar: icons[1]}, ""); err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile(filepath.Join(h.root, "community.json"))
	if err != nil || !bytes.Contains(raw, []byte(`"game"`)) {
		t.Fatal("not saved", err)
	}
	var saved struct{ Invites map[string]map[string]any }
	if err := json.Unmarshal(raw, &saved); err != nil {
		t.Fatal(err)
	}
	for id, i := range saved.Invites {
		if _, found := i["Link"]; found {
			t.Fatal("link saved for", id)
		}
	}
	if _, err := h.hub.apply("sam", Request{Op: "close", ID: "game"}, ""); err != nil {
		t.Fatal(err)
	}
	expectClosed(t, host)
	if _, _, failure := h.hub.relay.status("game"); failure != "" || len(h.hub.relay.failures) != 0 {
		t.Fatal("closed invite still remembered")
	}
}

func TestRestartedHostIsOffline(t *testing.T) {
	h := newHarbor(t, "")
	h.invite("game", "alex", "sam", "Minecraft")
	h.hub.mu.Lock()
	h.hub.resuming["game"] = time.Now().Unix() + hostGrace
	h.hub.mu.Unlock()
	h.waitLink("sam", "game", linkOffline)
	h.refused("127.0.2.1", "sam", "game", linkOffline)
	h.waitLink("alex", "game", linkWaiting) // its poll confirms the session
	h.admitted("127.0.2.1", "sam", "game")
}

func TestCapacityChangesNothing(t *testing.T) {
	h := newHarbor(t, "")
	h.invite("game", "alex", "sam", "Minecraft")
	h.invite("stale", "alex", "sam", "Minecraft")
	h.hub.mu.Lock()
	h.hub.db.Invites["stale"].Until = 1 // a poll would prune this and save
	h.hub.db.Users["sam"].Pending = hash("sam")
	d := h.hub.db.Devices[hash("sam")]
	d.Expires = time.Now().Unix() + 100 // a poll would renew this
	h.hub.db.Devices[hash("sam")] = d
	delete(h.hub.last, hash("sam"))
	before, _ := json.Marshal(h.hub.db)
	file := h.hub.file
	h.hub.file = filepath.Join(h.root, "missing", "community.json")
	for range 30 {
		h.hub.mu.Unlock()
		v, err := h.hub.apply("sam", Request{Op: "capacity"}, "")
		h.hub.mu.Lock()
		if err != nil || v.Capacity != "ok" || v.Me.Name != "" || v.Invites != nil {
			t.Fatal(v, err)
		}
	}
	after, _ := json.Marshal(h.hub.db)
	if !bytes.Equal(before, after) || len(h.hub.rate) != 0 || h.hub.last[hash("sam")] != 0 {
		t.Fatal("capacity left a trace")
	}
	h.hub.file = file
	h.hub.db.Invites["stale"].Until = time.Now().Unix() + 3600
	h.hub.mu.Unlock()
	if _, err := h.hub.apply("nobody", Request{Op: "capacity"}, ""); err != expired {
		t.Fatal("answered a stranger", err)
	}

	h.idleHosts()
	if v, _ := h.hub.apply("sam", Request{Op: "capacity"}, ""); v.Capacity != "ok" {
		t.Fatal("idle hosts do not stop a join", v.Capacity)
	}
	h.hub.relay.mu.Lock()
	for _, p := range h.hub.relay.pairs {
		p.conns[1] = p.conns[0]
		p.lastPacket = time.Now()
	}
	h.hub.relay.mu.Unlock()
	if v, _ := h.hub.apply("sam", Request{Op: "capacity"}, ""); v.Capacity != linkBusy {
		t.Fatal(v.Capacity)
	}
	h.hub.relay.mu.Lock()
	for _, p := range h.hub.relay.pairs {
		p.conns[1] = nil
	}
	h.hub.relay.mu.Unlock()
}

func TestSecondAddressIsTheSameService(t *testing.T) {
	h := newHarbor(t, "127.0.0.1:0")
	h.invite("game", "alex", "sam", "Minecraft")
	pin := func(l net.Listener) string {
		c := h.dial(l, "127.0.0.9").(*tls.Conn)
		defer c.Close()
		return hash(string(c.ConnectionState().PeerCertificates[0].Raw))
	}
	if l, _ := parse(h.Code); pin(h.listener) != l.Pin || pin(h.also) != l.Pin || l.Address != h.listener.Addr().String() {
		t.Fatal("different identity")
	}
	// One side on each address still makes one game.
	host := h.admitted("127.0.2.1", "alex", "game")
	guest := h.dial(h.also, "127.0.2.1")
	var got streamReply
	frame(guest, packet{"sam", Request{Op: "stream", ID: "game", Reasons: true}})
	if err := read(guest, &got, 100); err != nil || !got.OK {
		t.Fatal(got, err)
	}
	send(t, host, guest, "both doors")

	// Twelve connections per source, counted over both.
	for i := range 12 {
		h.dial([]net.Listener{h.listener, h.also}[i%2], "127.0.0.7")
	}
	for _, l := range []net.Listener{h.listener, h.also} {
		d := net.Dialer{LocalAddr: &net.TCPAddr{IP: net.ParseIP("127.0.0.7")}, Timeout: time.Second}
		if c, err := tls.DialWithDialer(&d, "tcp4", l.Addr().String(), &tls.Config{InsecureSkipVerify: true}); err == nil {
			c.Close()
			t.Fatal("limits are separate")
		}
	}
	addresses := []string{h.listener.Addr().String(), h.also.Addr().String()}
	h.Close()
	for _, a := range addresses {
		if c, err := net.Dial("tcp4", a); err == nil {
			c.Close()
			t.Fatal("still open after close", a)
		}
	}
}

func TestSecondAddressFailure(t *testing.T) {
	taken, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer taken.Close()
	root := t.TempDir()
	if s, err := StartPublicAlso(root, "127.0.0.1:0", taken.Addr().String(), ""); err == nil {
		s.Close()
		t.Fatal("started without its second address")
	} else if !strings.Contains(err.Error(), taken.Addr().String()) {
		t.Fatal("unclear", err)
	}
	if s, err := startService(root, "127.0.0.1:0", "127.0.0.1:0", "", false); err == nil {
		s.Close()
		t.Fatal("private community opened a second address")
	}
	s, err := StartPublic(root, "127.0.0.1:0", "") // nothing was left behind
	if err != nil {
		t.Fatal(err)
	}
	s.Close()
}

func TestPublicStats(t *testing.T) {
	h := newHarbor(t, "")
	h.invite("secretgame", "alex", "sam", "Minecraft")
	host, guest := h.admitted("127.0.2.1", "alex", "secretgame"), h.admitted("127.0.2.1", "sam", "secretgame")
	send(t, host, guest, "12345")
	h.refused("127.0.2.1", "sam", "secretgame", linkBusy)
	h.refused("127.0.2.1", "sam", "nothing", linkDenied)
	h.Close()
	file := filepath.Join(h.root, "public-stats.json")
	st, err := os.Stat(file)
	if err != nil || st.Mode().Perm() != 0600 {
		t.Fatal("not private", err)
	}
	raw, _ := os.ReadFile(file)
	want := `{"` + time.Now().UTC().Format(time.DateOnly) + `":{"PeakActive":1,"PeakWaiting":2,"Completed":1,"Refused":{"denied":1,"duplicate":1},"Bytes":5}}`
	if string(raw) != want {
		t.Fatalf("got %s want %s", raw, want)
	}

	now := time.Date(2026, 12, 28, 12, 0, 0, 0, time.UTC)
	old := map[string]*publicDay{"2026-09-29": {Completed: 1}, "2026-09-30": {Completed: 2}, "2026-12-28": {Completed: 3}}
	if err := save(file, old); err != nil {
		t.Fatal(err)
	}
	s := openStats(h.root, now)
	if len(s.days) != 2 || s.days["2026-09-29"] != nil {
		t.Fatal("kept more than 90 days")
	}
	s.peak(now.AddDate(0, 0, 1), 3, 4)
	if len(s.days) != 2 || s.days["2026-12-29"].PeakActive != 3 {
		t.Fatal("day change")
	}
	for _, bad := range []string{"", "{", "null", "[]", `{"x":{}}`, `{"2026-12-28":null}`, `{"2026-12-28":{"Bytes":-1}}`} {
		if err := os.WriteFile(file, []byte(bad), 0600); err != nil {
			t.Fatal(err)
		}
		s := openStats(h.root, now)
		s.refuse(linkBusy)
		s.save()
		if raw, _ := os.ReadFile(file); s.dirty || !json.Valid(raw) || !bytes.Contains(raw, []byte(`"busy":1`)) {
			t.Fatalf("damaged file %q not replaced: %s", bad, raw)
		}
	}

	// A disk that refuses writes must not stop a game or lose the numbers.
	s = openStats(h.root, now)
	s.file = filepath.Join(h.root, "missing", "stats.json")
	s.refuse(linkBusy)
	s.save()
	if !s.dirty {
		t.Fatal("numbers dropped")
	}
}
