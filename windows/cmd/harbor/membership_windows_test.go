package main

import (
	"gameharbor/windows/internal/minecraft"
	"strings"
	"testing"
	"time"
)

func TestLinkedWorldAccess(t *testing.T) {
	a := &app{home: t.TempDir(), host: minecraft.New()}
	a.night.loaded = true
	for _, id := range []string{"one", "two", "other"} {
		name := "Alex"
		if id == "other" {
			name = "Sam"
		}
		a.night.Plans = append(a.night.Plans, nightPlan{ID: id, Title: id, Guests: []nightGuest{{Name: name, Invite: nightHash(id), Until: time.Now().Add(time.Hour).Unix()}}})
	}
	do := func(q nightInput) map[string]any {
		v, e := a.guest(q)
		if e != nil {
			t.Fatal(q.Op, e)
		}
		return v.(map[string]any)
	}
	first, err := a.guest(nightInput{Op: "accept", Token: "one"})
	if err != nil {
		t.Fatal(err)
	}
	saved, err := a.guest(nightInput{Op: "save", Token: first.(map[string]string)["token"]})
	if err != nil {
		t.Fatal(err)
	}
	key := saved.(map[string]string)["token"]
	if _, e := a.guest(nightInput{Op: "accept", Token: "other", Ticket: key}); e == nil {
		t.Fatal("accepted a different player")
	}
	second, e := a.guest(nightInput{Op: "accept", Token: "two", Ticket: key})
	if e != nil {
		t.Fatal(e)
	}
	both := second.(map[string]string)["token"]
	if _, e := a.guest(nightInput{Op: "get", Token: key}); e == nil {
		t.Fatal("old token remained valid")
	}
	if _, e := a.guest(nightInput{Op: "get", ID: "other", Token: both}); e == nil {
		t.Fatal("wrong plan")
	}
	if _, e := a.guest(nightInput{Op: "preference", ID: "two", Token: both, Text: "Base", Accept: true}); e != nil {
		t.Fatal(e)
	}
	a.night = nightManager{}
	if err := a.readNights(); err != nil {
		t.Fatal(err)
	}
	worlds := do(nightInput{Op: "get", ID: "one", Token: both})["plans"].([]map[string]any)
	if len(worlds) != 2 || worlds[1]["label"] != "Base" || worlds[1]["favorite"] != true {
		t.Fatal(worlds)
	}
	if _, err := a.nights("revoke", `{"ID":"one","Name":"Alex"}`); err != nil {
		t.Fatal(err)
	}
	if _, e := a.guest(nightInput{Op: "get", ID: "one", Token: both}); e == nil {
		t.Fatal("revoked world visible")
	}
	if _, e := a.guest(nightInput{Op: "get", ID: "two", Token: both}); e != nil {
		t.Fatal(e)
	}
}

func TestLinkedProfileTransferAndUnlink(t *testing.T) {
	a := &app{home: t.TempDir(), host: minecraft.New()}
	a.night.loaded = true
	p := &nightProfile{ID: "one", DiscordID: "linked", Discord: "fish"}
	now := time.Now()
	for _, plan := range []string{"older", "active", "pending"} {
		g := nightGuest{Profile: p, Name: "Alex", Session: nightHash("browser"), Until: now.Add(time.Hour).Unix(), Trusted: true}
		if plan == "older" {
			g.Until = now.Add(-time.Hour).Unix()
		}
		if plan == "pending" {
			g.Invite = nightHash("new")
			g.Session = ""
			g.Trusted = false
		}
		a.night.Plans = append(a.night.Plans, nightPlan{ID: plan, Guests: []nightGuest{g}})
	}
	restart := func() {
		if err := a.saveNights(); err != nil {
			t.Fatal(err)
		}
		a.night = nightManager{}
		if err := a.readNights(); err != nil {
			t.Fatal(err)
		}
		a.night.url = "http://127.0.0.1:18880"
		a.night.discord = &fakeDiscord{}
	}
	restart()
	move := handoff(t, a, "browser", "move")
	moved := guestCall(t, a, move)["token"].(string)
	refuse(t, a, nightInput{Op: "get", ID: "older", Token: moved})
	guestCall(t, a, nightInput{Op: "get", ID: "active", Token: moved})
	conn := handoff(t, a, moved, "connect")
	portal := portalCall(t, a, "", "", map[string]string{"action": "bridge", "token": conn.Ticket, "code": conn.Code})
	data := portalCall(t, a, *portal.Session, "", map[string]string{"action": "home"}).Data
	_, ticket, _ := strings.Cut(data["url"].(string), "=")
	recovered := guestCall(t, a, nightInput{Op: "bridge", Ticket: ticket, Code: data["code"].(string)})["token"].(string)
	if guestCall(t, a, nightInput{Op: "get", ID: "older", Token: recovered})["trusted"] != false {
		t.Fatal("expired trust restored")
	}
	if guestCall(t, a, nightInput{Op: "get", ID: "active", Token: recovered})["trusted"] != true {
		t.Fatal("current trust lost")
	}
	refuse(t, a, nightInput{Op: "get", ID: "pending", Token: recovered})
	if a.night.Plans[2].Guests[0].Invite != nightHash("new") {
		t.Fatal("pending invite consumed")
	}
	guestCall(t, a, nightInput{Op: "unlink", ID: "active", Token: recovered})
	restart()
	if a.profileByDiscord("linked") != nil {
		t.Fatal("unlinked Discord was restored")
	}
}

func TestReplaceGuestAcrossPlans(t *testing.T) {
	a := &app{home: t.TempDir(), host: minecraft.New()}
	a.night.loaded = true
	for _, id := range []string{"a", "b", "c"} {
		a.night.Plans = append(a.night.Plans, nightPlan{ID: id, Guests: []nightGuest{{Name: "Sam", Invite: nightHash(id), Until: time.Now().Add(time.Hour).Unix()}}})
	}
	old := guestCall(t, a, nightInput{Op: "accept", Token: "a"})["token"].(string)
	refuse(t, a, nightInput{Op: "accept", Token: "invalid", Previous: old})
	guestCall(t, a, nightInput{Op: "get", Token: old})
	next := guestCall(t, a, nightInput{Op: "accept", Token: "b", Previous: old, ID: "gone"})["token"].(string)
	refuse(t, a, nightInput{Op: "get", Token: old})
	saved := saveGuest(t, a, next)
	refuse(t, a, nightInput{Op: "accept", Token: "c", Previous: saved})
	guestCall(t, a, nightInput{Op: "accept", Token: "c", Ticket: saved})
}
