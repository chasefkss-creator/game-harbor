package social

import (
	"context"
	"encoding/binary"
	"encoding/json"
	"io"
	"net"
	"runtime"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

var quickPace = pace{first: 10 * time.Millisecond, most: 80 * time.Millisecond, patience: 200 * time.Millisecond, idle: 5 * time.Minute, fresh: 10 * time.Second, notice: time.Minute}

// begin runs a bridge for one invite. The test ends only once it has stopped.
func begin(t *testing.T, l login, game, dest string, p pace) *bridge {
	t.Helper()
	ctx, cancel := context.WithCancel(t.Context())
	b := &bridge{cancel: cancel, guest: dest == "", pace: p}
	if e := b.open(game, dest); e != nil {
		t.Fatal(e)
	}
	b.start(ctx, l, "invite", dest)
	t.Cleanup(func() { finish(t, b) })
	return b
}
func finish(t *testing.T, b *bridge) {
	t.Helper()
	b.close()
	done := make(chan struct{})
	go func() { b.wg.Wait(); close(done) }()
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Error("the bridge kept running after it was closed")
	}
}
func (b *bridge) shows(state string) func() bool {
	return func() bool { return b.link("", time.Now()) == state }
}
func stays(t *testing.T, b *bridge, state string, d time.Duration) {
	t.Helper()
	for end := time.Now().Add(d); time.Now().Before(end); time.Sleep(5 * time.Millisecond) {
		if got := b.link("", time.Now()); got != state {
			t.Fatalf("shows %q, want %q", got, state)
		}
	}
}
func join(t *testing.T, b *bridge) net.Conn {
	t.Helper()
	c, e := net.Dial("tcp4", b.listener.Addr().String())
	if e != nil {
		t.Fatal(e)
	}
	t.Cleanup(func() { c.Close() })
	return c
}

