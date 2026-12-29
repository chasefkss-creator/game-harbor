package social

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestSteamLocal(t *testing.T) {
	dir := t.TempDir()
	game := Room{Game: "Project Zomboid", Workshop: "123,456"}
	for _, bad := range []string{"../escape", "123,123", "0", "123,", "123,456/", "9\n", "1;2"} {
		r := game
		r.Workshop = bad
		if validInviteDetails(r) {
			t.Fatalf("unsafe item %q", bad)
		}
	}
	if validInviteDetails(Room{Game: "Valheim", Workshop: "1"}) || validInviteDetails(Room{World: "\rHi"}) || validInviteDetails(Room{Requirements: strings.Repeat("a", 385)}) {
		t.Fatal("bad metadata")
	}
	lib := filepath.Join(dir, "extra", "steamapps")
	for _, sub := range []string{"steamapps", "extra/steamapps/workshop/content/108600/123", "extra/steamapps/common/Project Zomboid"} {
		if e := os.MkdirAll(filepath.Join(dir, sub), 0700); e != nil {
			t.Fatal(e)
		}
	}
	os.WriteFile(filepath.Join(dir, "steamapps", "libraryfolders.vdf"), []byte(`"path" "`+filepath.Join(dir, "extra")+`"`), 0600)
	roots := steamLibraries([]string{dir})
	if ok, _ := steamCheck(game, roots); ok {
		t.Fatal("missing manifest reported installed")
	}
	os.WriteFile(filepath.Join(lib, "appmanifest_108600.acf"), []byte("\"installdir\" \"Project Zomboid\"\n\"betakey\" \"unstable\""), 0600)
	if ok, msg := steamCheck(game, roots); !ok || !strings.Contains(msg, "1 of 2") || !strings.Contains(msg, "unstable") || strings.Contains(msg, dir) {
		t.Fatal(ok, msg)
	}
}
func TestGameInvites(t *testing.T) {
	host, err := Start(t.TempDir(), "127.0.0.1:0", "")
	if err != nil {
		t.Fatal(err)
	}
	defer host.Close()
	clients := people(t, host.Code)
	a, b := clients[0], clients[1]
	friends(t, a, b, "alex", "sam")
	rooms := []Room{
		{Game: "Project Zomboid", World: "First", Session: "one", Address: "127.0.0.1:16261", Workshop: "12,36"},
		{Game: "Palworld", World: "Second", Session: "two", Address: "127.0.0.1:8211"},
		{Game: "Terraria", World: "Third", Session: "three", Address: "127.0.0.1:7777"},
		{Game: "Valheim", World: "Fourth", Session: "four", Address: "Join code 112233", Requirements: "No player mods required."},
	}
	for _, r := range rooms {
		q := Request{Op: "invite", Target: "sam", Room: Room{Session: r.Session, World: "Fake", Workshop: "533"}}
		bad := r
		bad.Address = ""
		if _, e := a.Handle(q, []Room{bad}); e == nil {
			t.Fatal("empty target")
		}
		must(t, a, q, r)
		got := must(t, b, Request{Op: "poll"})
		found := false
		for _, i := range got.Invites {
			if i.Room.Session != r.Session {
				continue
			}
			expected := r
			expected.Address = ""
			if i.Room != expected {
				t.Fatalf("%+v != %+v", i.Room, expected)
			}
			if _, e := b.Handle(Request{Op: "openSteamGame", ID: i.ID}, nil); e == nil {
				t.Fatal("opened before accepting")
			}
			if msg := must(t, b, Request{Op: "checkSteam", ID: i.ID}).SteamStatus; msg == "" {
				t.Fatal("missing local check")
			}
			got = must(t, b, Request{Op: "join", ID: i.ID})
			for _, joined := range got.Invites {
				if joined.Room == r {
					found = true
				}
			}
		}
		if !found {
			t.Fatalf("no joined %s invitation", r.Game)
		}
	}
}
