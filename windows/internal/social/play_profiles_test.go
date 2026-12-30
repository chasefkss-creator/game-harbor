package social

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func fixture829(t *testing.T, dir, id, game, uid, ver, receipt string) {
	t.Helper()
	p := filepath.Join(dir, id)
	if err := os.MkdirAll(p, 0700); err != nil {
		t.Fatal(err)
	}
	parts := "{\"uid\":\"net.minecraft\",\"version\":\"" + game + "\"}"
	if uid != "" {
		parts += ",{\"uid\":\"" + uid + "\",\"version\":\"" + ver + "\"}"
	}
	data := map[string]string{"mmc-pack.json": "{\"components\":[" + parts + "]}", "instance.cfg": "name=" + id}
	if receipt != "" {
		data["harbor.sha512"] = receipt
	}
	for f, s := range data {
		if err := os.WriteFile(filepath.Join(p, f), []byte(s), 0600); err != nil {
			t.Fatal(err)
		}
	}
}
func TestMixedPrismChoices829(t *testing.T) {
	dir := t.TempDir()
	for _, p := range []struct{ id, uid, ver string }{
		{"Forge", "net.minecraftforge", "47.2.17"}, {"OtherForge", "net.minecraftforge", "47.2.0"}, {"Fabric", "net.fabricmc.fabric-loader", "0.16.1"}, {"NeoForge", "net.neoforged", "21.1.90"}, {"Quilt", "org.quiltmc.quilt-loader", "0.24.0"}, {"Vanilla", "", ""},
	} {
		fixture829(t, dir, p.id, "1.20.1", p.uid, p.ver, "")
	}
	got := matchingProfiles(dir, profileTarget{game: "1.20.1", loader: "forge", version: "47.2.17"})
	if len(got) != 1 || got[0].ID != "Forge" {
		t.Fatalf("Expected only Forge 47.2.17, got %v", got)
	}
}
func TestPrismRelease829(t *testing.T) {
	d := t.TempDir()
	digest := strings.Repeat("a", 128)
	inv := Invite{ID: "a", Room: Room{Game: "Minecraft", Version: "26.3", Session: PackSession("room", "26.3", "GH1.1KVo5zza.TB8JallB.26.3.0.20.1."+digest), Loader: "vanilla"}}
	job := PackProgress{ID: "a", State: "review", Loader: "fabric", LoaderVersion: "0.20.1", receipt: digest}
	target, err := profileRequirement(inv, &job)
	if err != nil || target.loader != "fabric" {
		t.Fatal("client only pack", err, target)
	}
	for _, bad := range []*PackProgress{nil, {ID: "b", State: "review", receipt: digest}, {ID: "a", State: "checking", receipt: digest}, {ID: "a", State: "ready", receipt: digest}} {
		if _, err := profileRequirement(inv, bad); err == nil {
			t.Fatal("unchecked release accepted")
		}
	}
	for _, f := range []struct{ name, ver, proof string }{
		{"current", "0.20.1", digest}, {"old", "0.20.1", strings.Repeat("b", 128)}, {"manual", "0.20.1", ""}, {"oldloader", "0.19.0", digest},
	} {
		fixture829(t, d, f.name, "26.3", "net.fabricmc.fabric-loader", f.ver, f.proof)
	}
	selected := matchingProfiles(d, target)
	if len(selected) != 1 || selected[0].ID != "current" || !selected[0].VerifiedRelease || selected[0].Loader != "fabric" || selected[0].LoaderVersion != "0.20.1" {
		t.Fatal(selected)
	}
	fixture829(t, d, "current", "26.3", "net.minecraftforge", "47.2.17", digest)
	if len(matchingProfiles(d, target)) != 0 {
		t.Fatal("profile edit not detected")
	}
	for _, bad := range []string{
		`{"uid":"net.fabricmc.fabric-loader","version":"0.20.1","cachedVersion":"0.20.0"}`,
		`{"uid":"net.fabricmc.fabric-loader","version":"0.20.1","disabled":true}`,
		`{"uid":"net.fabricmc.fabric-loader","version":"0.20.1"},{"uid":"net.minecraftforge","version":"47.2.17"}`,
		`{"uid":"net.fabricmc.fabric-loader","version":"0.20.1"},{"uid":"net.minecraft","version":"1.20.1"}`,
		`{"uid":"net.fabricmc.fabric-loader","version":"0.20.1","cachedRequires":[{"uid":"net.minecraft","equals":"1.20.1"}]}`,
	} {
		if target.matches([]byte(`{"components":[{"uid":"net.minecraft","version":"26.3"},` + bad + `]}`)) {
			t.Fatal(bad)
		}
	}
}
func TestPrismManual829(t *testing.T) {
	inv := Invite{Room: Room{Version: "1.21.1", Session: "manual", Pack: "My modded world"}}
	if _, err := profileRequirement(inv, nil); err == nil {
		t.Fatal("guessed legacy loader")
	}
	inv.Room.Pack = "Vanilla"
	if r, e := profileRequirement(inv, nil); e != nil || r.loader != "vanilla" {
		t.Fatal(r, e)
	}
	inv.Room.Pack = "Spellbook"
	inv.Room.Loader = "neoforge"
	inv.Room.LoaderVersion = "21.1.90"
	r, e := profileRequirement(inv, nil)
	if e != nil || r.loader != "neoforge" || r.version != "21.1.90" {
		t.Fatal(r, e)
	}
	d := t.TempDir()
	fixture829(t, d, "game", "1.21.1", "net.neoforged", "21.1.90", "")
	fixture829(t, d, "mismatched", "1.21.1", "net.neoforged", "21.1.89", "")
	if got := matchingProfiles(d, r); len(got) != 1 || got[0].ID != "game" || got[0].VerifiedRelease {
		t.Fatal(got)
	}
	inv.Room.LoaderVersion = ""
	if _, err := profileRequirement(inv, nil); err == nil {
		t.Fatal("missing loader version")
	}
}

func TestTechnicInviteSeparatesIdenticalLoaders(t *testing.T) {
	dir := t.TempDir()
	for id, receipt := range map[string]string{"A": "tekkit-2@1.2.6", "B": "hexxit-ii@1.6.1", "Unknown": ""} {
		fixture829(t, dir, id, "1.12.2", "net.minecraftforge", "14.23.5.2860", "")
		if receipt != "" {
			if e := os.WriteFile(filepath.Join(dir, id, "harbor.technic"), []byte(receipt), 0600); e != nil {
				t.Fatal(e)
			}
		}
	}
	for title, want := range map[string]string{"Tekkit 2 · 1.2.6": "A", "Hexxit II 1.6.1": "B"} {
		target, e := profileRequirement(Invite{Room: Room{Game: "Minecraft", Pack: title, Version: "1.12.2", Loader: "forge", LoaderVersion: "14.23.5.2860"}}, nil)
		if e != nil {
			t.Fatal(e)
		}
		if got := matchingProfiles(dir, target); len(got) != 1 || got[0].ID != want || got[0].Technic == "" || got[0].Technic != target.technic {
			t.Fatal(title, got)
		}
	}
}
