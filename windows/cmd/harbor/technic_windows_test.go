package main

import (
	"gameharbor/windows/internal/minecraft"
	"slices"
	"strings"
	"testing"
)

func TestTechnicServersInDashboard(t *testing.T) {
	a := &app{home: t.TempDir(), host: minecraft.New(), packs: minecraft.Catalog()}
	library := func() map[string]any {
		t.Helper()
		v, err := a.handle(request{Action: "library"})
		if err != nil {
			t.Fatal(err)
		}
		return v.(map[string]any)
	}
	data := library()
	count := len(data["packs"].([]minecraft.Pack))
	if !slices.ContainsFunc(data["packVersions"].([]minecraft.Release), func(r minecraft.Release) bool { return r.Version == "1.12.2" && r.Java == 8 }) ||
		slices.ContainsFunc(data["versions"].([]minecraft.Release), func(r minecraft.Release) bool { return r.Version == "1.12.2" }) {
		t.Fatal("1.12.2 belongs only to pack versions")
	}
	for _, name := range []string{"Tekkit 2 1.2.6", "Hexxit II 1.6.1"} {
		i := slices.IndexFunc(data["packs"].([]minecraft.Pack), func(p minecraft.Pack) bool { return p.Name == name })
		if i < 1 {
			t.Fatal("missing", name)
		}
		v, err := a.handle(request{Action: "create", Pack: i, Version: "26.4.1", Name: name, Options: minecraft.Defaults()})
		if err != nil {
			t.Fatal(err)
		}
		w := v.(minecraft.World)
		if w.Pack.Name != name || w.Pack.Game != "1.12.2" || w.Pack.Loader != "14.23.5.2860" || !w.Pack.BundledServer() {
			t.Fatal(w)
		}
		if text := modConsent(w.Pack, false); strings.Contains(text, "0 mods") || !strings.Contains(text, "Java 8") || !strings.Contains(text, "6 GB") {
			t.Fatal(text)
		}
		if _, err = a.handle(request{Action: "start", ID: w.ID, Options: minecraft.Defaults(), Players: "Alex"}); err == nil {
			t.Fatal("started without the EULA")
		}
	}
	data = library()
	if len(data["packs"].([]minecraft.Pack)) != count || len(data["worlds"].([]minecraft.World)) != 2 {
		t.Fatal("saved worlds duplicated a pack or were not listed")
	}
	packs, err := a.trialPacks(data["worlds"].([]minecraft.World))
	if err != nil || slices.ContainsFunc(packs, func(p minecraft.Pack) bool { return p.Name == "Vanilla" && p.Game == "1.12.2" }) {
		t.Fatal("offered an unsupported Vanilla trial", err)
	}
}
