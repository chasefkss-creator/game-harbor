//go:build linux

package social

import (
	"bytes"
	"errors"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestPublicSignup(t *testing.T) {
	root := t.TempDir()
	svc, e := StartPublic(root, "127.0.0.1:0", "")
	if e != nil {
		t.Fatal(e)
	}
	defer func() { svc.Close() }()
	if other, e := StartPublic(root, "127.0.0.1:0", ""); e == nil {
		other.Close()
		t.Fatal("parallel meter")
	}
	l, e := parse(svc.Code)
	if e != nil || l.Token != publicRegister || svc.hub.registration == l.Token {
		t.Fatal("invalid public code")
	}
	l.Token = ""
	enroll := func(name, key string) (View, error) {
		return l.call(Request{Op: "register", Name: name, Device: "qa", Key: key})
	}
	if _, e = enroll("bad", svc.hub.registration); e == nil {
		t.Fatal("internal key accepted")
	}
	a, e := enroll("alex", publicRegister)
	if e != nil || !a.Public || !a.CanShare {
		t.Fatal("direct signup", e)
	}
	signed := l
	signed.Token = a.Token
	code, e := signed.call(Request{Op: "friendCode"})
	if e != nil || !strings.HasPrefix(code.FriendPass, "friend-") {
		t.Fatal("missing one-use code", e)
	}
	b, e := enroll("bob", code.FriendPass)
	if e != nil || !b.Public || !b.CanShare || len(b.Friends) != 1 || b.Friends[0].Name != "alex" {
		t.Fatal("guest signup", e)
	}
	if _, e = enroll("third", code.FriendPass); e == nil {
		t.Fatal("replay")
	}
	for _, n := range []string{"three", "four", "five"} {
		if _, e = enroll(n, publicRegister); e != nil {
			t.Fatal(e)
		}
	}
	if _, e = enroll("six", publicRegister); e == nil || !strings.Contains(e.Error(), "5 accounts") {
		t.Fatal("source IP limit")
	}
	svc.Close()
	next, e := StartPublic(root, "127.0.0.1:0", "")
	if e != nil {
		t.Fatal(e)
	}
	svc = next
	l.Address = svc.listener.Addr().String()
	signed.Address = l.Address
	if v, e := signed.call(Request{Op: "poll"}); e != nil || !v.Public || len(v.Friends) != 1 {
		t.Fatal("restart", e)
	}
	if _, e = enroll("six", publicRegister); e == nil || !strings.Contains(e.Error(), "5 accounts") {
		t.Fatal("restart reset registration limits")
	}
	raw, e := os.ReadFile(filepath.Join(root, "community.json"))
	if e != nil || bytes.Contains(raw, []byte("127.0.0.1")) || bytes.Contains(raw, []byte("six")) {
		t.Fatal("leaked address or rejected account")
	}
	if private, e := Start(root, "127.0.0.1:0", ""); e == nil {
		private.Close()
		t.Fatal("public storage opened as private")
	}
}

func TestPublicIsolation(t *testing.T) {
	root := t.TempDir()
	svc, e := Start(root, "127.0.0.1:0", "")
	if e != nil {
		t.Fatal(e)
	}
	old, e := parse(svc.Code)
	if e != nil {
		t.Fatal(e)
	}
	if _, e = old.call(Request{Op: "register", Name: "bad", Device: "qa", Key: publicRegister}); e == nil {
		t.Fatal("private service opened signup")
	}
	svc.Close()
	if bad, e := StartPublic(root, "127.0.0.1:0", ""); e == nil {
		bad.Close()
		t.Fatal("private key adopted without permission")
	}
	marker := filepath.Join(root, "allow-public-init")
	if e = os.WriteFile(marker, nil, 0600); e != nil {
		t.Fatal(e)
	}
	next, e := StartPublic(root, "127.0.0.1:0", "")
	if e != nil {
		t.Fatal(e)
	}
	current, e := parse(next.Code)
	if e != nil || current.Pin != old.Pin || next.hub.registration == old.Token || next.hub.relay.limit != publicPairs {
		t.Fatal("certificate provisioning")
	}
	if _, e = os.Stat(marker); !os.IsNotExist(e) {
		t.Fatal("marker not consumed")
	}
	next.Close()
	if e = os.Remove(filepath.Join(root, "public-usage.json")); e != nil {
		t.Fatal(e)
	}
	if bad, e := StartPublic(root, "127.0.0.1:0", ""); e == nil {
		bad.Close()
		t.Fatal("missing usage ledger reset")
	}
}

func TestPublicMeter(t *testing.T) {
	root := t.TempDir()
	now := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	m, e := openMeter(root, "test", now, true)
	if e != nil {
		t.Fatal(e)
	}
	if !m.charge(now, 1) || m.usage.Reserved != publicReserve {
		t.Fatal("initial reservation")
	}
	m, e = openMeter(root, "test", now, false)
	if e != nil {
		t.Fatal(e)
	}
	if m.credit != 0 || !m.charge(now, publicMonthly-publicReserve) || m.charge(now, 1) {
		t.Fatal("overspend")
	}
	later := now.AddDate(0, 1, 0)
	if !m.charge(later, 1) || m.charge(now, 1) {
		t.Fatal("calendar accounting")
	}
	if e = os.WriteFile(m.file, []byte("{}"), 0600); e != nil {
		t.Fatal(e)
	}
	if _, e = openMeter(root, "test", later, false); e == nil {
		t.Fatal("corrupt ledger reset")
	}
	m.file = filepath.Join(root, "missing", "meter.json")
	if m.charge(later, publicReserve) || m.charge(later, 1) {
		t.Fatal("spending after persistence failure")
	}
}

func TestPublicCapacity(t *testing.T) {
	now := time.Now()
	h := &Hub{}
	for i := range 100 {
		if e := h.recordSignup(fmt.Sprint(i), now.Unix()); e != nil {
			t.Fatal(e)
		}
	}
	if err := h.recordSignup("new", now.Unix()); err == nil || !strings.Contains(err.Error(), "100 new accounts") || h.recordSignup("new", now.Unix()+86401) != nil {
		t.Fatal("rolling daily capacity")
	}
	l := &publicListener{sources: map[string]*trafficWindow{}}
	for range 12 {
		if l.admit("one", now) == nil {
			t.Fatal("early rejection")
		}
	}
	if l.admit("one", now) != nil {
		t.Fatal("per-IP concurrency")
	}
	for i := range 52 {
		if l.admit(fmt.Sprint(i), now) == nil {
			t.Fatal("early global rejection")
		}
	}
	if l.admit("other", now) != nil {
		t.Fatal("global concurrency")
	}
	r := Relay{limit: publicPairs}
	for i := range publicPairs {
		a, b := net.Pipe()
		defer a.Close()
		defer b.Close()
		if _, e := r.join(fmt.Sprint(i), 0, a, fmt.Sprint("host", i)); e != nil {
			t.Fatal(e)
		}
	}
	a, b := net.Pipe()
	defer a.Close()
	defer b.Close()
	if _, e := r.join("extra", 0, a, "extra"); e != nil {
		t.Fatal("waiting hosts consumed game capacity", e)
	}
	for i := range publicPairs {
		x, y := net.Pipe()
		defer x.Close()
		defer y.Close()
		p, e := r.join(fmt.Sprint(i), 1, x, fmt.Sprint("guest", i))
		if e != nil || !p.admitPacket() {
			t.Fatal("unable to activate", e)
		}
	}
	if _, e := r.join("extra", 1, b, "other"); !errors.Is(e, ErrFull) {
		t.Fatal("relay pair limit", e)
	}
	r.CloseInvite("0")
	if _, e := r.join("extra", 1, b, "other"); e != nil {
		t.Fatal("freed slot unavailable", e)
	}
}

func TestMeteredPublicRelay(t *testing.T) {
	root := t.TempDir()
	svc, e := StartPublic(root, "127.0.0.1:0", "")
	if e != nil {
		t.Fatal(e)
	}
	defer svc.Close()
	testGame(t, svc.Code)
	meter, e := openMeter(root, svc.hub.registration, time.Now(), false)
	if e != nil || meter.usage.Reserved == 0 || len(meter.usage.Accounts) != 2 {
		t.Fatal("relay unmetered", e)
	}
}

func TestPublicAccountQuota(t *testing.T) {
	root := t.TempDir()
	now := time.Date(2026, 6, 1, 1, 0, 0, 0, time.UTC)
	m, err := openMeter(root, "test", now, true)
	if err != nil {
		t.Fatal(err)
	}
	// Prior versions only wrote an aggregate reservation. New code must
	// carry it forward, not reset the account or service on upgrade.
	if !m.charge(now, 1) {
		t.Fatal("initial charge")
	}
	m, err = openMeter(root, "test", now, false)
	if err != nil || m.usage.Reserved != publicReserve {
		t.Fatal("migration", err)
	}
	if !m.chargeFor(now, publicRelayAccount-1, "a") || !m.chargeFor(now, 1, "a") || m.chargeFor(now, 1, "a") {
		t.Fatal("individual limit")
	}
	m, err = openMeter(root, "test", now, false)
	if err != nil || m.chargeFor(now, 1, "a") || !m.chargeFor(now, 1, "b") {
		t.Fatal("shared or volatile quota", err)
	}
	available := publicMonthly - publicControlReserve - m.usage.Reserved + m.credit
	if !m.charge(now, available-1) || !m.chargeFor(now, 1, "b") || m.chargeFor(now, 1, "c") {
		t.Fatal("non-game reserve")
	}
	if !m.charge(now, publicControlReserve) || m.charge(now, 1) {
		t.Fatal("non-game allowance")
	}
	if !m.chargeFor(now.AddDate(0, 1, 0), 1, "a") || len(m.usage.Accounts) != 1 {
		t.Fatal("monthly reset")
	}
}

func TestPublicSignupAttemptsAreIndependent(t *testing.T) {
	h, err := openHub(t.TempDir(), "test")
	if err != nil {
		t.Fatal(err)
	}
	h.public = true
	q := Request{Op: "register", Key: publicRegister, Device: "pc", Name: "same"}
	if _, e := h.apply("", q, "one"); e != nil {
		t.Fatal(e)
	}
	for range 9 {
		if _, e := h.apply("", q, "one"); e == nil {
			t.Fatal("duplicate username")
		}
	}
	q.Name = "other"
	if _, e := h.apply("", q, "one"); e == nil || !strings.Contains(e.Error(), "minute") {
		t.Fatal("failed attempts not limited", e)
	}
	if _, e := h.apply("", q, "two"); e != nil {
		t.Fatal("different address was blocked", e)
	}
	if e := h.admitSignup("one", time.Now().Unix()+61); e != nil {
		t.Fatal("window did not reset", e)
	}
}

func TestRelayParticipantCapacity(t *testing.T) {
	r := Relay{limit: publicPairs}
	a, b := net.Pipe()
	defer a.Close()
	defer b.Close()
	for i := range publicAccountWaiting {
		if _, e := r.join(fmt.Sprint(i), 0, a, "host"); e != nil {
			t.Fatal(e)
		}
	}
	if _, e := r.join("excess", 0, a, "host"); !errors.Is(e, ErrFull) {
		t.Fatal("waiting account limit", e)
	}
	for i := range publicAccountPairs {
		p, e := r.join(fmt.Sprint(i), 1, b, fmt.Sprint("guest", i))
		if e != nil || !p.admitPacket() {
			t.Fatal("unable to activate", e)
		}
	}
	if !r.full("guest", "host") || r.full("unrelated", "others") {
		t.Fatal("participant capacity warning")
	}
	if _, e := r.join(fmt.Sprint(publicAccountPairs), 1, b, "newguest"); !errors.Is(e, ErrFull) {
		t.Fatal("active account limit", e)
	}
	if _, e := r.join("other", 0, a, "second"); e != nil {
		t.Fatal(e)
	}
	if _, e := r.join("other", 1, b, "third"); e != nil {
		t.Fatal(e)
	}
}

func TestRecoveryRemovalKeepsOtherInvites(t *testing.T) {
	h, err := openHub(t.TempDir(), "test")
	if err != nil {
		t.Fatal(err)
	}
	h.public = true
	register := func(name string) View {
		v, e := h.apply("", Request{Op: "register", Device: "PC", Key: publicRegister, Name: name}, "ip")
		if e != nil {
			t.Fatal(e)
		}
		return v
	}
	alex, bob, casey := register("alex"), register("bob"), register("casey")
	call := func(v View, q Request) View {
		out, e := h.apply(v.Token, q, "ip")
		if e != nil {
			t.Fatal(e)
		}
		return out
	}
	call(alex, Request{Op: "request", Target: "bob"})
	call(bob, Request{Op: "accept", Target: "alex"})
	call(alex, Request{Op: "invite", Target: "bob", Room: Room{Game: "Minecraft", Session: "one", Address: "local", Relay: true}})
	pending := call(View{}, Request{Op: "recover", Key: casey.Secret, Name: "casey", Device: "replacement"})
	key := hash(pending.Token)
	call(casey, Request{Op: "unlink", ID: h.db.Devices[key].ID})
	if h.db.Users["casey"].Pending != "" {
		t.Fatal("recovery device not cleared")
	}
	// A stale reference can also be present on upgrade.
	h.db.Users["casey"].Pending = key
	call(casey, Request{Op: "backup"})
	if v := call(bob, Request{Op: "poll"}); len(v.Invites) != 1 {
		t.Fatal("removed unrelated invitation")
	}
}

func TestHostHeartbeatGrace(t *testing.T) {
	h, err := openHub(t.TempDir(), "test")
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now().Unix()
	h.db.Devices["host"] = device{ID: "a", Owner: "host", Expires: now + 1000}
	h.last["host"] = now
	h.db.Invites["one"] = &Invite{ID: "one", Source: "a", Until: now + 600}
	if h.online("a", now+45) || h.prune(now+45) {
		t.Fatal("brief loss ended invitation or stale presence")
	}
	a, b := net.Pipe()
	defer a.Close()
	defer b.Close()
	if _, e := h.relay.join("one", 0, a, "host"); e != nil {
		t.Fatal(e)
	}
	if _, e := h.relay.join("one", 1, b, "guest"); e != nil {
		t.Fatal(e)
	}
	if h.prune(now + 181) {
		t.Fatal("active game ended on missed heartbeat")
	}
	h.relay.CloseInvite("one")
	if !h.prune(now+182) || len(h.db.Invites) != 0 {
		t.Fatal("orphaned invite survived grace")
	}
}

func TestRestartRequiresOriginalHostAndSession(t *testing.T) {
	root := t.TempDir()
	now := time.Now().Unix()
	h, e := openHub(root, "test")
	if e != nil {
		t.Fatal(e)
	}
	for _, name := range []string{"host", "guest"} {
		h.db.Users[name] = &account{Person: Person{Name: name}}
		h.db.Devices[hash(name)] = device{Owner: name, ID: name, Expires: now + 500}
	}
	h.db.Devices[hash("other")] = device{Owner: "host", ID: "other", Expires: now + 500}
	for _, id := range []string{"valid", "stale", "pending", "direct"} {
		h.db.Invites[id] = &Invite{ID: id, Source: "host", From: "host", To: "guest", Accepted: id != "pending", Recipient: "guest",
			Room: Room{Game: "Minecraft", Relay: id != "direct", Session: id}, Until: now + 450}
	}
	h.db.Invites["direct"].Room.Address = "192.168.10.55:25565"
	if e = save(h.file, h.db); e != nil {
		t.Fatal(e)
	}
	h, e = openHub(root, "test")
	if e != nil {
		t.Fatal(e)
	}
	if _, e = h.apply("host", Request{Op: "heartbeat"}, ""); e != nil {
		t.Fatal(e)
	}
	if _, e = h.apply("other", Request{Op: "poll", Active: []string{"valid"}}, ""); e != nil {
		t.Fatal(e)
	}
	if h.reachable(h.db.Invites["valid"], now) {
		t.Fatal("another device or heartbeat resumed the session")
	}
	if _, e = h.apply("guest", Request{Op: "join", ID: "pending"}, ""); e == nil {
		t.Fatal("accepted before original host confirmed")
	}
	v, e := h.apply("guest", Request{Op: "poll"}, "")
	if e != nil || len(v.Invites) != 4 {
		t.Fatal("guest lost invitations", e)
	}
	for _, i := range v.Invites {
		if i.Room.Address != "" {
			t.Fatal("old address shared")
		}
	}
	if _, e = h.apply("host", Request{Op: "poll", Active: []string{"valid", "pending"}}, ""); e != nil {
		t.Fatal(e)
	}
	if h.db.Invites["stale"] != nil || h.db.Invites["direct"] != nil || !h.reachable(h.db.Invites["valid"], now) {
		t.Fatal("incorrect sessions resumed")
	}
	if _, e = h.apply("guest", Request{Op: "join", ID: "pending"}, ""); e != nil {
		t.Fatal(e)
	}
	h, e = openHub(root, "test")
	if e != nil {
		t.Fatal(e)
	}
	if !h.prune(now+hostGrace+10) || len(h.db.Invites) != 0 {
		t.Fatal("unconfirmed session survived grace")
	}
}

func TestIdlePairedBridgesDoNotUseGameSlots(t *testing.T) {
	r := Relay{limit: publicPairs}
	a, b := net.Pipe()
	defer a.Close()
	defer b.Close()
	var idle []*pair
	for i := range publicPairs + 1 {
		id := fmt.Sprint(i)
		if _, err := r.join(id, 0, a, "host"+id); err != nil {
			t.Fatal(err)
		}
		p, err := r.join(id, 1, b, "guest"+id)
		if err != nil {
			t.Fatal(err)
		}
		idle = append(idle, p)
	}
	if r.full("other", "guest") {
		t.Fatal("idle sockets consumed all game slots")
	}
	for _, p := range idle[:publicPairs] {
		if !p.admitPacket() {
			t.Fatal("valid game blocked")
		}
	}
	if idle[publicPairs].admitPacket() || !r.full("other", "guest") {
		t.Fatal("ninth game exceeded limit")
	}
	r.mu.Lock()
	idle[0].lastPacket = time.Now().Add(-3 * time.Minute)
	r.mu.Unlock()
	if !idle[publicPairs].admitPacket() || idle[0].admitPacket() {
		t.Fatal("idle slot was not reclaimed or readmission bypassed the cap")
	}
}

func TestPublicNetworkExemption(t *testing.T) {
	const trusted = "192.0.2.1"
	const other = "192.0.2.2"
	now := time.Now()
	h := &Hub{uncappedSource: trusted}
	for range 12 {
		if err := h.admitSignup(trusted, now.Unix()); err != nil {
			t.Fatal(err)
		}
		if err := h.recordSignup(trusted, now.Unix()); err != nil {
			t.Fatal(err)
		}
	}
	for range 5 {
		if err := h.recordSignup(other, now.Unix()); err != nil {
			t.Fatal(err)
		}
	}
	if h.recordSignup(other, now.Unix()) == nil {
		t.Fatal("other network bypassed signup limit")
	}
	for len(h.db.Signups) < 100 {
		if err := h.recordSignup(trusted, now.Unix()); err != nil {
			t.Fatal(err)
		}
	}
	if h.recordSignup(trusted, now.Unix()) == nil {
		t.Fatal("shared signup limit was bypassed")
	}
	l := &publicListener{uncappedSource: trusted, sources: map[string]*trafficWindow{}}
	for range 41 {
		if l.admit(trusted, now) == nil {
			t.Fatal("trusted network hit a per-source connection limit")
		}
	}
	for range 12 {
		if l.admit(other, now) == nil {
			t.Fatal("other network was rejected early")
		}
	}
	if l.admit(other, now) != nil {
		t.Fatal("other network bypassed connection limit")
	}
}
