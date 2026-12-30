package main

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"

	"gameharbor/windows/internal/minecraft"
)

func TestJoinMyServerRequiresRunningPair(t *testing.T) {
	a := &app{home: t.TempDir(), host: minecraft.New()}
	if _, e := a.handle(request{Action: "joinMyServer", ID: "caller", Name: "--launch", Value: "192.168.1.3:25565"}); !errors.Is(e, errJoinChanged) {
		t.Fatal("unused address supplied by browser", e)
	}
	a.world.ID = "example"
	a.live.Session = "running"
	a.world.Pack = minecraft.TechnicServers()[0]
	for _, address := range []string{"", "example.com:25565", "8.8.8.8:25565", "192.168.1.1:0", "192.168.1.1:25565"} {
		s := minecraft.Status{State: "running", Version: "1.12.2", Address: address}
		if _, ok := a.localJoinTarget(s); ok {
			t.Fatal("accepted unverified server", address)
		}
	}
}

func TestJoinMyServerPinsSessionAndProfile(t *testing.T) {
	f := newPrismFixture(t)
	expected := localServerTarget{"session", "world", "tekkit-2@1.2.6", "192.168.1.25:25565"}
	id := "Harbor-" + strings.Repeat("A", 26)
	var started []string
	prismStart = func(args ...string) (func() error, error) { started = args; return nil, nil }
	for _, edit := range []func(*localServerTarget){
		func(s *localServerTarget) { s.session = "replacement" },
		func(s *localServerTarget) { s.world = "another" },
		func(s *localServerTarget) { s.release = "hexxit-ii@1.6.1" },
		func(s *localServerTarget) { s.address = "192.168.1.26:25565" },
	} {
		changed := expected
		edit(&changed)
		if e := launchLocalProfile(t.Context(), expected, changed, f.root, id); !errors.Is(e, errJoinChanged) {
			t.Fatal(e)
		}
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if e := launchLocalProfile(ctx, expected, expected, f.root, id); !errors.Is(e, errJoinChanged) {
		t.Fatal(e)
	}
	if e := launchLocalProfile(t.Context(), expected, expected, f.root+"Changed", id); !errors.Is(e, errPrismChanged) {
		t.Fatal(e)
	}
	if started != nil {
		t.Fatal("opened stale server", started)
	}
	if e := launchLocalProfile(t.Context(), expected, expected, f.root, id); e != nil {
		t.Fatal(e)
	}
	if !slices.Equal(started, []string{"--launch", id, "--server", expected.address}) {
		t.Fatal(started)
	}
}
