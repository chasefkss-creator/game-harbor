package main

import (
	"crypto/rand"
	"gameharbor/windows/internal/social"
	"io"
	"net"
	"testing"
	"time"
)

func TestInvitationAfterHostClosesTab(t *testing.T) {
	hub, e := social.Start(t.TempDir(), "127.0.0.1:0", "")
	if e != nil {
		t.Fatal(e)
	}
	defer hub.Close()
	ln, e := net.Listen("tcp4", "127.0.0.1:0")
	if e != nil {
		t.Fatal(e)
	}
	defer ln.Close()
	go func() {
		c, e := ln.Accept()
		if e == nil {
			defer c.Close()
			io.Copy(c, c)
		}
	}()
	game := social.Room{Game: "Minecraft", Version: "1.20.1", Address: ln.Addr().String(), Session: rand.Text()}
	host := &companion{latest: report{IP: "127.0.0.1", Rooms: []world{{Room: game}}}, seen: time.Now()}
	host.client.Home = t.TempDir()
	defer host.close()
	guest := &social.Client{Home: t.TempDir()}
	defer guest.Close()
	call := func(q social.Request, hosting bool) social.Screen {
		t.Helper()
		var v social.Screen
		var err error
		if hosting {
			v, err = host.account(q)
		} else {
			v, err = guest.Handle(q, nil)
		}
		if err != nil {
			t.Fatal(q.Op, err)
		}
		return v
	}
	call(social.Request{Op: "register", Name: "alex", Key: hub.Code}, true)
	call(social.Request{Op: "register", Name: "sam", Key: hub.Code}, false)
	call(social.Request{Op: "request", Target: "sam"}, true)
	call(social.Request{Op: "accept", Target: "alex"}, false)
	id := call(social.Request{Op: "invite", Target: "sam", Room: social.Room{Session: game.Session, Relay: true}}, true).Invites[0].ID
	// While offline, preserve active session IDs but offer no stale destinations.
	live := host.latest
	paused := game
	paused.Address = ""
	host.latest = report{Rooms: []world{{Room: paused, Restricted: true}}}
	snapshot := call(social.Request{Op: "poll"}, true)
	if len(snapshot.Rooms) != 0 || len(snapshot.Invites) != 1 || snapshot.Invites[0].ID != id {
		t.Fatal("lost invite while paused")
	}
	if _, err := host.account(social.Request{Op: "invite", Room: game}); err == nil {
		t.Fatal("paused invite allowed")
	}
	host.latest = live
	// No further host browser requests.
	stop := make(chan struct{})
	defer close(stop)
	go host.refreshHost(40*time.Millisecond, stop)
	addr := call(social.Request{Op: "join", ID: id}, false).Invites[0].Room.Address
	socket, e := net.DialTimeout("tcp", addr, 2*time.Second)
	if e != nil {
		t.Fatal(e)
	}
	defer socket.Close()
	socket.SetDeadline(time.Now().Add(5 * time.Second))
	if _, e = io.WriteString(socket, "joined"); e != nil {
		t.Fatal(e)
	}
	b := make([]byte, 6)
	if _, e = io.ReadFull(socket, b); e != nil || string(b) != "joined" {
		t.Fatal("relay failed after tab closed", e)
	}
	host.reportMu.Lock()
	host.latest = report{}
	host.reportMu.Unlock()
	deadline := time.Now().Add(3 * time.Second)
	for len(call(social.Request{Op: "poll"}, false).Invites) > 0 {
		if time.Now().After(deadline) {
			t.Fatal("invite stayed open after server stopped")
		}
		time.Sleep(60 * time.Millisecond)
	}
}
