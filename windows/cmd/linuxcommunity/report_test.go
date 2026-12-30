package main

import (
	"strings"
	"testing"
	"time"

	"gameharbor/windows/internal/social"
)

func TestDelayedReportKeepsWorlds(t *testing.T) {
	c := &companion{client: social.Client{Home: t.TempDir()}}
	c.latest = report{Rooms: []world{{Room: social.Room{Game: "Minecraft", Session: "room"}}}}
	c.seen = time.Now().Add(-time.Minute)
	if len(c.current().Rooms) != 1 {
		t.Fatal("a busy host closed a running world")
	}
	_, err := c.account(social.Request{Op: "invite", Room: social.Room{Session: "room"}})
	if err == nil || !strings.Contains(err.Error(), "busy") {
		t.Fatal("invited to a world that may have stopped", err)
	}
	c.seen = time.Now().Add(-10 * time.Minute)
	if len(c.current().Rooms) != 0 {
		t.Fatal("kept a report forever")
	}
}

func TestWorkshopHandoffUsesLocalReport(t *testing.T) {
	c := &companion{client: social.Client{Home: t.TempDir()}}
	defer c.close()
	c.follow(strings.NewReader(`{"WorkshopPort":49152}`))
	screen, err := c.account(social.Request{Op: "poll"})
	if err != nil || screen.WorkshopPort != 49152 {
		t.Fatal("missing owner workshop", screen.WorkshopPort, err)
	}
	c.seen = time.Now().Add(-10 * time.Minute)
	if screen, err := c.account(social.Request{Op: "poll"}); err != nil || screen.WorkshopPort != 0 {
		t.Fatal("stale workshop", screen.WorkshopPort, err)
	}
}
