package minecraft

import (
	"archive/zip"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestPresetsAndLibrary(t *testing.T) {
	home := t.TempDir()
	if err := os.Mkdir(filepath.Join(home, "minecraft-"+Version), 0700); err != nil {
		t.Fatal(err)
	}
	for _, p := range append(Presets(), Vanilla("1.21.4")) {
		w, err := Create(home, "Sunday", p)
		if err != nil {
			t.Fatal(err)
		}
		if w.directory(home) == filepath.Join(home, "minecraft-"+Version) {
			t.Fatal("legacy directory reused")
		}
		w.Players = []string{"Alex"}
		if err := w.Store(home); err != nil {
			t.Fatal(err)
		}
	}
	worlds, err := Library(home)
	if err != nil || len(worlds) != 4 {
		t.Fatal(worlds, err)
	}
	for _, w := range worlds {
		if w.ID != oldID && len(w.Players) != 1 {
			t.Fatal(w)
		}
	}
	if _, err := Create(home, "Bad", Vanilla("../world")); err == nil {
		t.Fatal("invalid version")
	}
	if _, err := Players("Alex,\nstop\nfoo"); err == nil {
		t.Fatal("bad name")
	}
	for _, r := range Releases {
		if (r.Java < 21 && (r.Version != "1.20.1" || r.Java != 17)) || r.Size < 1 || len(r.Object) != 40 {
			t.Fatal(r)
		}
	}
}

func TestImportFabric(t *testing.T) {
	mod := Presets()[1].Mods[0]
	export := func(link string, override bool) (Pack, error) {
		path := filepath.Join(t.TempDir(), "pack.mrpack")
		f, e := os.Create(path)
		if e != nil {
			t.Fatal(e)
		}
		z := zip.NewWriter(f)
		w, _ := z.Create("modrinth.index.json")
		e = json.NewEncoder(w).Encode(map[string]any{"formatVersion": 1, "name": "A pack", "game": "minecraft", "dependencies": map[string]string{"minecraft": "26.3", "fabric-loader": "0.20.1"}, "files": []any{
			map[string]any{"env": map[string]string{"server": "unsupported"}, "path": "mods/client.jar"},
			map[string]any{"path": "mods/test.jar", "fileSize": mod.Size, "downloads": []string{link}, "hashes": map[string]string{"sha512": mod.SHA512}},
		}})
		if e != nil {
			t.Fatal(e)
		}
		if override {
			z.Create("overrides/config/server.conf")
		}
		if z.Close() != nil || f.Close() != nil {
			t.Fatal("archive failed")
		}
		return Import(path)
	}
	p, err := export(mod.URL, false)
	if err != nil || p.Game != "26.3" || p.Loader != "0.20.1" || len(p.Mods) != 1 || p.Mods[0] != mod {
		t.Fatal(p, err)
	}
	for _, u := range []string{"https://example.org/mod.jar", strings.Replace(mod.URL, "lithium", "%2flithium", 1)} {
		if _, err := export(u, false); err == nil {
			t.Fatal("accepted unapproved URL")
		}
	}
	if _, err := export(mod.URL, true); err == nil {
		t.Fatal("ignored server overrides")
	}
}

func TestOfficialDownloads(t *testing.T) {
	if os.Getenv("GAME_HARBOR_DOWNLOAD_TEST") != "1" {
		t.Skip("opt-in check of published files")
	}
	dir := t.TempDir()
	p := Presets()[1]
	if err := preparePack(context.Background(), dir, p); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(filepath.Join(dir, "fabric.jar"))
	if err != nil {
		t.Fatal(err)
	}
	p.Game = "1.21.4"
	if verifyFabric(data, p) {
		t.Fatal("accepted wrong game")
	}
}
