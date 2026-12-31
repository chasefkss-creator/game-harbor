package social

import (
	"strings"
	"testing"

	"gameharbor.local/pack-helper/packcheck"
)

func TestCustomLoaderRooms(t *testing.T) {
	dir := t.TempDir()
	for _, v := range []struct {
		game, loader, version, session string
		want                           bool
	}{
		{"1.21.1", "fabric", "0.16.14", "demo", true},
		{"1.20.1", "forge", "47.2.17", "demo", true},
		{"1.21.1", "neoforge", "21.1.90", "demo", true},
		{"1.20.1", "forge", "47.2.17", "GP1.demo", false},
		{"1.21.1", "forge", "47.2.17", "demo", false},
		{"1.12.2", "forge", "14.23.5.2860", "demo", false},
		{"1.21.1", "quilt", "0.27.1", "demo", true},
		{"26.3", "quilt", "0.27.1", "demo", false},
	} {
		r := Room{Game: "Minecraft", Version: v.game, Loader: v.loader, LoaderVersion: v.version, Session: v.session}
		r.SetCustomMods(dir)
		if r.CustomSync != v.want || (r.modsDir != "") != v.want {
			t.Fatal("unexpected custom room", v)
		}
	}
}

func TestSyncLoaderSupport(t *testing.T) {
	rooms := []Room{{Session: "old", Loader: "fabric"}, {Session: "new", Loader: "forge"}}
	old := View{SupportsSync: true}
	if !old.syncs(rooms, "old") || old.syncs(rooms, "new") {
		t.Fatal("an older service accepts Fabric only")
	}
	now := View{SupportsSync: true, SyncLoaders: []string{"fabric", "forge"}}
	if !now.syncs(rooms, "old") || !now.syncs(rooms, "new") || (View{}).syncs(rooms, "old") {
		t.Fatal("unexpected loader support")
	}
}

func TestSyncPolicyVersion(t *testing.T) {
	legacy := View{SupportsSync: true, SyncLoaders: []string{"fabric", "forge", "neoforge"}}
	current := legacy
	current.SyncPolicyVersion = 2
	for _, test := range []struct {
		loader, game string
		legacy       bool
	}{
		{"fabric", "1.20.1", false},
		{"fabric", "1.20.4", false},
		{"fabric", "1.20.5", true},
		{"fabric", "26.1", true},
		{"forge", "1.20.1", true},
		{"neoforge", "1.20.6", false},
		{"neoforge", "1.21", false},
		{"neoforge", "1.21.1", true},
		{"neoforge", "1.21.11", false},
	} {
		rooms := []Room{{Session: "test", Loader: test.loader, Version: test.game}}
		if legacy.syncs(rooms, "test") != test.legacy || !current.syncs(rooms, "test") {
			t.Fatal("unexpected version support", test)
		}
	}
	if current.syncs([]Room{{Session: "test", Loader: "quilt"}}, "test") {
		t.Fatal("version policy bypassed missing loader")
	}
}

func TestScanFollowsLoader(t *testing.T) {
	r := Room{Game: "Minecraft", Version: "1.21.1", Loader: "fabric", LoaderVersion: "0.16.14", Session: "demo", CustomSync: true, modsDir: "/mods"}
	l := login{Pin: "pin", Token: "token"}
	// Receipts saved by earlier Fabric builds must keep working.
	if scanBinding(l, r) != hash(strings.Join([]string{"pin", "token", "demo", "1.21.1", "0.16.14", "/mods"}, "\x00")) {
		t.Fatal("Fabric receipt changed")
	}
	other := r
	other.Loader = "neoforge"
	if scanBinding(l, r) == scanBinding(l, other) || (&hostScan{room: r}).matches(other) {
		t.Fatal("a reviewed scan moved to another loader")
	}
}

func TestCustomLoaderProfiles(t *testing.T) {
	for _, v := range []struct{ game, loader, version, uid string }{
		{"1.20.1", "forge", "47.2.17", "net.minecraftforge"},
		{"1.21.1", "neoforge", "21.1.90", "net.neoforged"},
		{"1.21.4", "neoforge", "21.4.121", "net.neoforged"},
		{"1.21.1", "quilt", "0.27.1", "org.quiltmc.quilt-loader"},
	} {
		e := packcheck.Entry{Path: "mods/demo.jar", Size: 4, Downloads: []string{"https://cdn.modrinth.com/data/AAAAAAAA/versions/BBBBBBBB/demo.jar"}, Env: map[string]string{"client": "required", "server": "required"}}
		e.Hashes.SHA1, e.Hashes.SHA512 = strings.Repeat("a", 40), strings.Repeat("b", 128)
		files := []packcheck.Entry{e}
		data, _, err := packcheck.CustomArchiveFor(v.game, v.loader, v.version, files)
		if err != nil {
			t.Fatal(err)
		}
		i := customGuestInvite()
		i.Room.Version, i.Room.Loader, i.Room.LoaderVersion = v.game, v.loader, v.version
		info := &packcheck.ReviewInfo{Title: "Custom", Version: v.game, Loader: v.loader, LoaderVersion: v.version, Digest: i.CustomDigest, Data: data, Files: files}
		plan, err := planClientPack(v.game, info)
		if err != nil {
			t.Fatal(v.loader, err)
		}
		job := &PackProgress{ID: i.ID, State: "review", Custom: true, Loader: v.loader, LoaderVersion: v.version, receipt: i.CustomDigest}
		target, err := profileRequirement(i, job)
		if err != nil || !strings.Contains(string(plan["mmc-pack.json"].data), v.uid) || !target.matches(plan["mmc-pack.json"].data) {
			t.Fatal("wrong Prism profile", v.loader, err)
		}
		for _, change := range []func(*Invite){
			func(j *Invite) { j.Room.Loader = "fabric" },
			func(j *Invite) { j.Room.LoaderVersion += "1" },
			func(j *Invite) { j.Room.Version = "26.3" },
		} {
			bad := i
			change(&bad)
			if _, err := profileRequirement(bad, job); err == nil {
				t.Fatal("accepted another loader", bad.Room)
			}
		}
		info.Loader = "fabric"
		if _, err := planClientPack(v.game, info); err == nil {
			t.Fatal("planned a profile for the wrong family")
		}
	}
}
