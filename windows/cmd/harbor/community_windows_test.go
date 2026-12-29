package main

import (
	"encoding/json"
	"gameharbor/windows/internal/minecraft"
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestSlowCommunityLeavesDashboardFree(t *testing.T) {
	// Accepts connections but never answers, like a host that went away.
	l, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	contacted := make(chan net.Conn, 4)
	go func() {
		for {
			c, err := l.Accept()
			if err != nil {
				return
			}
			contacted <- c
		}
	}()
	a := &app{home: t.TempDir(), host: minecraft.New()}
	a.community.Home, a.community.IP = a.home, "127.0.0.9"
	login, _ := json.Marshal(map[string]string{"Address": l.Addr().String(), "Pin": strings.Repeat("a", 64), "Token": "token"})
	if err = os.WriteFile(filepath.Join(a.home, "community-login.json"), login, 0600); err != nil {
		t.Fatal(err)
	}
	replies := make(chan string, 1)
	started := time.Now()
	if err = a.communityCall(request{ID: "7", Players: `{"Op":"poll"}`}, func(js string) { replies <- js }); err != nil {
		t.Fatal(err)
	}
	if time.Since(started) > time.Second {
		t.Fatal("the window waited for the community")
	}
	c := <-contacted
	if _, err = a.handle(request{Action: "status"}); err != nil {
		t.Fatal(err)
	}
	if time.Since(started) > 2*time.Second {
		t.Fatal("the dashboard waited for the community")
	}
	c.Close()
	select {
	case js := <-replies:
		if !strings.HasPrefix(js, `communityReply(7,false,"`) {
			t.Fatal(js)
		}
	case <-time.After(15 * time.Second):
		t.Fatal("no reply")
	}
	if a.communityCall(request{ID: "7);alert(1"}, nil) == nil {
		t.Fatal("accepted an unsafe ID")
	}
}
