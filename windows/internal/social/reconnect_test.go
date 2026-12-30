package social

import (
	"io"
	"net"
	"sync/atomic"
	"testing"
	"time"
)

// The connection is interrupted before and partway through admission.
// The waiting Minecraft client should need only one local connection.
func TestGuestRetriesInterruptedAdmission(t *testing.T) {
	var calls atomic.Int32
	f := newFake(t, func(c net.Conn, p packet) {
		switch calls.Add(1) {
		case 1:
			return
		case 2:
			c.Write([]byte{0, 0})
			return
		}
		frame(c, streamReply{OK: true})
		io.Copy(c, c)
	})
	b := begin(t, f.login("guest"), "Minecraft", "", quickPace)
	game := join(t, b)
	io.WriteString(game, "join")
	expect(t, game, "join")
	if calls.Load() != 3 || !b.shows(linkReady)() {
		t.Fatal("did not recover", calls.Load(), b.link("", time.Now()))
	}
}

func TestGuestCallDoesNotRetryRefusals(t *testing.T) {
	for _, reply := range []any{false, streamReply{Reason: linkBusy}, streamReply{Reason: linkMonth}, streamReply{Reason: linkEnded}} {
		var calls atomic.Int32
		f := newFake(t, func(c net.Conn, p packet) {
			calls.Add(1)
			frame(c, reply)
		})
		if c, _, state := f.login("host").joinStream(t.Context(), "mc-guest"); c != nil || state == "" || calls.Load() != 1 {
			t.Fatal("unexpected retry", reply, c, state, calls.Load())
		}
	}
}

func TestGuestCallHandshakeRetriesAreBounded(t *testing.T) {
	var calls atomic.Int32
	f := newFake(t, func(c net.Conn, p packet) {
		calls.Add(1)
		c.Write([]byte{0, 0})
	})
	if c, _, state := f.login("host").joinStream(t.Context(), "mc-guest"); c != nil || state != linkUnreachable || calls.Load() != 3 {
		t.Fatal("guest call", c, state, calls.Load())
	}
}

func TestBridgeStopsOnRevocationWithoutPoll(t *testing.T) {
	for _, game := range []string{"Minecraft", "Palworld"} {
		t.Run(game, func(t *testing.T) {
			var calls atomic.Int32
			f := newFake(t, func(c net.Conn, p packet) {
				calls.Add(1)
				frame(c, streamReply{Reason: linkDenied})
			})
			host := begin(t, f.login("host"), game, "127.0.0.1:12345", quickPace)
			guest := begin(t, f.login("guest"), game, "", quickPace)
			if guest.listener != nil {
				join(t, guest)
			} else {
				io.WriteString(udpGameClient(t, guest, 0), "join")
			}
			for _, b := range []*bridge{host, guest} {
				eventually(t, "revocation", b.shows(linkEnded))
				done := make(chan struct{})
				go func() { b.wg.Wait(); close(done) }()
				select {
				case <-done:
				case <-time.After(time.Second):
					t.Fatal("bridge kept running after revocation")
				}
			}
			if calls.Load() != 2 {
				t.Fatal("redialled after revocation", calls.Load())
			}
		})
	}
}

func TestSilentGuestListenerExpiresWithoutPoll(t *testing.T) {
	c := &Client{}
	defer c.Close()
	i := Invite{ID: "guest", Recipient: "sam", Accepted: true, Room: Room{Game: "Minecraft", Relay: true}, Until: time.Now().Unix() + 2}
	s := &Screen{View: View{Invites: []Invite{i}}}
	c.syncBridges(login{}, s, time.Now())
	b := c.streams[i.ID]
	if b == nil || b.listener == nil {
		t.Fatal("missing local listener")
	}
	done := make(chan struct{})
	go func() { b.wg.Wait(); close(done) }()
	select {
	case <-done:
	case <-time.After(3 * time.Second):
		t.Fatal("idle listener outlived invitation during an outage")
	}
	c.syncBridges(login{}, s, time.Now())
	if c.streams[i.ID] != nil || s.Links[i.ID] != linkEnded {
		t.Fatal("expired invitation restarted")
	}
}

func TestUDPReconnectSkipsStalePackets(t *testing.T) {
	var calls atomic.Int32
	got := make(chan string, 4)
	f := udpFake(t, &calls, 300*time.Millisecond, got)
	p := quickPace
	p.fresh = 100 * time.Millisecond
	b := begin(t, f.login("guest"), "Palworld", "", p)
	game := udpGameClient(t, b, 0)
	io.WriteString(game, "old")
	eventually(t, "opening", func() bool { return calls.Load() == 1 })
	io.WriteString(game, "also old")
	eventually(t, "admission", b.shows(linkWaiting))
	io.WriteString(game, "fresh")
	hear(t, game, "fresh")
}

// Interrupt a working game, restart the actual pinned service, then rejoin
// with the same accepted invitation and the same local address.
func TestRelayRecoveryAcrossServiceOutage(t *testing.T) {
	root := t.TempDir()
	s, err := Start(root, "127.0.0.1:0", "")
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	players := people(t, s.Code)
	host, guest := players[0], players[1]
	friends(t, host, guest, "alex", "sam")
	server, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer server.Close()
	go func() {
		for {
			conn, err := server.Accept()
			if err != nil {
				return
			}
			go func() { defer conn.Close(); io.Copy(conn, conn) }()
		}
	}()
	room := Room{Game: "Minecraft", Address: server.Addr().String(), Session: secret(), Relay: true}
	id := must(t, host, Request{Op: "invite", Target: "sam", Room: room}, room).Invites[0].ID
	joined := must(t, guest, Request{Op: "join", ID: id})
	addr := joined.Invites[0].Room.Address
	poll := Request{Op: "poll"}
	must(t, host, poll, room)
	game := join(t, guest.streams[id])
	io.WriteString(game, "before")
	expect(t, game, "before")
	bind := s.listener.Addr().String()
	s.Close()
	expectClosed(t, game)
	if _, err := guest.Handle(poll, nil); err == nil {
		t.Fatal("expected an offline poll")
	}
	eventually(t, "host notices outage", host.streams[id].shows(linkUnreachable))
	s, err = Start(root, bind, "")
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	if v := must(t, guest, poll); v.Links[id] != linkOffline || v.Invites[0].Room.Address != addr {
		t.Fatal("lost address or stale connection before host confirmation", v.Links)
	}
	must(t, host, poll, room)
	game = join(t, guest.streams[id])
	io.WriteString(game, "after")
	expect(t, game, "after")
	if v := must(t, guest, poll); v.Links[id] != linkReady || v.Invites[0].Room.Address != addr {
		t.Fatal("rejoin did not restore the invitation", v.Links)
	}
	must(t, guest, Request{Op: "close", ID: id})
	eventually(t, "host stops retrying", host.streams[id].shows(linkEnded))
}
