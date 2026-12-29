package main

import (
	"gameharbor/windows/internal/minecraft"
	"testing"
	"time"
)

func TestNightGuest(t *testing.T) {
	a := &app{home: t.TempDir(), host: minecraft.New()}
	a.night.loaded = true
	a.night.Plans = []nightPlan{{ID: "event", World: "test", Guests: []nightGuest{{Name: "Guest", Invite: nightHash("one"), Until: time.Now().Add(time.Hour).Unix()}}}}
	accept := nightInput{Op: "accept", Token: "one"}
	v, e := a.guest(accept)
	if e != nil {
		t.Fatal(e)
	}
	if _, e = a.guest(accept); e == nil {
		t.Fatal("invite replay")
	}
	q := nightInput{Token: v.(map[string]string)["token"], Op: "start"}
	if _, e = a.guest(q); e == nil {
		t.Fatal("untrusted start")
	}
	q.Op = "reply"
	q.Text = "Going"
	if _, e = a.guest(q); e != nil {
		t.Fatal(e)
	}
	b := &app{home: a.home, host: minecraft.New()}
	if e = b.readNights(); e != nil || b.night.Plans[0].Guests[0].Reply != "Going" {
		t.Fatal("lost response", e)
	}
	if _, e = b.nights("revoke", `{"ID":"event","Name":"Guest"}`); e != nil {
		t.Fatal(e)
	}
	if _, e = b.guest(q); e == nil {
		t.Fatal("revoked guest")
	}
}
func TestMissedSession(t *testing.T) {
	a := &app{home: t.TempDir(), host: minecraft.New()}
	p := nightPlan{ID: "event", When: time.Now().Unix() - 1200, Status: "Ready"}
	a.night.Plans = []nightPlan{p}
	a.tickNight(time.Now())
	if a.night.Plans[0].Status != "Ready" {
		t.Fatal("sharing disabled")
	}
}

func TestFailedPlanSavePreservesPreviousPlans(t *testing.T) {
	a := &app{home: t.TempDir(), host: minecraft.New()}
	if err := a.readNights(); err != nil {
		t.Fatal(err)
	}
	a.night.Plans = []nightPlan{{ID: "saved"}}
	if err := a.saveNights(); err != nil {
		t.Fatal(err)
	}
	// Force a real write failure without damaging the last good plans.
	home := a.home
	a.home = a.nightFile() // an ordinary file cannot be a directory
	a.night.Plans[0].ID = "new"
	if err := a.saveNights(); err == nil || a.night.loaded {
		t.Fatal("write failure was ignored")
	}
	a.home = home
	if err := a.saveNights(); err == nil {
		t.Fatal("stored empty state after write failure")
	}
	if err := a.readNights(); err != nil || len(a.night.Plans) != 1 || a.night.Plans[0].ID != "saved" {
		t.Fatal("previous plans were lost", err)
	}
}