func TestStreamAnswers(t *testing.T) {
	for raw, want := range map[string]struct {
		ok, explains bool
		refused      string
	}{
		`true`:                            {true, false, ""},
		`false`:                           {false, false, linkFailed},
		`{"OK":true}`:                     {true, true, ""},
		`{"OK":false,"Reason":"busy"}`:    {false, true, linkBusy},
		`{"OK":false,"Reason":"month"}`:   {false, true, linkMonth},
		`{"OK":false,"Reason":"offline"}`: {false, true, linkOffline},
		`{"OK":false,"Reason":"ended"}`:   {false, true, linkEnded},
		`{"OK":false,"Reason":"denied"}`:  {false, true, linkEnded},
		`{"OK":false,"Reason":"ready"}`:   {false, true, linkFailed},
		`{"OK":false,"Reason":"<b>"}`:     {false, true, linkFailed},
		`{}`:                              {false, true, linkFailed},
		`null`:                            {false, true, linkFailed},
		`"yes"`:                           {false, true, linkFailed},
	} {
		if ok, explains, refused := streamAnswer([]byte(raw)); ok != want.ok || explains != want.explains || refused != want.refused {
			t.Error(raw, ok, explains, refused)
		}
	}
}
func TestStreamRefusals(t *testing.T) {
	var answer atomic.Value
	var asked atomic.Value
	f := newFake(t, func(c net.Conn, p packet) {
		asked.Store(p.Request)
		if v := answer.Load().(string); v != "" {
			frame(c, json.RawMessage(v))
		}
	})
	for reply, want := range map[string]string{
		"": linkFailed, "false": linkFailed, `{"Reason":"busy"}`: linkBusy,
		`{"Reason":"` + strings.Repeat("x", 300) + `"}`: linkFailed,
	} {
		answer.Store(reply)
		if c, _, refused := f.login("t").stream(t.Context(), "invite"); c != nil || refused != want {
			t.Error(reply, refused)
		}
	}
	if q := asked.Load().(Request); q.Op != "stream" || q.ID != "invite" || !q.Reasons {
		t.Fatal("request", q)
	}
	if _, _, refused := (login{shut(t), f.pin, "t"}).stream(t.Context(), "invite"); refused != linkUnreachable {
		t.Fatal(refused)
	}
	if _, _, refused := (login{f.address, strings.Repeat("0", 64), "t"}).stream(t.Context(), "invite"); refused != linkDenied {
		t.Fatal(refused)
	}
}
func TestRetryBounds(t *testing.T) {
	r := retry{first: normalPace.first, most: normalPace.most}
	varied := false
	for n := range 60 {
		full := min(10*time.Second, 250*time.Millisecond<<min(n, 10))
		d := r.next(true)
		if d < full/2 || d > full {
			t.Fatal(n, d, full)
		}
		varied = varied || d != full && d != full/2
	}
	if !varied {
		t.Fatal("no jitter")
	}
	if d := r.next(false); d > 250*time.Millisecond {
		t.Fatal("not reset", d)
	}
	if d := r.next(true); d > 250*time.Millisecond {
		t.Fatal("not reset", d)
	}
}
func TestCloseDuringBackoff(t *testing.T) {
	var calls atomic.Int32
	f := newFake(t, func(c net.Conn, p packet) { calls.Add(1); frame(c, streamReply{Reason: linkMonth}) })
	p := quickPace
	p.first, p.most = time.Hour, time.Hour
	b := begin(t, f.login("t"), "Minecraft", "127.0.0.1:1", p)
	eventually(t, "month", b.shows(linkMonth))
	finish(t, b)
	if calls.Load() != 1 {
		t.Fatal("redialled", calls.Load())
	}
}
func TestHostBacksOffAndRecovers(t *testing.T) {
	var calls, admit atomic.Int32
	f := newFake(t, func(c net.Conn, p packet) {
		calls.Add(1)
		if admit.Load() == 0 {
			frame(c, streamReply{Reason: linkMonth})
			return
		}
		frame(c, streamReply{OK: true})
		io.Copy(io.Discard, c)
	})
	b := begin(t, f.login("t"), "Minecraft", "127.0.0.1:1", quickPace)
	eventually(t, "month", b.shows(linkMonth))
	stays(t, b, linkMonth, 400*time.Millisecond) // redialling is not news
	if n := calls.Load(); n < 4 || n > 20 {
		t.Fatal("dials", n)
	}
	admit.Store(1)
	eventually(t, "waiting", b.shows(linkWaiting))
	stays(t, b, linkWaiting, 100*time.Millisecond)
}

