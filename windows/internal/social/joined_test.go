package social

import (
	"encoding/json"
	"maps"
	"strings"
	"testing"
)

func TestJoinedComesFromTheServer(t *testing.T) {
	room := Room{Game: "Minecraft", Session: "live", Address: "192.168.1.2:25565"}
	invite := func(id, to string, change func(*Invite)) Invite {
		i := Invite{ID: id, From: "host", To: to, Source: "pc", Recipient: "other", Accepted: true, Room: Room{Game: "Minecraft", Session: "live", Relay: true}}
		if change != nil {
			change(&i)
		}
		return i
	}
	screen := func() *Screen {
		s := &Screen{Rooms: []Room{room}}
		s.Me.Name = "host"
		s.Friends = []Person{{Name: "sam", Minecraft: "Sam_1"}, {Name: "kim", Minecraft: "Kim_1"}, {Name: "new"}}
		s.Links = map[string]string{"kim": linkReady}
		s.Invites = []Invite{
			invite("sam", "sam", nil),
			invite("kim", "kim", nil),
			invite("new", "new", nil),
			invite("direct", "sam", func(i *Invite) { i.Room.Relay = false }),
			invite("open", "sam", func(i *Invite) { i.Accepted = false }),
			invite("elsewhere", "sam", func(i *Invite) { i.Source = "" }),
			invite("incoming", "host", func(i *Invite) { i.From = "sam" }),
			invite("old", "sam", func(i *Invite) { i.Room.Session = "old" }),
			invite("terraria", "sam", func(i *Invite) { i.Room.Game = "Terraria" }),
		}
		return s
	}
	calls := 0
	c := &Client{MinecraftPlayers: func(r Room) ([]string, bool) {
		calls++
		if r != room {
			t.Error("asked about", r)
		}
		return []string{"sam_1", "Stranger"}, true
	}}
	s := screen()
	c.syncJoined(s)
	if calls != 1 {
		t.Fatal("expected one observation per room", calls)
	}
	if joinState([]Person{{Name: "sam", Minecraft: "Sam_1"}, {Name: "other", Minecraft: "SAM_1"}}, "", "sam", []string{"Sam_1"}) != "ambiguous" {
		t.Fatal("shared name was attributed to one friend")
	}
	// Kim's relay is ready, but only the server can say that Kim joined.
	want := map[string]string{"sam": joinedYes, "direct": joinedYes, "kim": joinedNo, "new": joinedUnnamed}
	if !maps.Equal(s.Joined, want) {
		t.Fatal(s.Joined)
	}
	if raw, e := json.Marshal(s); e != nil || strings.Contains(string(raw), "Stranger") {
		t.Fatal("another player's name reached the page", e)
	}

	s = screen()
	s.Me.Minecraft = "SAM_1"
	c.syncJoined(s)
	if s.Joined["sam"] != "ambiguous" || s.Joined["direct"] != "ambiguous" {
		t.Fatal("host account was attributed to a friend")
	}

	// Unknown is not absent.
	for name, c := range map[string]*Client{
		"no signal":     {},
		"not available": {MinecraftPlayers: func(Room) ([]string, bool) { return nil, false }},
		"phone":         {Companion: true, MinecraftPlayers: c.MinecraftPlayers},
	} {
		s := screen()
		c.syncJoined(s)
		if s.Joined != nil {
			t.Error(name, s.Joined)
		}
	}
	s = screen()
	s.Rooms[0].Address = ""
	c.syncJoined(s)
	if s.Joined != nil {
		t.Error("paused world", s.Joined)
	}
}
