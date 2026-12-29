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
	if _, e = enroll("six", publicRegister); e == nil {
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
	if _, e = enroll("six", publicRegister); e == nil {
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
	for i := range 40 {
		if e := h.recordSignup(fmt.Sprint(i), now.Unix()); e != nil {
			t.Fatal(e)
		}
	}
	if h.recordSignup("new", now.Unix()) == nil || h.recordSignup("new", now.Unix()+86401) != nil {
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
		if _, e := r.join(fmt.Sprint(i), 0, a); e != nil {
			t.Fatal(e)
		}
	}
	if _, e := r.join("extra", 0, nil); !errors.Is(e, ErrFull) {
		t.Fatal("relay pair limit", e)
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
	if e != nil || meter.usage.Reserved == 0 {
		t.Fatal("relay unmetered", e)
	}
}
