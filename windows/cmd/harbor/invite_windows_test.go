package main

import (
	"runtime"
	"strings"
	"testing"
	"unsafe"
)

func TestDesktopInvite(t *testing.T) {
	const uri = "gameharbor://boof.life/play/#v3/abcdefghijklmnopqrstuvwxyz.play.boof.life/1.21.1/234567abcdefghijklmnopqrst"
	want := "https:" + strings.TrimPrefix(uri, "gameharbor:")
	if s, e := invitationArgs([]string{"--review-invite", uri}, nil); e != nil || s != uri {
		t.Fatal("valid invite")
	}
	for _, args := range [][]string{{uri}, {"--review-invite"}, {"--review-invite", uri, "--network"}, {"--review-invite", want}, {"--review-invite", uri + "?redirect"}} {
		if _, e := invitationArgs(args, nil); e == nil {
			t.Error("accepted invalid launch")
		}
	}
	for _, value := range []string{uri, uri + "\n", uri + "?x", uri + strings.Repeat("a", 200), ""} {
		got, err := invitationArgs([]string{"--invite-stdin"}, strings.NewReader(value))
		if (value == uri) != (err == nil && got == uri) {
			t.Fatal("stdin validation")
		}
	}
	bytes := []byte(uri)
	packet := inviteData{inviteTag, uint32(len(bytes)), uintptr(unsafe.Pointer(&bytes[0]))}
	link := receivedInvitation(uintptr(unsafe.Pointer(&packet)))
	if link != want {
		t.Fatal("forward failed")
	}
	packet.size = 161
	if receivedInvitation(uintptr(unsafe.Pointer(&packet))) != "" || receivedInvitation(0) != "" {
		t.Fatal("unbounded message")
	}
	runtime.KeepAlive(bytes)
	a := &app{}
	a.desktopInvite.Store(&link)
	for _, expected := range []string{want, ""} {
		if s, e := a.handle(request{Action: "takeDesktopInvite"}); e != nil || s != expected {
			t.Fatal("invalid delivery")
		}
	}
}
