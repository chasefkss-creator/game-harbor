package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"gameharbor/windows/internal/social"
)

func TestCompanion(t *testing.T) {
	svc, err := social.Start(t.TempDir(), "127.0.0.1:0", "")
	if err != nil {
		t.Fatal(err)
	}
	defer svc.Close()
	desktop := &social.Client{Home: t.TempDir()}
	defer desktop.Close()
	host := func(q social.Request, rooms ...social.Room) social.Screen {
		t.Helper()
		s, e := desktop.Handle(q, rooms)
		if e != nil {
			t.Fatal(q.Op, e)
		}
		return s
	}
	home := t.TempDir()
	var device companion
	defer device.close()
	send := func(in input, reject bool) social.Screen {
		t.Helper()
		data, e := json.Marshal(in)
		if e != nil {
			t.Fatal(e)
		}
		var reply struct {
			Result *social.Screen
			Error  string
		}
		if json.Unmarshal(device.exchange(home, data), &reply) != nil {
			t.Fatal("invalid response")
		}
		if reject {
			if reply.Error == "" || reply.Result != nil {
				t.Fatal("expected rejection", in.Op)
			}
			return social.Screen{}
		}
		if reply.Error != "" || reply.Result == nil {
			t.Fatal(in.Op, reply.Error)
		}
		s := reply.Result
		if s.Token != "" || s.Hosted || s.Code != "" || len(s.Rooms) != 0 {
			t.Fatal("private state returned to UI")
		}
		return *s
	}
	run := func(in input) social.Screen { t.Helper(); return send(in, false) }
	poll := input{Op: "poll"}
	if run(poll).Me.Name != "" {
		t.Fatal("unexpected signed-in state")
	}
	host(social.Request{Op: "register", Key: svc.Code, Name: "host_user"})
	s := run(input{Op: "register", Key: svc.Code, Name: "phone_user"})
	if s.Secret == "" || s.Me.Name != "phone_user" || len(s.Devices) != 1 || s.Devices[0].Label != "Game Harbor Android (this device)" {
		t.Fatal("registration")
	}
	file := filepath.Join(home, "community-login.json")
	if fi, e := os.Stat(file); e != nil || !fi.Mode().IsRegular() || (runtime.GOOS != "windows" && fi.Mode().Perm() != 0600) {
		t.Fatal("private credentials mode")
	}
	run(input{Op: "profile", Minecraft: "PhoneUser", Avatar: "🌊", Visible: true})
	device.close()
	if run(poll).Me.Minecraft != "PhoneUser" {
		t.Fatal("saved login or profile lost")
	}
	run(input{Op: "request", Target: "host_user"})
	host(social.Request{Op: "accept", Target: "phone_user"})
	if len(run(poll).Friends) != 1 {
		t.Fatal("friend not shown")
	}
	chat := run(input{Op: "chat", Target: "host_user"}).Current
	run(input{Op: "say", ID: chat, Text: "Hello 🌊"})
	seen := host(social.Request{Op: "poll"})
	if seen.Unread != 1 || seen.Threads[0].Messages[0].Text != "Hello 🌊" {
		t.Fatal("chat")
	}
	room := social.Room{Game: "Minecraft", Session: "test-world", Version: "26.3", Address: "127.0.0.1:25565"}
	invite := social.Request{Op: "invite", Target: "phone_user", Minecraft: "PhoneUser", Room: social.Room{Session: room.Session}}
	id := host(invite, room).Invites[0].ID
	if run(poll).Invites[0].Room.Address != "" {
		t.Fatal("unaccepted address disclosed")
	}
	direct := run(input{Op: "join", ID: id}).Invites[0]
	if !direct.Accepted || direct.Room.Address != room.Address || direct.Room.Session != "" || direct.Recipient != "" {
		t.Fatal("direct invitation")
	}
	run(input{Op: "close", ID: id})
	invite.Room.Relay = true
	id = host(invite, room).Invites[0].ID
	send(input{Op: "join", ID: id}, true)
	if run(poll).Invites[0].Accepted {
		t.Fatal("relay claimed on companion")
	}
	run(input{Op: "close", ID: id})
	code := run(input{Op: "device"}).Secret
	linked := &social.Client{Home: t.TempDir()}
	defer linked.Close()
	if v, e := linked.Handle(social.Request{Op: "link", Key: code}, nil); e != nil || v.Me.Name != "phone_user" {
		t.Fatal("link")
	}
	next, e := linked.Handle(social.Request{Op: "device"}, nil)
	if e != nil {
		t.Fatal(e)
	}
	run(input{Op: "logout"})
	if run(poll).Me.Name != "" {
		t.Fatal("logout")
	}
	if run(input{Op: "link", Key: next.Secret}).Me.Name != "phone_user" {
		t.Fatal("phone link")
	}
	backup := run(input{Op: "backup"}).Secret
	run(input{Op: "forget"})
	if _, e := os.Lstat(file); !os.IsNotExist(e) {
		t.Fatal("login not cleared")
	}
	if run(input{Op: "recover", Key: backup}).Secret == "" {
		t.Fatal("recovery")
	}
	if _, e := linked.Handle(social.Request{Op: "poll"}, nil); e == nil {
		t.Fatal("prior device still active")
	}
}

func TestCompanionBoundary(t *testing.T) {
	var c companion
	defer c.close()
	home := t.TempDir()
	deny := func(path, data string) {
		t.Helper()
		var r struct{ Error string }
		if json.Unmarshal(c.exchange(path, []byte(data)), &r) != nil || r.Error == "" || strings.Contains(r.Error, home) {
			t.Fatal("bad request not handled safely")
		}
	}
	for _, op := range []string{"host", "rotate", "code", "play", "matches", "stream", "heartbeat", "invite", "upload", "unknown"} {
		deny(home, `{"Op":"`+op+`"}`)
	}
	for _, raw := range []string{`{"Op":"poll","Device":"fake"}`, `{"Op":"poll","Room":{}}`, `{"Op":"poll","Active":[]}`, `{"Op":"poll"}{}`, strings.Repeat(" ", maxRequest+1), string([]byte{255})} {
		deny(home, raw)
	}
	const poll = `{"Op":"poll"}`
	deny(".", poll)
	deny(t.TempDir(), poll)
	if items, e := os.ReadDir(home); e != nil || len(items) > 0 {
		t.Fatal("unsupported operation changed storage")
	}
	if e := os.Symlink(filepath.Join(home, "other"), filepath.Join(home, "community-login.json")); e != nil {
		t.Skip("symlink unavailable")
	}
	deny(home, poll)
}