// The service hangs up after 25 seconds without a guest. That is not a failure.
func TestHostKeepsWaiting(t *testing.T) {
	var calls atomic.Int32
	f := newFake(t, func(c net.Conn, p packet) {
		calls.Add(1)
		frame(c, true)
		time.Sleep(40 * time.Millisecond)
	})
	p := quickPace
	p.patience, p.most = 30*time.Millisecond, time.Hour
	b := begin(t, f.login("t"), "Minecraft", "127.0.0.1:1", p)
	eventually(t, "waiting", b.shows(linkWaiting))
	stays(t, b, linkWaiting, 700*time.Millisecond)
	if calls.Load() < 8 {
		t.Fatal("slow to redial", calls.Load())
	}
}
func TestHostGameDown(t *testing.T) {
	f := newFake(t, func(c net.Conn, p packet) {
		frame(c, streamReply{OK: true})
		c.Write([]byte("hello"))
		io.Copy(io.Discard, c)
	})
	b := begin(t, f.login("t"), "Minecraft", shut(t), quickPace)
	eventually(t, "offline", b.shows(linkOffline))
	stays(t, b, linkOffline, 200*time.Millisecond)
}
func TestGuestWaitsForItsGame(t *testing.T) {
	var calls atomic.Int32
	speak := make(chan string)
	f := newFake(t, func(c net.Conn, p packet) {
		calls.Add(1)
		frame(c, streamReply{OK: true})
		go io.Copy(io.Discard, c)
		for s := range speak {
			if s == "" {
				return
			}
			io.WriteString(c, s)
		}
	})
	b := begin(t, f.login("t"), "Minecraft", "", quickPace)
	stays(t, b, linkWaiting, 100*time.Millisecond)
	if calls.Load() != 0 {
		t.Fatal("dialled before the game connected")
	}
	game := join(t, b)
	eventually(t, "the call", func() bool { return calls.Load() == 1 })
	time.Sleep(50 * time.Millisecond)
	stays(t, b, linkWaiting, 100*time.Millisecond) // admitted is not connected
	speak <- "hello"
	expect(t, game, "hello")
	eventually(t, "ready", b.shows(linkReady))
	speak <- ""
	eventually(t, "waiting", b.shows(linkWaiting))
	// Silence and then a closed connection: the host's side is missing.
	join(t, b)
	eventually(t, "second call", func() bool { return calls.Load() == 2 })
	speak <- ""
	eventually(t, "offline", b.shows(linkOffline))
	// The player giving up is nobody's failure.
	join(t, b).Close()
	eventually(t, "waiting again", b.shows(linkWaiting))
	close(speak)
}
func TestGuestRefusalFades(t *testing.T) {
	f := newFake(t, func(c net.Conn, p packet) { frame(c, streamReply{Reason: linkBusy}) })
	p := quickPace
	p.notice = 150 * time.Millisecond
	b := begin(t, f.login("t"), "Terraria", "", p)
	join(t, b)
	eventually(t, "busy", b.shows(linkBusy))
	eventually(t, "waiting", b.shows(linkWaiting))
}
func TestLinkMerge(t *testing.T) {
	asked := time.Now()
	for _, test := range []struct {
		guest         bool
		local, server string
		newer         bool
		want          string
	}{
		{true, linkWaiting, "", false, linkWaiting},
		{true, linkWaiting, linkWaiting, false, linkWaiting},
		{true, linkWaiting, linkOffline, false, linkOffline},
		{true, linkWaiting, linkReady, false, linkReady},
		{true, linkWaiting, linkReady, true, linkWaiting},
		{false, linkEnded, linkReady, false, linkEnded},
		{true, linkReady, linkMonth, false, linkMonth},
		{true, linkReady, linkMonth, true, linkReady},
		{true, linkReady, linkWaiting, false, linkWaiting},
		{true, linkBusy, linkWaiting, false, linkBusy},
		{true, linkOffline, linkReady, false, linkReady},
		{false, linkOffline, linkReady, false, linkOffline},
		{false, linkWaiting, linkBusy, true, linkBusy},
		{false, linkUnreachable, linkReady, false, linkReady},
		{false, linkConnecting, "unheard of", false, linkConnecting},
	} {
		b := &bridge{guest: test.guest, pace: normalPace, state: test.local, since: asked.Add(-time.Second)}
		if test.newer {
			b.since = asked.Add(time.Second)
		}
		if got := b.link(test.server, asked); got != test.want {
			t.Errorf("%+v: %s", test, got)
		}
	}
}

