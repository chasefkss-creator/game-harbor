package social

import (
	"net"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

var startup = Request{Op: "testConnection", ID: "startup"}

func TestStartupNetwork(t *testing.T) {
	k, e := keys(t.TempDir())
	if e != nil {
		t.Fatal(e)
	}
	var reply atomic.Pointer[View]
	var asked atomic.Int32
	answer := func(c net.Conn, p packet) {
		asked.Add(1)
		if p.Request.Op != "capacity" || p.Token != "t" {
			t.Error("sent", p.Request.Op)
		}
		if v := reply.Load(); v != nil {
			frame(c, v)
		}
	}
	one, two, wrong := fakeWith(t, k, answer), fakeWith(t, k, answer), newFake(t, answer)
	for _, test := range []struct {
		name, address, backup, token string
		view                         *View
		want                         string
		remembered                   bool
	}{
		{"ready", one.address, two.address, "t", &View{Capacity: "ok"}, testOK, false},
		{"backup", shut(t), two.address, "t", &View{Capacity: "ok"}, testBackup, true},
		{"new player", one.address, two.address, "", nil, testSignedOut, false},
		{"new player on backup", shut(t), two.address, "", nil, testBackup, true},
		{"expired", one.address, two.address, "t", &View{Error: expired.Error()}, testSignedOut, false},
		{"expired on backup", shut(t), two.address, "t", &View{Error: expired.Error()}, testSignedOut, true},
		{"busy", one.address, two.address, "t", &View{Capacity: "busy"}, linkBusy, false},
		{"month on backup", shut(t), two.address, "t", &View{Capacity: "month"}, linkMonth, true},
		{"unreachable", shut(t), shut(t), "t", nil, linkUnreachable, false},
		{"new player unreachable", shut(t), shut(t), "", nil, linkUnreachable, false},
		{"identity", wrong.address, two.address, "t", nil, testIdentity, false},
		{"identity on backup", shut(t), wrong.address, "", nil, testIdentity, false},
		{"refused", one.address, two.address, "t", &View{Error: denied.Error()}, testUnknown, false},
		{"strange answer", one.address, two.address, "t", &View{Capacity: "plenty"}, testUnknown, false},
		{"hangs up on backup", shut(t), two.address, "t", nil, testUnknown, false},
	} {
		t.Run(test.name, func(t *testing.T) {
			r := useOnline(t, test.address, test.backup, one.pin)
			reply.Store(test.view)
			c := signedIn(t, login{test.address, one.pin, test.token})
			file := filepath.Join(c.Home, "community-login.json")
			before, _ := os.ReadFile(file)
			calls := asked.Load()
			c.mu.Lock() // another action is in progress
			defer c.mu.Unlock()
			s, e := c.Handle(startup, nil)
			if e != nil || s.Connection != test.want || !s.Public {
				t.Fatal(s.Connection, s.Public, e)
			}
			if test.token == "" && asked.Load() != calls {
				t.Error("sent a request without an account")
			}
			if got := r.order()[0] == r.backup; got != test.remembered {
				t.Error("remembered the backup:", got)
			}
			after, _ := os.ReadFile(file)
			files, _ := os.ReadDir(c.Home)
			if string(before) != string(after) || len(files) > 1 || len(c.streams) != 0 || c.beat != nil {
				t.Error("startup changed saved data")
			}
		})
	}
}

func TestStartupRouteIsUsed(t *testing.T) {
	k, e := keys(t.TempDir())
	if e != nil {
		t.Fatal(e)
	}
	two := fakeWith(t, k, func(c net.Conn, p packet) { frame(c, View{Capacity: "ok"}) })
	quiet, seen := silent(t)
	useOnline(t, quiet, two.address, two.pin)
	l := login{quiet, two.pin, "t"}
	if s, e := signedIn(t, l).Handle(startup, nil); e != nil || s.Connection != testBackup {
		t.Fatal(s.Connection, e)
	}
	tried, start := seen.Load(), time.Now()
	if _, e := l.call(Request{Op: "poll"}); e != nil {
		t.Fatal(e)
	}
	if seen.Load() != tried || time.Since(start) >= backupDelay {
		t.Fatal("the next call waited for the blocked port")
	}
}

func TestStartupKeepsPrivateChoice(t *testing.T) {
	public, home := newFake(t, echoView), newFake(t, echoView)
	useOnline(t, public.address, public.address, public.pin)
	for _, test := range []struct {
		l    login
		want string
	}{
		{home.login("t"), testHome},
		{login{"192.168.1.20:18879", home.pin, "t"}, testHome},
		{login{"100.64.0.9:18879", home.pin, "t"}, testHome},
		{login{public.address, home.pin, "t"}, testHome}, // same address, another certificate
		{login{"203.0.113.9:18880", home.pin, "t"}, startupPrivate},
		{login{"203.0.113.9:18880", public.pin, "t"}, startupPrivate},
	} {
		s, e := signedIn(t, test.l).Handle(startup, nil)
		if e != nil || s.Connection != test.want || s.Public {
			t.Error(test.l.Address, s.Connection, s.Public, e)
		}
	}
	// The online marker selects the second saved login.
	c := signedIn(t, public.login("t"))
	if e := save(filepath.Join(c.Home, "community-use-online.json"), true); e != nil {
		t.Fatal(e)
	}
	if e := save(filepath.Join(c.Home, "community-online.json"), login{"203.0.113.9:18880", home.pin, "t"}); e != nil {
		t.Fatal(e)
	}
	if s, e := c.Handle(startup, nil); e != nil || s.Connection != startupPrivate || s.Public {
		t.Error(s.Connection, s.Public, e)
	}
	if public.opened.Load() != 0 || home.opened.Load() != 0 {
		t.Error("contacted a service")
	}
}

func TestStartupRejectsDamagedLogin(t *testing.T) {
	public := newFake(t, echoView)
	useOnline(t, public.address, public.address, public.pin)
	pin := public.pin
	for _, data := range []string{
		"", "{", "null", "[]", "{}", `{"Address":5}`,
		`{"Address":"` + public.address + `","Pin":"` + pin + `"}`,
		`{"Address":"","Pin":"` + pin + `","Token":"secret"}`,
		`{"Address":"example.com:18880","Pin":"` + pin + `","Token":"secret"}`,
		`{"Address":"203.0.113.9","Pin":"` + pin + `","Token":"secret"}`,
		`{"Address":"203.0.113.9:18880/x","Pin":"` + pin + `","Token":"secret"}`,
		`{"Address":"203.0.113.9:18880","Pin":"short","Token":"secret"}`,
		`{"Address":"203.0.113.9:18880","Pin":"` + pin + `","Token":"` + strings.Repeat("s", 9000) + `"}`,
	} {
		c := &Client{Home: t.TempDir()}
		file := filepath.Join(c.Home, "community-login.json")
		if e := os.WriteFile(file, []byte(data), 0600); e != nil {
			t.Fatal(e)
		}
		s, e := c.Handle(startup, nil)
		if e == nil || s.Public || s.Connection != "" || strings.Contains(e.Error(), "secret") {
			t.Errorf("%.80s: %q %t %v", data, s.Connection, s.Public, e)
		}
	}
	c := &Client{Home: t.TempDir()}
	if e := os.Mkdir(filepath.Join(c.Home, "community-login.json"), 0700); e != nil {
		t.Fatal(e)
	}
	if _, e := c.Handle(startup, nil); e == nil {
		t.Error("accepted a folder")
	}
	if public.opened.Load() != 0 {
		t.Error("contacted the public service")
	}
	phone := &Client{Home: t.TempDir(), Companion: true}
	if _, e := phone.Handle(startup, nil); e == nil {
		t.Error("available on the phone")
	}
}
