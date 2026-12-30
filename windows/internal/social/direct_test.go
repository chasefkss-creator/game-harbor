package social

import (
	"context"
	"gameharbor/windows/internal/launcher"
	"strings"
	"testing"
	"time"
)

func TestDirectApproval(t *testing.T) {
	old := launcher.DirectPlay
	defer func() { launcher.DirectPlay = old }()
	launcher.DirectPlay = "test"
	if !launcher.Enabled() {
		t.Skip("desktop only")
	}
	for _, mode := range []string{"approved", "wrong-key", "removed", "address", "session", "companion", "cancelled", "disabled"} {
		t.Run(mode, func(t *testing.T) {
			i := Invite{ID: "invite", Recipient: "local", To: "guest", Accepted: true, Room: Room{Game: "Minecraft", Session: "first", Address: "192.168.1.2:25565"}}
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			j := &directJob{cancel: cancel, invite: i, dest: i.Room.Address, granted: make(chan struct{}), status: DirectStatus{State: "ready", Approval: "local"}}
			c := Client{direct: j}
			s := Screen{View: View{Me: Person{Name: "guest"}, Invites: []Invite{i}}}
			q := Request{Op: "confirmDirect", Key: "local"}
			switch mode {
			case "wrong-key":
				q.Key = "other"
			case "removed":
				s.Invites = nil
			case "address":
				s.Invites[0].Room.Address = "192.168.1.3:25565"
			case "session":
				s.Invites[0].Room.Session = "second"
			case "companion":
				c.Companion = true
			case "cancelled":
				j.stop()
			case "disabled":
				launcher.DirectPlay = ""
			}
			err := c.directAction(q, &s)
			if (err == nil) != (mode == "approved") {
				t.Fatal(err)
			}
			select {
			case <-j.granted:
				if mode != "approved" || c.directAction(q, &s) == nil {
					t.Fatal("reused or invalid grant")
				}
			default:
				if mode == "approved" {
					t.Fatal("missing grant")
				}
			}
			if (mode == "session" || mode == "removed" || mode == "address" || mode == "cancelled") && ctx.Err() == nil {
				t.Fatal("stale launch remains active")
			}
		})
	}
}

func TestDirectReconnecting(t *testing.T) {
	j := directJob{invite: Invite{ID: "id", To: "sam", Recipient: "device", Accepted: true, Room: Room{Game: "Minecraft", Address: "192.168.1.2:25565", Session: "initial"}}}
	s := Screen{View: View{Me: Person{Name: "sam"}, Invites: []Invite{j.invite}}}
	s.Invites[0].Room.Address = ""
	if !j.reconnecting(&s) {
		t.Fatal("paused invite")
	}
	c := Client{}
	if _, _, err := c.localGame(&s, "id"); err == nil {
		t.Fatal("accepted unconfirmed destination")
	}
	s.Invites[0].Room.Session = "changed"
	if j.reconnecting(&s) {
		t.Fatal("kept altered session")
	}
	s.Invites = nil
	if j.reconnecting(&s) {
		t.Fatal("kept revoked session")
	}
}

func TestPackCancelStopsDirect(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	i := Invite{ID: "chosen", To: "guest", Recipient: "device", Accepted: true, Room: Room{Game: "Minecraft", Address: "192.168.1.2:25565", Session: PackSession("a", "26.3", foCode)}}
	c := Client{direct: &directJob{cancel: cancel, invite: i, status: DirectStatus{State: "preparing"}}, pack: &localPack{invite: i, cancel: func() {}, status: PackProgress{State: "review"}}}
	s := Screen{View: View{Me: Person{Name: "guest"}, Invites: []Invite{i}}}
	if err := c.syncPack(Request{Op: "cancelPack", ID: i.ID}, &s, time.Now()); err != nil {
		t.Fatal(err)
	}
	if ctx.Err() == nil || c.pack != nil {
		t.Fatal("cancel left direct download running")
	}
}

func TestDirectLocalStatusAndCancellation(t *testing.T) {
	old := launcher.DirectPlay
	defer func() { launcher.DirectPlay = old }()
	launcher.DirectPlay = "test"
	if !launcher.Enabled() {
		t.Skip("desktop only")
	}
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	j := &directJob{status: DirectStatus{State: "ready", Approval: "fixture"}, cancel: cancel}
	c := Client{direct: j}
	status := func() string {
		s, err := c.Handle(Request{Op: "statusDirect"}, nil)
		if err != nil || s.Direct == nil {
			t.Fatal(err)
		}
		return s.Direct.Approval
	}
	if status() != "fixture" {
		t.Fatal("missing solo approval")
	}
	j.owner = "private"
	if status() != "" {
		t.Fatal("session-bound approval returned offline")
	}
	j.invite.ID = "chosen"
	for _, op := range []string{"installPack", "play", "reviewPack"} {
		if _, e := c.Handle(Request{Op: op, ID: "chosen"}, nil); e == nil || !strings.Contains(e.Error(), "cancel this Game Harbor launch") {
			t.Fatal(op, e)
		}
	}
	_, _ = c.Handle(Request{Op: "cancelDirect", ID: "stale"}, nil)
	if ctx.Err() != nil {
		t.Fatal("stale cancellation stopped another invite")
	}
	_, _ = c.Handle(Request{Op: "cancelDirect", ID: "chosen"}, nil)
	if ctx.Err() == nil {
		t.Fatal("cancellation needed community")
	}
}