// udpFake echoes the friend's side of a UDP game and records what arrives.
func udpFake(t *testing.T, calls *atomic.Int32, delay time.Duration, got chan string) *fakeService {
	return newFake(t, func(c net.Conn, p packet) {
		calls.Add(1)
		time.Sleep(delay)
		frame(c, streamReply{OK: true})
		for {
			var h [3]byte
			if _, e := io.ReadFull(c, h[:]); e != nil {
				return
			}
			data := make([]byte, binary.BigEndian.Uint16(h[1:]))
			if _, e := io.ReadFull(c, data); e != nil {
				return
			}
			got <- string('0'+rune(h[0])) + string(data)
			c.Write(append(h[:], data...))
		}
	})
}
func udpGameClient(t *testing.T, b *bridge, port int) net.Conn {
	t.Helper()
	c, e := net.Dial("udp4", b.ports[port].sock.LocalAddr().String())
	if e != nil {
		t.Fatal(e)
	}
	t.Cleanup(func() { c.Close() })
	return c
}
func hear(t *testing.T, c net.Conn, want string) {
	t.Helper()
	c.SetReadDeadline(time.Now().Add(3 * time.Second))
	buf := make([]byte, 2000)
	if n, e := c.Read(buf); e != nil || string(buf[:n]) != want {
		t.Fatalf("heard %q, want %q: %v", buf[:n], want, e)
	}
}
func TestZomboidGuestCallsOnFirstPacket(t *testing.T) {
	var calls atomic.Int32
	got := make(chan string, 50)
	f := udpFake(t, &calls, 150*time.Millisecond, got)
	b := begin(t, f.login("t"), "Project Zomboid", "", quickPace)
	if len(b.ports) != 2 {
		t.Fatal("ports", len(b.ports))
	}
	stays(t, b, linkWaiting, 100*time.Millisecond)
	if calls.Load() != 0 {
		t.Fatal("dialled before the game sent anything")
	}
	first, second := udpGameClient(t, b, 0), udpGameClient(t, b, 1)
	io.WriteString(first, "a")
	eventually(t, "connecting", b.shows(linkConnecting))
	io.WriteString(first, "b")
	time.Sleep(20 * time.Millisecond)
	io.WriteString(second, "c")
	for _, want := range []string{"0a", "0b", "1c"} {
		select {
		case have := <-got:
			if have != want {
				t.Fatal(have, want)
			}
		case <-time.After(3 * time.Second):
			t.Fatal("lost packet", want)
		}
	}
	hear(t, first, "a")
	hear(t, first, "b")
	hear(t, second, "c")
	if calls.Load() != 1 || !b.shows(linkReady)() {
		t.Fatal("calls", calls.Load(), b.link("", time.Now()))
	}
}
func TestUDPGuestHangsUpWhenIdle(t *testing.T) {
	var calls atomic.Int32
	got := make(chan string, 50)
	f := udpFake(t, &calls, 0, got)
	p := quickPace
	p.idle = 300 * time.Millisecond
	b := begin(t, f.login("t"), "Palworld", "", p)
	game := udpGameClient(t, b, 0)
	for range 8 { // longer than the idle limit in all
		io.WriteString(game, "x")
		hear(t, game, "x")
		time.Sleep(60 * time.Millisecond)
	}
	if calls.Load() != 1 {
		t.Fatal("hung up on a running game", calls.Load())
	}
	eventually(t, "hang up", func() bool { return f.closed.Load() == 1 })
	eventually(t, "waiting", b.shows(linkWaiting))
	time.Sleep(200 * time.Millisecond)
	if calls.Load() != 1 {
		t.Fatal("redialled without a packet")
	}
	io.WriteString(game, "back")
	hear(t, game, "back")
	if calls.Load() != 2 {
		t.Fatal("calls", calls.Load())
	}
}
func TestUDPQueueIsBounded(t *testing.T) {
	hold := make(chan bool)
	f := newFake(t, func(c net.Conn, p packet) { <-hold })
	defer close(hold)
	b := begin(t, f.login("t"), "Palworld", "", quickPace)
	game := udpGameClient(t, b, 0)
	data := strings.Repeat("z", 1200)
	for n := range 2000 {
		io.WriteString(game, data)
		if n%50 == 0 {
			time.Sleep(time.Millisecond)
		}
	}
	time.Sleep(50 * time.Millisecond)
	if held := b.held.Load(); held == 0 || held > maxQueuedData+70000 || len(b.queue) > maxQueued {
		t.Fatal("holding", held, len(b.queue))
	}
}
func TestUDPGuestStopsWhenGameGivesUp(t *testing.T) {
	var calls atomic.Int32
	f := newFake(t, func(c net.Conn, p packet) { calls.Add(1); frame(c, streamReply{Reason: linkBusy}) })
	p := quickPace
	p.fresh = 200 * time.Millisecond
	b := begin(t, f.login("t"), "Palworld", "", p)
	io.WriteString(udpGameClient(t, b, 0), "hello?")
	eventually(t, "a second try", func() bool { return calls.Load() > 1 })
	time.Sleep(400 * time.Millisecond)
	n := calls.Load()
	time.Sleep(300 * time.Millisecond)
	if calls.Load() != n {
		t.Fatal("kept calling for a game that gave up")
	}
}
func TestUDPHostGameDown(t *testing.T) {
	f := newFake(t, func(c net.Conn, p packet) {
		frame(c, streamReply{OK: true})
		for {
			if _, e := c.Write([]byte{0, 0, 1, 'x'}); e != nil {
				return
			}
			time.Sleep(10 * time.Millisecond)
		}
	})
	gone, e := net.ListenPacket("udp4", "127.0.0.1:0")
	if e != nil {
		t.Fatal(e)
	}
	dest := gone.LocalAddr().String()
	gone.Close()
	b := begin(t, f.login("t"), "Palworld", dest, quickPace)
	eventually(t, "offline", b.shows(linkOffline))
}

