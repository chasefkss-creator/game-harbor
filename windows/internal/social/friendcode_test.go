package social

import (
	"strings"
	"testing"
	"time"
)

func TestNewFriendCode(t *testing.T) {
	root := t.TempDir()
	srv, e := Start(root, "127.0.0.1:0", "")
	if e != nil {
		t.Fatal(e)
	}
	defer srv.Close()
	var group []*Client
	fresh := func() *Client { c := &Client{Home: t.TempDir()}; group = append(group, c); return c }
	defer func() {
		for _, c := range group {
			c.Close()
		}
	}()
	a, b, c := fresh(), fresh(), fresh()
	x := must(t, a, Request{Op: "register", Name: "host", Key: srv.Code})
	if !x.LocalOnly || !x.CanShare || !x.FriendCodes {
		t.Fatal("host state")
	}
	get := func() string {
		x := must(t, a, Request{Op: "friendCode"})
		if !x.PendingCode || !strings.Contains(x.FriendPass, "/friend-") || x.FriendPass == srv.Code {
			t.Fatal("bad one-use code")
		}
		return x.FriendPass
	}
	enroll := func(code string) Request {
		return Request{Op: "register", Name: "guest", Minecraft: "Player_2", Key: code}
	}
	code := get()
	must(t, a, Request{Op: "revokeFriendCode"})
	fail(t, b, enroll(code))
	old, code := get(), get()
	fail(t, b, enroll(old))
	wrong := enroll(code)
	wrong.Minecraft = "a;bad"
	fail(t, b, wrong)
	x = must(t, b, enroll(code))
	if x.CanShare || x.Me.Minecraft != "Player_2" || len(x.Friends) != 1 || x.Friends[0].Name != "host" || len(x.Invites) > 0 {
		t.Fatal("guest state")
	}
	replay := enroll(code)
	replay.Name = "third"
	fail(t, c, replay)
	fail(t, b, Request{Op: "friendCode"})
	fail(t, b, Request{Op: "friendCode", Key: code})
	if y := must(t, a, Request{Op: "poll"}); y.PendingCode || len(y.Friends) != 1 || y.Friends[0].Minecraft != "Player_2" {
		t.Fatal("host not ready")
	}
	room := Room{Game: "Minecraft", Session: "pending", Address: "127.0.0.1:25565", Relay: true}
	invite := must(t, a, Request{Op: "invite", Target: "guest", Minecraft: "Player_2", Room: room}, room)
	fail(t, a, Request{Op: "selectOnline"})
	must(t, a, Request{Op: "close", ID: invite.Invites[0].ID}, room)
	code = get()
	srv.hub.mu.Lock()
	srv.hub.db.Users["host"].FriendUntil = time.Now().Unix() - 1
	srv.hub.mu.Unlock()
	replay.Key = code
	fail(t, c, replay)
	code = get()
	if e = srv.rotate(root); e != nil {
		t.Fatal(e)
	}
	replay.Key = code
	fail(t, c, replay)
	fail(t, a, Request{Op: "friendCode"})
	if v := must(t, a, Request{Op: "friendCode", Key: srv.Code}); v.FriendPass == "" {
		t.Fatal("reauth")
	}
	if v := must(t, a, Request{Op: "selectOnline"}); !v.Alternate || v.Me.Name != "" {
		t.Fatal("account isolation")
	}
	fail(t, a, enroll(code))
	if v := must(t, a, Request{Op: "selectHome"}); v.Me.Name != "host" || v.Alternate {
		t.Fatal("home account lost")
	}
	if homeCode("8.8.8.8:18879") || !homeCode("192.168.0.1:18879") || !homeCode("100.64.1.2:18879") {
		t.Fatal("address scope")
	}
}
