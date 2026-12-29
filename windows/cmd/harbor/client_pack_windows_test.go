package main

import (
	"context"
	"gameharbor/windows/internal/minecraft"
	"net"
	"os"
	"reflect"
	"strings"
	"testing"
	"time"
)

func TestClientPackManifest(t *testing.T) {
	path := t.TempDir() + "/test.mrpack"
	if err := os.WriteFile(path, modArchive(t, "modrinth.index.json", `{"formatVersion":1,"game":"minecraft","name":"Test","dependencies":{"minecraft":"26.4.1","fabric-loader":"0.20.1"}}`), 0600); err != nil {
		t.Fatal(err)
	}
	f := packDownload{VanillaClient: true, Games: []string{"26.4.1"}, Loaders: []string{"fabric"}}
	v, err := importModpack(path, f, "dbISuLXJ", "vexk1awM", "")
	if err != nil {
		t.Fatal(err)
	}
	p := v.(minecraft.Pack)
	if p.Game != "26.4.1" || p.Loader != "" || len(p.Mods) != 0 || p.ClientRelease != "dbISuLXJ.vexk1awM" {
		t.Fatal(p)
	}
	if _, err = importModpack(path, f, "dbISuLXJ", "vexk1awM", "26.3"); err == nil {
		t.Fatal("accepted wrong version")
	}
}

func TestSavedClientLive(t *testing.T) {
	dir := os.Getenv("GH_PACK18_DOWNLOADS")
	if dir == "" {
		t.Skip()
	}
	old := modDownloads
	modDownloads = func() (string, error) { return dir, nil }
	defer func() { modDownloads = old }()
	ctx := context.Background()
	files, e := savedModpacks(ctx)
	if e != nil {
		t.Fatal(e)
	}
	var light, crazy savedPack
	for _, f := range files.(map[string]any)["files"].([]savedPack) {
		if f.Version == "vexk1awM" {
			light = f
		}
		if f.Version == "3GU7BA0G" {
			crazy = f
		}
	}
	t.Log(light, crazy)
	if light.ID == "" || light.Reason != "" || !strings.Contains(crazy.Reason, "1.16.5") || !strings.Contains(crazy.Reason, "forge 36.2.39") || !strings.Contains(crazy.Reason, "64 MiB") {
		t.Fatal("incorrect saved pack options")
	}
	v, e := recoverPack(ctx, light.ID, light.Project, light.Version)
	if e != nil {
		t.Fatal(e)
	}
	fresh, e := downloadModpack(ctx, light.Project, light.Version, "")
	if e != nil || !reflect.DeepEqual(v, fresh) {
		t.Fatal(v, fresh, e)
	}
	p := v.(minecraft.Pack)
	root := t.TempDir()
	if e = minecraft.SaveDownloadedPack(root, p); e != nil {
		t.Fatal(e)
	}
	packs, e := minecraft.DownloadedPacks(root)
	if e != nil || len(packs) != 1 || !reflect.DeepEqual(packs[0], p) || p.Game != "26.4.1" || p.ClientRelease == "" {
		t.Fatal(packs, e)
	}
	addr := os.Getenv("GH_TEST_ADDRESS")
	if addr == "" {
		return
	}
	world, e := minecraft.Create(root, "Light Craft QA", packs[0])
	if e != nil {
		t.Fatal(e)
	}
	l, e := net.Listen("tcp4", addr+":0")
	if e != nil {
		t.Fatal(e)
	}
	port := l.Addr().(*net.TCPAddr).Port
	l.Close()
	h := minecraft.New()
	if e = h.Start(minecraft.Launch{World: world, DataDirectory: root, Address: addr, Java: os.Getenv("GH_TEST_JAVA"), Port: port, Name: "Preview QA", Players: []string{"PapaBoofC"}}); e != nil {
		t.Fatal(e)
	}
	defer func() {
		h.Stop()
		c, cancel := context.WithTimeout(ctx, 30*time.Second)
		defer cancel()
		if err := h.Wait(c); err != nil {
			t.Error(err)
		}
	}()
	last := ""
	for i := 0; i < 150; i++ {
		st := h.Status()
		if last != st.Message {
			t.Log(st)
			last = st.Message
		}
		switch st.State {
		case "running":
			return
		case "stopped", "failed", "error":
			t.Fatal(st)
		}
		time.Sleep(time.Second)
	}
	t.Fatal(h.Status())
}

func TestMoreFabricPacksLive(t *testing.T) {
	if os.Getenv("GH_MODRINTH_LIVE_TEST") != "1" {
		t.Skip()
	}
	useTempPackDownloads(t)
	for _, item := range []struct{ title, project, version, game string }{
		{"Optimized fps", "aOOJ2mte", "8XdrDClc", "26.4.1"},
		{"Vanilla Perfected", "1ocGzRHv", "IFYAmjXO", "26.3"},
		{"Adrenaline", "BYN9yKrV", "piNn0bLC", "26.4.1"},
		{"Cobblemon", "5FFgwNNP", "YQpPe5Iu", "1.21.1"},
	} {
		t.Run(item.title, func(t *testing.T) {
			a := &app{home: t.TempDir(), packs: []minecraft.Pack{minecraft.Vanilla("")}}
			q := modRequest{Project: item.project, Version: item.version}
			res, err := runMods(t, a, "search", modRequest{Query: item.title})
			if err != nil {
				t.Fatal(err)
			}
			found := false
			for _, raw := range res["results"].([]any) {
				if raw.(map[string]any)["project"] == item.project {
					found = true
				}
			}
			if !found {
				t.Fatal("missing search result")
			}
			if item.project == "aOOJ2mte" {
				if _, err = runMods(t, a, "import", q); err == nil || !strings.Contains(err.Error(), "neoforge") || len(a.packs) != 1 {
					t.Fatal("unreviewed release accepted", err)
				}
				return
			}
			if item.project == "5FFgwNNP" {
				rows, err := runMods(t, a, "versions", q)
				if err != nil {
					t.Fatal(err)
				}
				for _, raw := range rows["versions"].([]any) {
					row := raw.(map[string]any)
					if row["version"] == item.version && row["oversize"] == true {
						if _, err = runMods(t, a, "import", q); err == nil || !strings.Contains(err.Error(), "64 MiB") || len(a.packs) != 1 {
							t.Fatal("oversize pack accepted", err)
						}
						t.Log("96.2 MiB archive flagged before download and blocked from hosting")
						return
					}
				}
				t.Fatal("oversize release missing its warning")
			}
			if _, err = runMods(t, a, "import", q); err != nil {
				t.Fatal(err)
			}
			saved, err := minecraft.DownloadedPacks(a.home)
			if err != nil || len(saved) != 1 || saved[0].Game != item.game {
				t.Fatal("missing or incorrect saved version", err)
			}
			world, err := minecraft.Create(t.TempDir(), "Pack QA", saved[0])
			if err != nil {
				t.Fatal(err)
			}
			t.Log(world.Pack.Name, world.Pack.Game, len(world.Pack.Mods))
		})
	}
}