// Stop a live game mid-burst. Exercise the read pump and send path together.
func TestUDPHostGameStopsMidBurst(t *testing.T) {
	for _, game := range []string{"Palworld", "Project Zomboid"} {
		t.Run(game, func(t *testing.T) {
			srv, e := net.ListenPacket("udp4", "127.0.0.1:0")
			if e != nil {
				t.Fatal(e)
			}
			defer srv.Close()
			f := newFake(t, func(c net.Conn, p packet) {
				frame(c, streamReply{OK: true})
				for {
					if _, e := c.Write([]byte{0, 0, 1, 'x'}); e != nil {
						return
					}
					time.Sleep(5 * time.Millisecond)
				}
			})
			b := begin(t, f.login("t"), game, srv.LocalAddr().String(), quickPace)
			srv.SetReadDeadline(time.Now().Add(3 * time.Second))
			var buf [16]byte
			n, _, e := srv.ReadFrom(buf[:])
			if e != nil || n != 1 || buf[0] != 'x' {
				t.Fatal("no game traffic", n, e)
			}
			if e = srv.Close(); e != nil {
				t.Fatal(e)
			}
			eventually(t, "offline after game stopped", b.shows(linkOffline))
		})
	}
}

// A burst can meet the closed port on the write, where pump never sees it.
func TestUDPHostNoticesFailedWrite(t *testing.T) {
	gone, e := net.ListenPacket("udp4", "127.0.0.1:0")
	if e != nil {
		t.Fatal(e)
	}
	dest := gone.LocalAddr().String()
	gone.Close()
	b := &bridge{pace: quickPace}
	if e := b.openPorts("Palworld", dest); e != nil {
		t.Fatal(e)
	}
	defer b.ports[0].sock.Close()
	// Winsock reports ICMP port unreachability on receive. The real closed
	// game is covered by TestUDPHostGameDown. Force a write failure here
	// without depending on the OS delivering that ICMP on send instead.
	if runtime.GOOS == "windows" {
		if err := b.ports[0].sock.Close(); err != nil {
			t.Fatal(err)
		}
	}
	friend, remote := net.Pipe()
	defer remote.Close()
	go func() {
		defer friend.Close()
		for range 20 {
			friend.Write([]byte{0, 0, 1, 'x'})
			time.Sleep(5 * time.Millisecond)
		}
	}()
	if !b.receive(remote, func() {}) {
		t.Fatal("a dead game went unnoticed")
	}
}

