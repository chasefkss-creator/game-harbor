package main

import (
	"crypto/sha512"
	"encoding/hex"
	"gameharbor/windows/internal/minecraft"
	"gameharbor/windows/internal/social"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestCustomModsRoom(t *testing.T) {
	data := []byte("mod")
	hash := sha512.Sum512(data)
	sum := hex.EncodeToString(hash[:])
	pack := minecraft.Pack{Name: "Mine", Game: "26.3", Loader: "0.20.1", Mods: []minecraft.Mod{{URL: "harbor-local:" + sum, SHA512: sum, Size: int64(len(data))}}}
	a := &app{home: t.TempDir(), world: minecraft.World{ID: strings.Repeat("a", 16), Name: "World", Pack: pack}}
	mods := filepath.Join(a.world.Directory(a.home), "mods")
	if err := os.MkdirAll(mods, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(mods, sum[:32]+".jar"), data, 0600); err != nil {
		t.Fatal(err)
	}
	use := func(p minecraft.Pack) {
		a.world.Pack = p
		a.live = social.Room{Game: "Minecraft", Session: social.PackSession("run", p.Game, p.ClientCode()), Version: p.Game, Pack: p.Name, Loader: p.Family(), LoaderVersion: p.Loader}
	}
	check := func(why, want string) {
		t.Helper()
		first, second := a.inviteRoom(), a.inviteRoom()
		if first.Session != second.Session {
			t.Fatal(why + ": session changed between polls")
		}
		if got := a.customMods(first); got != want {
			t.Fatalf("%s: got %q", why, got)
		}
	}

	use(pack)
	check("custom pack", mods)
	a.live.LoaderVersion = "0.16.10"
	check("different loader", "")

	published := pack
	published.SyncCode = "GH1.1KVo5zza.TB8JallB.26.3.0.20.1." + strings.Repeat("a", 128)
	use(published)
	check("unmodified release", "")
	if err := os.WriteFile(filepath.Join(mods, "extra.jar"), []byte("extra"), 0600); err != nil {
		t.Fatal(err)
	}
	check("modified release", mods)

	use(minecraft.Vanilla("26.3"))
	check("vanilla", "")
	forge := pack
	forge.Game, forge.Loader, forge.LoaderFamily = "1.20.1", "47.2.17", "forge"
	use(forge)
	check("forge", mods)
	a.live.Loader = "neoforge"
	check("other loader family", "")
}

func TestQuiltPackRoom(t *testing.T) {
	row := modrinthRelease{Loaders: []string{"quilt"}, GameVersions: []string{"1.21.1", "1.20.1"}}
	if len(row.supportedGames("")) != 1 || len(row.supportedGames("1.20.1")) != 0 {
		t.Fatal("Quilt release filters")
	}
	data := modArchive(t, "modrinth.index.json", `{"formatVersion":1,"game":"minecraft","name":"Quilt test","dependencies":{"minecraft":"1.21.1","quilt-loader":"0.27.1"},"files":[{"path":"mods/test.jar","fileSize":1,"hashes":{"sha512":"`+strings.Repeat("a", 128)+`"},"downloads":["https://cdn.modrinth.com/data/Pack0123/versions/Ver12345/test.jar"]}]}`)
	file := filepath.Join(t.TempDir(), "quilt.mrpack")
	if err := os.WriteFile(file, data, 0600); err != nil {
		t.Fatal(err)
	}
	result, err := importModpack(file, packDownload{Games: row.GameVersions, Loaders: row.Loaders}, "Pack0123", "Ver12345", "1.21.1")
	if err != nil {
		t.Fatal(err)
	}
	p := result.(minecraft.Pack)
	if p.ClientCode() != "" || loaderLabel(p) != "Quilt" || p.Family() != "quilt" {
		t.Fatal(p)
	}
	a := &app{home: t.TempDir(), world: minecraft.World{ID: strings.Repeat("a", 16), Name: "World", Pack: p}}
	a.live = social.Room{Game: "Minecraft", Session: "run", Version: p.Game, Loader: p.Family(), LoaderVersion: p.Loader}
	if a.customMods(a.inviteRoom()) != filepath.Join(a.world.Directory(a.home), "mods") {
		t.Fatal("missing Quilt mods")
	}
	a.live.Loader = "fabric"
	if a.customMods(a.inviteRoom()) != "" {
		t.Fatal("wrong loader received Quilt mods")
	}
}
