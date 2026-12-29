package main

import (
	"fmt"
	"gameharbor/windows/internal/minecraft"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func useTempPackDownloads(t *testing.T) string {
	dir := t.TempDir()
	old := modDownloads
	modDownloads = func() (string, error) { return dir, nil }
	t.Cleanup(func() { modDownloads = old })
	return dir
}

func TestModrinthSavedFiles(t *testing.T) {
	dir := useTempPackDownloads(t)
	a := &app{}
	for _, v := range []struct {
		project, version, game, family, loader string
		allowed                                bool
	}{
		{"DrK7FwQ7", "rQYtNAVI", "1.20.1", "forge", "47.2.17", true},
		{"XwZZEnUI", "3GU7BA0G", "1.16.5", "forge", "36.2.39", true},
		{"lO7bEBIc", "Mp1gCapq", "1.21.1", "neoforge", "21.1.90", true},
		{"lO7bEBIc", "XXXXXXXX", "1.21.1", "neoforge", "21.1.90", false},
		{"IiVeusYY", "oGMvaNza", "1.20.1", "forge", "47.2.17", false},
	} {
		row := modrinthRelease{ID: v.version, ProjectID: v.project, Loaders: []string{v.family}, GameVersions: []string{v.game}}
		if got := len(row.supportedGames("")) > 0; got != v.allowed {
			t.Fatalf("eligibility %v: %v", v, got)
		}
		folder, err := os.MkdirTemp(dir, "Game-Harbor-"+v.project+"-")
		if err != nil {
			t.Fatal(err)
		}
		data := modArchive(t, "modrinth.index.json", fmt.Sprintf(`{"name":"Local","dependencies":{"minecraft":%q,%q:%q}}`, v.game, v.family, v.loader))
		if err = os.WriteFile(filepath.Join(folder, v.project+"-"+v.version+".mrpack"), data, 0600); err != nil {
			t.Fatal(err)
		}
	}
	results, err := runMods(t, a, "saved", modRequest{})
	if err != nil {
		t.Fatal(err)
	}
	files := results["files"].([]any)
	if len(files) != 5 || len(a.packs) != 0 {
		t.Fatal(results)
	}
	for _, v := range files {
		f := v.(map[string]any)
		title := minecraft.ReleaseTitle(f["Project"].(string), f["Version"].(string))
		if title != "" && (f["Name"] != title || f["Reason"] != "") || title == "" && f["Reason"] == "" {
			t.Fatal(f)
		}
	}
	for _, id := range []string{"../Game-Harbor-DrK7FwQ7-34", "Game-Harbor-DrK7FwQ7-1234/..", "Game-Harbor-XXXXXXXX-1234", "Game-Harbor-DrK7FwQ7-1234:stream"} {
		if _, err = runMods(t, a, "recover", modRequest{Project: "DrK7FwQ7", Version: "rQYtNAVI", ID: id}); err == nil {
			t.Fatal("invalid folder", id)
		}
	}
}

func TestModrinthMagicLive(t *testing.T) {
	if os.Getenv("GH_MODRINTH_LIVE_TEST") != "1" {
		t.Skip("opt-in Modrinth release verification")
	}
	useTempPackDownloads(t)
	a := &app{home: t.TempDir(), packs: []minecraft.Pack{minecraft.Vanilla("")}}
	for _, v := range []struct{ project, version, game, family, loader string }{
		{"DrK7FwQ7", "rQYtNAVI", "1.20.1", "forge", "47.2.17"},
		{"lO7bEBIc", "Mp1gCapq", "1.21.1", "neoforge", "21.1.90"},
	} {
		q := modRequest{Project: v.project, Version: v.version}
		result, err := runMods(t, a, "versions", q)
		if err != nil {
			t.Fatal(err)
		}
		var best string
		for _, raw := range result["versions"].([]any) {
			r := raw.(map[string]any)
			if r["supported"] == true && r["clientOnly"] == false && r["oversize"] == false {
				best = r["version"].(string)
				break
			}
		}
		if best != v.version {
			t.Fatal("preferred version", best, v.version)
		}
		saved, err := runMods(t, a, "download", q)
		if err != nil {
			t.Fatal(err)
		}
		path := saved["path"].(string)
		q.ID = filepath.Base(filepath.Dir(path))
		n := len(a.packs)
		for _, action := range []string{"recover", "import"} {
			if _, err = runMods(t, a, action, q); err != nil {
				t.Fatalf("%s %s: %v", v.project, action, err)
			}
			if len(a.packs) != n+1 {
				t.Fatalf("%s: %d instead of %d packs", action, len(a.packs), n+1)
			}
			p := a.packs[n]
			if p.Family() != v.family || p.Loader != v.loader || p.Game != v.game || !strings.Contains(p.Name, minecraft.ReleaseTitle(v.project, v.version)) || !strings.HasPrefix(p.SyncCode, strings.Join([]string{"GH1", v.project, v.version, v.game, v.loader, ""}, ".")) || len(p.Mods) == 0 {
				t.Fatalf("wrong pack %s %s %s %s", p.Name, p.Game, p.Family(), p.Loader)
			}
			t.Log(action, p.Name, p.Game, p.Family(), p.Loader, len(p.Mods))
		}
		data, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		data[len(data)/2] ^= 1
		if err = os.WriteFile(path, data, 0600); err != nil {
			t.Fatal(err)
		}
		if _, err = runMods(t, a, "recover", q); err == nil || !strings.Contains(err.Error(), "did not match") {
			t.Fatal("tampered file", err)
		}
	}
	shelf, err := minecraft.DownloadedPacks(a.home)
	if err != nil || len(shelf) != 2 {
		t.Fatal("persistence", err, len(shelf))
	}
}