// A host without a place can still be joined, so its page must not say busy.
func TestBusyHostKeepsWaiting(t *testing.T) {
	b := &bridge{pace: normalPace}
	b.refused(linkBusy)
	if !b.shows(linkWaiting)() {
		t.Fatal(b.state)
	}
	if got := b.link(linkBusy, time.Now()); got != linkBusy {
		t.Fatal("the service said it is full", got)
	}
	b.refused(linkMonth)
	if !b.shows(linkMonth)() {
		t.Fatal(b.state)
	}
}

// Both people's screens, over the real service in this tree.
func TestScreenLinks(t *testing.T) {
	s, e := Start(t.TempDir(), "127.0.0.1:0", "")
	if e != nil {
		t.Fatal(e)
	}
	defer s.Close()
	p := people(t, s.Code)
	a, b := p[0], p[1]
	friends(t, a, b, "alex", "sam")
	ln, e := net.Listen("tcp4", "127.0.0.1:0")
	if e != nil {
		t.Fatal(e)
	}
	defer ln.Close()
	go func() {
		for {
			c, e := ln.Accept()
			if e != nil {
				return
			}
			go func() { defer c.Close(); io.Copy(c, c) }()
		}
	}()
	room := Room{Game: "Minecraft", Address: ln.Addr().String(), Session: secret()}
	poll := Request{Op: "poll"}
	invited := must(t, a, Request{Op: "invite", Target: "sam", Room: Room{Session: room.Session, Relay: true}}, room)
	id := invited.Invites[0].ID
	if len(invited.Links) != 0 || len(must(t, b, poll).Links) != 0 {
		t.Fatal("a link before the invite was accepted")
	}
	joined := must(t, b, Request{Op: "join", ID: id})
	if joined.Links[id] != linkWaiting || joined.Invites[0].Room.Address == "" {
		t.Fatal("guest", joined.Links)
	}
	shows := func(c *Client, state string, rooms ...Room) func() bool {
		return func() bool {
			v := must(t, c, poll, rooms...)
			for _, i := range v.Invites {
				if i.Link != "" {
					t.Fatal("the page would rebuild for", i.Link)
				}
			}
			return v.Links[id] == state
		}
	}
	eventually(t, "host waiting", shows(a, linkWaiting, room))
	game := join(t, b.streams[id])
	io.WriteString(game, "hi")
	expect(t, game, "hi")
	if !shows(b, linkReady)() || !shows(a, linkReady, room)() {
		t.Fatal("not ready while playing")
	}
	game.Close()
	eventually(t, "guest waiting", shows(b, linkWaiting))
	eventually(t, "host waiting again", shows(a, linkWaiting, room))
	must(t, a, Request{Op: "close", ID: id}, room)
	for _, c := range []*Client{a, b} {
		if v := must(t, c, poll, room); len(v.Links) != 0 || len(c.streams) != 0 {
			t.Fatal("state outlived the invite", v.Links)
		}
	}
}

// Pack setup compares whole invites. A changing link must not cancel it.
func TestLinkChangeKeepsPackSetup(t *testing.T) {
	var link atomic.Value
	link.Store(linkWaiting)
	i := Invite{ID: "invite", From: "alex", To: "sam", Recipient: "pc", Accepted: true, Room: Room{Game: "Minecraft", Version: "26.3", Session: "demo", Relay: true}}
	f := newFake(t, func(c net.Conn, p packet) {
		v := i
		v.Link = link.Load().(string)
		frame(c, View{Me: Person{Name: "sam"}, Invites: []Invite{v}})
	})
	c := signedIn(t, f.login("t"))
	s := must(t, c, Request{Op: "poll"})
	if s.Links[i.ID] != linkWaiting {
		t.Fatal(s.Links)
	}
	c.pack = &localPack{invite: s.Invites[0], cancel: func() {}, status: PackProgress{ID: i.ID, State: "checking"}}
	link.Store(linkOffline)
	if s = must(t, c, Request{Op: "poll"}); s.Links[i.ID] != linkOffline || s.PackJob == nil {
		t.Fatal("pack setup was dropped", s.Links)
	}
}
