package social

import (
	"os"
	"path/filepath"
	"testing"
)

func TestCompanionDoesNotResumeDesktopServices(t *testing.T) {
	host, err := Start(t.TempDir(), "127.0.0.1:0", "")
	if err != nil {
		t.Fatal(err)
	}
	defer host.Close()
	clients := people(t, host.Code)
	sender, receiver := clients[0], clients[1]
	friends(t, sender, receiver, "alex", "sam")
	room := Room{Game: "Terraria", Session: "local-test", Address: "127.0.0.1:7777"}
	invite := Request{Op: "invite", Target: "sam", Room: Room{Session: room.Session, Relay: true}}
	id := must(t, sender, invite, room).Invites[0].ID
	must(t, receiver, Request{Op: "join", ID: id})
	receiver.Close()

	// An accepted invitation and a desktop service marker must never cause a
	// mobile poll to start either a relay listener or a local community.
	dir := filepath.Join(receiver.Home, "community")
	if err := os.Mkdir(dir, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "service-key.json"), nil, 0600); err != nil {
		t.Fatal(err)
	}
	phone := &Client{Home: receiver.Home, IP: "127.0.0.1", Companion: true}
	defer phone.Close()
	screen := must(t, phone, Request{Op: "poll"}, room)
	if len(screen.Invites) != 1 || screen.Invites[0].Room.Address != "" || len(screen.Rooms) != 0 || screen.Hosted || phone.server != nil || len(phone.streams) != 0 {
		t.Fatal("companion exposed a local service or game")
	}
}
