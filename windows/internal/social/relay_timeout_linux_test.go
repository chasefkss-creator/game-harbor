package social

import (
	"crypto/tls"
	"net"
	"testing"

	"golang.org/x/sys/unix"
)

func TestRelayDeadPeerDetection(t *testing.T) {
	s, err := Start(t.TempDir(), "127.0.0.1:0", "")
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	players := people(t, s.Code)
	friends(t, players[0], players[1], "alex", "sam")
	r := Room{Game: "Minecraft", Session: "game", Relay: true, Address: "127.0.0.1:25565"}
	id := must(t, players[0], Request{Op: "invite", Target: "sam", Room: r}, r).Invites[0].ID
	must(t, players[1], Request{Op: "join", ID: id})
	login := savedLogin(t, players[0])
	client, _, reason := login.stream(t.Context(), id)
	if client == nil {
		t.Fatal(reason)
	}
	defer client.Close()
	relay := &s.hub.relay
	relay.mu.Lock()
	server := relay.pairs[id].conns[0]
	relay.mu.Unlock()
	for side, conn := range map[string]net.Conn{"host": client, "relay": server} {
		raw, err := conn.(*tls.Conn).NetConn().(*net.TCPConn).SyscallConn()
		if err != nil {
			t.Fatal(err)
		}
		err = raw.Control(func(fd uintptr) {
			for option, want := range map[int]int{
				unix.TCP_KEEPIDLE:     int(relayKeepAlive.Idle.Seconds()),
				unix.TCP_KEEPINTVL:    int(relayKeepAlive.Interval.Seconds()),
				unix.TCP_KEEPCNT:      relayKeepAlive.Count,
				unix.TCP_USER_TIMEOUT: int(writeTimeout.Milliseconds()),
			} {
				if got, err := unix.GetsockoptInt(int(fd), unix.IPPROTO_TCP, option); err != nil || got != want {
					t.Errorf("%s TCP option %d = %d, want %d (%v)", side, option, got, want, err)
				}
			}
		})
		if err != nil {
			t.Fatal(err)
		}
	}
}
