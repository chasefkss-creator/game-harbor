//go:build linux

package social

import (
	"net"
	"testing"
	"time"
)

func TestPublicMinecraftGuestLink(t *testing.T) {
	service, err := StartMinecraftService(t.TempDir(), "127.0.0.1:0", "", "", true, "127.0.0.1:0", "play.example.org")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(service.Close)
	server := javaGame(t, func() string { return javaText("public guest fixture") })
	room := javaRoom(server)
	host := &Client{
		Home: t.TempDir(), checks: guestChecks{resolve: loopbackName},
		MinecraftRunning: func(candidate Room, anyone bool) bool { return anyone && candidate == room },
	}
	t.Cleanup(host.Close)
	code := service.Code
	must(t, host, Request{Op: "register", Name: "guesthost", Key: code}, room)
	share := must(t, host, Request{Op: "sharePublicMinecraft", Room: room}, room)
	if !share.MinecraftSharing || !share.GuestAnyone || gateHost(share.MinecraftAddress) == "" {
		t.Fatal("public guest address unavailable")
	}
	query := func() error {
		guest, err := net.DialTimeout("tcp4", service.gate.Addr().String(), time.Second)
		if err != nil {
			return err
		}
		defer guest.Close()
		guest.SetDeadline(time.Now().Add(time.Second))
		_, err = askJava(guest, share.MinecraftAddress)
		return err
	}
	if err := query(); err != nil {
		t.Fatal(err)
	}
	must(t, host, Request{Op: "stopSharing"}, room)
	eventually(t, "public address to expire on revocation", func() bool { return query() != nil })
}
