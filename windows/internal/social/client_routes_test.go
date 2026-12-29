package social

import (
	"context"
	"crypto/tls"
	"errors"
	"io"
	"net"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

// fakeService speaks the service's protocol with a scripted answer.
type fakeService struct {
	address, pin string
	opened       atomic.Int32 // connections that proved the certificate
	closed       atomic.Int32
}

func newFake(t *testing.T, answer func(net.Conn, packet)) *fakeService {
	t.Helper()
	k, e := keys(t.TempDir())
	if e != nil {
		t.Fatal(e)
	}
	return fakeWith(t, k, answer)
}
func fakeWith(t *testing.T, k credentials, answer func(net.Conn, packet)) *fakeService {
	t.Helper()
	cert, e := tls.X509KeyPair(k.Cert, k.Key)
	if e != nil {
		t.Fatal(e)
	}
	ln, e := net.Listen("tcp4", "127.0.0.1:0")
	if e != nil {
		t.Fatal(e)
	}
	t.Cleanup(func() { ln.Close() })
	f := &fakeService{address: ln.Addr().String(), pin: hash(string(cert.Certificate[0]))}
	go func() {
		for {
			raw, e := ln.Accept()
			if e != nil {
				return
			}
			go func() {
				c := tls.Server(raw, &tls.Config{Certificates: []tls.Certificate{cert}, MinVersion: tls.VersionTLS13})
				defer c.Close()
				if c.Handshake() != nil {
					return
				}
				f.opened.Add(1)
				defer f.closed.Add(1)
				var p packet
				if read(c, &p, 8192) == nil {
					answer(c, p)
				}
			}()
		}
	}()
	return f
}
func (f *fakeService) login(token string) login { return login{f.address, f.pin, token} }

// useOnline makes the test services the built-in one.
func useOnline(t *testing.T, address, backup, pin string) *onlineRoutes {
	old := online.Load()
	r := &onlineRoutes{address: address, backup: backup, pin: pin}
	online.Store(r)
	t.Cleanup(func() { online.Store(old) })
	return r
}

// shut returns a local address that refuses connections.
func shut(t *testing.T) string {
	ln, e := net.Listen("tcp4", "127.0.0.1:0")
	if e != nil {
		t.Fatal(e)
	}
	defer ln.Close()
	return ln.Addr().String()
}

// silent accepts connections and never says anything, like a filtered port.
func silent(t *testing.T) (string, *atomic.Int32) {
	ln, e := net.Listen("tcp4", "127.0.0.1:0")
	if e != nil {
		t.Fatal(e)
	}
	t.Cleanup(func() { ln.Close() })
	var seen atomic.Int32
	go func() {
		for {
			c, e := ln.Accept()
			if e != nil {
				return
			}
			seen.Add(1)
			t.Cleanup(func() { c.Close() })
		}
	}()
	return ln.Addr().String(), &seen
}
func eventually(t *testing.T, what string, ok func() bool) {
	t.Helper()
	for end := time.Now().Add(8 * time.Second); !ok(); time.Sleep(5 * time.Millisecond) {
		if time.Now().After(end) {
			t.Fatal("timeout waiting for ", what)
		}
	}
}
func echoView(c net.Conn, p packet) { frame(c, View{Current: p.Request.Op}) }

func TestBuiltInRoutes(t *testing.T) {
	r := online.Load()
	l, e := parse(PublicCommunity)
	if e != nil || !r.serves(l) || r.address != l.Address || strings.TrimSuffix(r.backup, ":443")+":18880" != r.address {
		t.Fatal("wrong built-in routes", r.address, r.backup, e)
	}
	other := l
	other.Pin = strings.Repeat("0", 64)
	moved := l
	moved.Address = "203.0.113.9:18880"
	if r.serves(other) || r.serves(moved) {
		t.Fatal("the second port was offered to another service")
	}
}
func TestDialRoutes(t *testing.T) {
	k, e := keys(t.TempDir())
	if e != nil {
		t.Fatal(e)
	}
	one, two, wrong := fakeWith(t, k, echoView), fakeWith(t, k, echoView), newFake(t, echoView)
	quiet, _ := silent(t)
	for _, test := range []struct {
		name, address, backup string
		used                  *fakeService
		least, most           time.Duration
		failure               error
	}{
		{"primary only", one.address, shut(t), one, 0, time.Second, nil},
		{"backup only", shut(t), two.address, two, 0, time.Second, nil},
		{"slow primary", quiet, two.address, two, backupDelay, backupDelay + time.Second, nil},
		{"both blocked", shut(t), shut(t), nil, 0, time.Second, errUnreachable},
		{"both silent", quiet, quiet, nil, dialLimit, dialLimit + time.Second, errUnreachable},
		{"wrong pin", wrong.address, two.address, nil, 0, time.Second, errIdentity},
		{"wrong pin on backup", shut(t), wrong.address, nil, 0, time.Second, errIdentity},
	} {
		t.Run(test.name, func(t *testing.T) {
			useOnline(t, test.address, test.backup, one.pin)
			first, second := one.opened.Load(), two.opened.Load()
			start := time.Now()
			v, e := login{test.address, one.pin, "t"}.call(Request{Op: "poll"})
			if took := time.Since(start); took < test.least || took > test.most {
				t.Error("took", took)
			}
			if !errors.Is(e, test.failure) || e == nil && v.Current != "poll" {
				t.Error("answer", v.Current, e)
			}
			count := one.opened.Load() - first + two.opened.Load() - second
			if test.used == nil && count != 0 || test.used != nil && count != 1 {
				t.Error("connections", count)
			}
			if test.used == two && two.opened.Load() == second {
				t.Error("wrong route")
			}
		})
	}
}
func TestSlowLoserIsClosed(t *testing.T) {
	k, e := keys(t.TempDir())
	if e != nil {
		t.Fatal(e)
	}
	var asked atomic.Int32
	count := func(c net.Conn, p packet) { asked.Add(1); echoView(c, p) }
	one, two := fakeWith(t, k, count), fakeWith(t, k, count)
	// Deliver the primary's bytes just after the backup has been started.
	ln, e := net.Listen("tcp4", "127.0.0.1:0")
	if e != nil {
		t.Fatal(e)
	}
	defer ln.Close()
	drained := make(chan struct{})
	go func() {
		defer close(drained)
		c, e := ln.Accept()
		if e != nil {
			return
		}
		defer c.Close()
		time.Sleep(backupDelay)
		up, e := net.Dial("tcp4", one.address)
		if e != nil {
			return
		}
		defer up.Close()
		// The proxy must forward the client's EOF even when the racing
		// connection is cancelled before it sends a request. Otherwise the
		// upstream waits forever and the reverse copy cannot finish.
		forwarded := make(chan struct{})
		go func() {
			defer close(forwarded)
			io.Copy(up, c)
			up.(*net.TCPConn).CloseWrite()
		}()
		io.Copy(c, up)
		c.Close()
		<-forwarded
	}()
	useOnline(t, ln.Addr().String(), two.address, one.pin)
	if _, e := (login{ln.Addr().String(), one.pin, "t"}).call(Request{Op: "say"}); e != nil {
		t.Fatal(e)
	}
	select {
	case <-drained:
	case <-time.After(5 * time.Second):
		t.Fatal("client left a connection open at the proxy")
	}
	eventually(t, "both to close", func() bool {
		return one.closed.Load() == one.opened.Load() && two.closed.Load() == two.opened.Load()
	})
	if asked.Load() != 1 {
		t.Fatal("request sent", asked.Load(), "times")
	}
}
func TestRequestIsNeverRepeated(t *testing.T) {
	k, e := keys(t.TempDir())
	if e != nil {
		t.Fatal(e)
	}
	var asked atomic.Int32
	drop := func(net.Conn, packet) { asked.Add(1) }
	one, two := fakeWith(t, k, drop), fakeWith(t, k, drop)
	useOnline(t, one.address, two.address, one.pin)
	if _, e := one.login("t").call(Request{Op: "say"}); e == nil || asked.Load() != 1 {
		t.Fatal("sent", asked.Load(), e)
	}
}
func TestWorkingRouteIsRemembered(t *testing.T) {
	k, e := keys(t.TempDir())
	if e != nil {
		t.Fatal(e)
	}
	one, two := fakeWith(t, k, echoView), fakeWith(t, k, echoView)
	quiet, seen := silent(t)
	r := useOnline(t, quiet, two.address, one.pin)
	l := login{quiet, one.pin, "t"}
	for range 3 {
		if _, e := l.call(Request{Op: "poll"}); e != nil {
			t.Fatal(e)
		}
	}
	if seen.Load() != 1 {
		t.Fatal("waited for the blocked port", seen.Load(), "times")
	}
	// The backup stops working and the usual port returns.
	r.address, r.backup = one.address, shut(t)
	r.until = time.Now().Add(time.Minute)
	if _, e := one.login("t").call(Request{Op: "poll"}); e != nil {
		t.Fatal("did not recover", e)
	}
	if r.order()[0] != one.address {
		t.Fatal("kept a route that failed")
	}
}

func TestPrivateCommunityHasOneRoute(t *testing.T) {
	k, e := keys(t.TempDir())
	if e != nil {
		t.Fatal(e)
	}
	two := fakeWith(t, k, echoView)
	useOnline(t, "127.0.0.1:1", two.address, two.pin)
	// Same certificate, another address: still not the built-in service.
	if _, e := (login{shut(t), two.pin, "t"}).call(Request{Op: "poll"}); e == nil || !strings.Contains(e.Error(), "this community") {
		t.Fatal(e)
	}
	if two.opened.Load() != 0 {
		t.Fatal("private login used the public backup")
	}
}
func TestDialCancels(t *testing.T) {
	quiet, _ := silent(t)
	r := useOnline(t, quiet, quiet, strings.Repeat("0", 64))
	ctx, cancel := context.WithCancel(t.Context())
	time.AfterFunc(50*time.Millisecond, cancel)
	start := time.Now()
	if _, e := r.dial(ctx); e == nil || time.Since(start) > time.Second {
		t.Fatal("slow to cancel", e, time.Since(start))
	}
}

func signedIn(t *testing.T, l login) *Client {
	c := &Client{Home: t.TempDir()}
	t.Cleanup(c.Close)
	if l.Token != "" {
		if e := save(filepath.Join(c.Home, "community-login.json"), l); e != nil {
			t.Fatal(e)
		}
	}
	return c
}
func TestConnectionTest(t *testing.T) {
	k, e := keys(t.TempDir())
	if e != nil {
		t.Fatal(e)
	}
	var reply atomic.Pointer[View]
	var wrongOp atomic.Bool
	answer := func(c net.Conn, p packet) {
		if p.Request.Op != "capacity" {
			wrongOp.Store(true)
		}
		frame(c, reply.Load())
	}
	one, two, wrong := fakeWith(t, k, answer), fakeWith(t, k, answer), newFake(t, answer)
	old := View{Error: denied.Error()}
	for _, test := range []struct {
		name, address, backup, token string
		view                         View
		want                         string
	}{
		{"room", one.address, two.address, "t", View{Capacity: "ok"}, testOK},
		{"room, no second port yet", one.address, shut(t), "t", View{Capacity: "ok"}, testOK},
		{"backup", shut(t), two.address, "t", View{Capacity: "ok"}, testBackup},
		{"backup but full", shut(t), two.address, "t", View{Capacity: "busy"}, linkBusy},
		{"signed out", one.address, two.address, "", View{}, testSignedOut},
		{"revoked", one.address, two.address, "t", View{Error: expired.Error()}, testSignedOut},
		{"busy", one.address, two.address, "t", View{Capacity: "busy"}, linkBusy},
		{"month", one.address, two.address, "t", View{Capacity: "month"}, linkMonth},
		{"unreachable", shut(t), shut(t), "t", View{}, linkUnreachable},
		{"identity", wrong.address, two.address, "t", View{Capacity: "ok"}, testIdentity},
		{"identity on backup", shut(t), wrong.address, "", View{}, testIdentity},
		{"older service", one.address, two.address, "t", old, testUnknown},
		{"strange answer", one.address, two.address, "t", View{Capacity: "plenty"}, testUnknown},
	} {
		t.Run(test.name, func(t *testing.T) {
			r := useOnline(t, test.address, test.backup, one.pin)
			reply.Store(&test.view)
			c := signedIn(t, login{test.address, one.pin, test.token})
			file := filepath.Join(c.Home, "community-login.json")
			before, _ := os.ReadFile(file)
			c.mu.Lock() // another action is in progress
			defer c.mu.Unlock()
			s, e := c.Handle(Request{Op: "testConnection"}, nil)
			if e != nil || s.Connection != test.want {
				t.Fatal(s.Connection, e)
			}
			after, _ := os.ReadFile(file)
			if string(before) != string(after) || len(c.streams) != 0 || c.beat != nil || !r.until.IsZero() || s.Me.Name != "" {
				t.Fatal("the test left something behind")
			}
		})
	}
	if wrongOp.Load() {
		t.Fatal("sent something other than capacity")
	}
	eventually(t, "test connections to close", func() bool {
		return one.closed.Load() == one.opened.Load() && two.closed.Load() == two.opened.Load()
	})
}
func TestConnectionTestAtHome(t *testing.T) {
	home := newFake(t, echoView)
	public := newFake(t, echoView)
	useOnline(t, public.address, public.address, public.pin)
	check := func(l login, want string) {
		t.Helper()
		s, e := signedIn(t, l).Handle(Request{Op: "testConnection"}, nil)
		if e != nil || s.Connection != want {
			t.Fatal(s.Connection, e)
		}
	}
	check(home.login("t"), testHome)
	check(login{shut(t), home.pin, "t"}, testHomeDown)
	check(login{home.address, strings.Repeat("0", 64), "t"}, testIdentity)
	if public.opened.Load() != 0 {
		t.Fatal("contacted the public service")
	}
	phone := &Client{Home: t.TempDir(), Companion: true}
	if _, e := phone.Handle(Request{Op: "testConnection"}, nil); e == nil {
		t.Fatal("available on the phone")
	}
}
