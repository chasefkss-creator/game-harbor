package main

import (
	"gameharbor/windows/internal/social"
	"slices"
	"strings"
	"testing"
	"time"
)

func TestOnlinePlayersNeedARecentReport(t *testing.T) {
	const address = "192.168.1.2:25565"
	c := &companion{}
	room := social.Room{Game: "Minecraft", Session: "live", Address: address}
	follow := func(online string) {
		c.follow(strings.NewReader(`{"IP":"192.168.1.2","Rooms":[{"Game":"Minecraft","Session":"live","Address":"` + address + `"` + online + `}]}`))
	}
	unknown := func(why string, r social.Room) {
		t.Helper()
		if names, known := c.online(r); known {
			t.Fatal(why, names)
		}
	}
	unknown("no report", room)
	follow("")
	unknown("the host could not tell", room)
	follow(`,"Online":[]`)
	if names, known := c.online(room); !known || len(names) != 0 {
		t.Fatal("empty server", names, known)
	}
	follow(`,"Online":["Sam_1"]`)
	if names, known := c.online(room); !known || !slices.Equal(names, []string{"Sam_1"}) {
		t.Fatal(names, known)
	}
	other := room
	other.Session = "old"
	unknown("another session", other)
	other = room
	other.Address = ""
	unknown("no address", other)
	c.seen = time.Now().Add(-inviteLife - time.Second)
	unknown("old report", room)
	c.seen = time.Now()
	c.latest.IP = ""
	unknown("sharing paused", room)
}

func TestDedicatedSharingRequiresLivePassword(t *testing.T) {
	for _, game := range []string{"Project Zomboid", "Palworld"} {
		room := social.Room{Game: game, Session: "current", Address: "192.168.1.2:8211"}
		c := &companion{}
		for _, flags := range []string{"", `,"Protected":false`, `,"Protected":true,"Stale":true`, `,"Protected":true`} {
			c.follow(strings.NewReader(`{"IP":"192.168.1.2","Rooms":[{"Game":"` + game + `","Session":"current","Address":"192.168.1.2:8211"` + flags + `}]}`))
			if c.gameRunning(room) != (flags == `,"Protected":true`) {
				t.Fatal(game, flags)
			}
		}
		room.Session = "previous"
		if c.gameRunning(room) {
			t.Fatal("old launch shared")
		}
	}
}
