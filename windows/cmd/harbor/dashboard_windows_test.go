package main

import (
	"gameharbor/windows/internal/minecraft"
	"testing"
)

func TestDashboardNewPC(t *testing.T) {
	root := t.TempDir()
	open := func() *app {
		return &app{home: root, host: minecraft.New(), packs: append([]minecraft.Pack{minecraft.Vanilla("")}, minecraft.Presets()...)}
	}
	a := open()
	run := func(r request) any {
		t.Helper()
		v, e := a.handle(r)
		if e != nil {
			t.Fatal(e)
		}
		return v
	}
	o := minecraft.Defaults()
	o.RAM = 6
	o.PVP = false
	o.Seed = "345"
	o.Hours = 2
	run(request{Action: "saveProfile", Profile: "Weekend", Options: o, Version: "26.3"})
	w := run(request{Action: "create", Version: "26.3", Options: o, Name: "Test"}).(minecraft.World)
	run(request{Action: "settings", ID: w.ID, Options: o, Anyone: true})
	a = open()
	data := run(request{Action: "library"}).(map[string]any)
	got := data["worlds"].([]minecraft.World)[0]
	p := data["profiles"].([]minecraft.Profile)[0]
	if p.Name != "Weekend" || p.Options != o || p.Pack.Game != "26.3" || !got.Anyone || *got.Options != o {
		t.Fatal(got, p)
	}
	if _, e := a.handle(request{Action: "start", ID: w.ID, Options: o}); e == nil {
		t.Fatal("missing EULA")
	}
	run(request{Action: "settings", ID: w.ID, Options: o, Players: "Alex_123"})
	a = open()
	got = run(request{Action: "library"}).(map[string]any)["worlds"].([]minecraft.World)[0]
	if got.Anyone || len(got.Players) != 1 || got.Players[0] != "Alex_123" {
		t.Fatal(got)
	}
}

func TestDownloadedPackAvailableAfterRestart(t *testing.T) {
	home := t.TempDir()
	p := minecraft.Presets()[1]
	p.Name = "Downloaded from Modrinth"
	for range 2 {
		if e := minecraft.SaveDownloadedPack(home, p); e != nil {
			t.Fatal(e)
		}
	}
	for n := range 2 {
		a := &app{home: home, host: minecraft.New(), packs: append([]minecraft.Pack{minecraft.Vanilla("")}, minecraft.Presets()...)}
		result, e := a.handle(request{Action: "library"})
		if e != nil {
			t.Fatal(e)
		}
		packs := result.(map[string]any)["packs"].([]minecraft.Pack)
		if len(packs) != 4 || packs[3].Name != p.Name {
			t.Fatal("download not retained or duplicated")
		}
		if _, e := a.handle(request{Action: "create", Pack: 3, Version: "26.4.1", Name: []string{"First", "Second"}[n], Options: minecraft.Defaults()}); e != nil {
			t.Fatal(e)
		}
		if worlds, _ := minecraft.Library(home); len(worlds) == 0 || worlds[0].Pack.Game != p.Game {
			t.Fatal("pack should choose game")
		}
	}
}
