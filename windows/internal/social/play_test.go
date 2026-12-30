package social

import (
	"errors"
	"net"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"
)

func TestProfileChoices(t *testing.T) {
	dir := t.TempDir()
	for _, id := range []string{"Test profile", "-wrong", "Mismatch"} {
		root := filepath.Join(dir, id)
		if e := os.Mkdir(root, 0700); e != nil {
			t.Fatal(e)
		}
		ver := "26.3"
		if id == "Mismatch" {
			ver = "1.21.4"
		}
		if e := os.WriteFile(filepath.Join(root, "instance.cfg"), []byte("ManagedPackVersionName=FO 15"), 0600); e != nil {
			t.Fatal(e)
		}
		if e := os.WriteFile(filepath.Join(root, "mmc-pack.json"), []byte(`{"components":[{"uid":"net.minecraft","version":"`+ver+`"}]}`), 0600); e != nil {
			t.Fatal(e)
		}
	}
	got := matchingProfiles(dir, profileTarget{game: "26.3", loader: "vanilla"})
	if len(got) != 1 || got[0].ID != "Test profile" || got[0].Pack != "FO 15" {
		t.Fatal(got)
	}
	if (&Client{}).playLocal(Request{Op: "play", Room: Room{Address: "127.0.0.1:1234"}}, &Screen{}) == nil {
		t.Fatal("arbitrary endpoint")
	}
}

func TestPrismJoinArguments(t *testing.T) {
	for _, tc := range []struct{ input, want string }{
		{"", ""}, {"   ", ""}, {"Alex_07", "Alex_07"}, {"  Sam ", "Sam"}, {"SixteenLetters_1", "SixteenLetters_1"},
	} {
		player, err := prismPlayer(tc.input)
		if err != nil {
			t.Fatal(err)
		}
		cmd := prismJoinCommand("prism", "My instance", "127.0.0.1:4567", player)
		want := []string{"prism", "--launch", "My instance", "--server", "127.0.0.1:4567"}
		if tc.want != "" {
			want = append(want, "--profile", tc.want)
		}
		if !slices.Equal(cmd.Args, want) {
			t.Fatalf("player %q: unexpected arguments %q", tc.input, cmd.Args)
		}
	}
	for _, name := range []string{"ab", "SixteenLetters_12", "Alex\n", "Alex\x00", "Alex Smith", "a@b.com", "Alex --server", "--profile", "../Alex", "Ålex"} {
		if _, err := prismPlayer(name); err == nil {
			t.Errorf("accepted player %q", name)
		}
	}
}

func TestPrismPlayerStaysLocal(t *testing.T) {
	client, server := net.Pipe()
	defer client.Close()
	defer server.Close()
	done := make(chan error, 1)
	go func() {
		_, err := (login{}).exchange(t.Context(), client, Request{Op: "profile", Minecraft: "PublicName", PrismPlayer: "LocalOnly"})
		done <- err
	}()
	var received packet
	if err := read(server, &received, 8192); err != nil {
		t.Fatal(err)
	}
	if received.Request.PrismPlayer != "" || received.Request.Minecraft != "PublicName" {
		t.Fatal("local player escaped or community name changed")
	}
	if err := frame(server, View{}); err != nil {
		t.Fatal(err)
	}
	if err := <-done; err != nil {
		t.Fatal(err)
	}
}

func TestPrismLaunchOutcomes(t *testing.T) {
	invite := Invite{ID: "a", Accepted: true, To: "sam", Recipient: "here", Room: Room{Game: "Minecraft", Address: "192.168.0.100:25565"}}
	for _, exit := range []error{nil, errors.New("sign-in cancelled")} {
		s := Screen{View: View{Me: Person{Name: "sam"}, Invites: []Invite{invite}}}
		done := make(chan error, 1)
		status := PrismLaunch{ID: "a", Instance: "My instance", Player: "LocalOnly"}
		c := Client{launch: &prismRequest{invite: invite, status: status, done: done}}
		c.syncLaunch(&s)
		if s.PrismLaunch == nil || *s.PrismLaunch != status {
			t.Fatal("missing request")
		}
		before := s.PrismLaunch
		done <- exit
		c.syncLaunch(&s)
		status.Failed = exit != nil
		if *s.PrismLaunch != status || before.Failed {
			t.Fatal("unexpected launcher status after exit", s.PrismLaunch)
		}
		// An accepted invitation can be revoked or replaced during sign-in.
		next := Screen{}
		c.syncLaunch(&next)
		if next.PrismLaunch != nil || c.launch != nil {
			t.Fatal("launch outlived invitation")
		}
	}
}

func TestPrismInvalidPlayerStopsInstall(t *testing.T) {
	room := Room{Game: "Minecraft", Version: "26.3", Session: PackSession("test", "26.3", foCode), Address: "192.168.0.100:25565"}
	invite := Invite{ID: "a", Accepted: true, To: "sam", Recipient: "here", Room: room}
	s := Screen{View: View{Me: Person{Name: "sam"}, Invites: []Invite{invite}}}
	c := Client{pack: &localPack{invite: invite, status: PackProgress{ID: "a", State: "review"}}}
	_, invalid := prismPlayer("--server")
	err := c.syncPack(Request{Op: "installPack", ID: "a", PrismPlayer: "--server"}, &s, time.Now())
	if invalid == nil || err == nil || err.Error() != invalid.Error() || c.pack.status.State != "review" || c.launch != nil {
		t.Fatal("invalid player must fail before the install starts", err)
	}
}
