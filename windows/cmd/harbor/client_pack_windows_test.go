package main

import (
	"context"
	"gameharbor/windows/internal/minecraft"
	"net"
	"os"
	"path/filepath"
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
	if light.ID == "" || light.Reason != "" || crazy.ID == "" || crazy.Game != "1.16.5" || crazy.Loader != "forge 36.2.39" || crazy.Reason != "" {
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
	addr, player := os.Getenv("GH_TEST_ADDRESS"), os.Getenv("GH_TEST_PLAYER")
	if addr == "" || player == "" {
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
	if e = h.Start(minecraft.Launch{World: world, DataDirectory: root, Address: addr, Java: os.Getenv("GH_TEST_JAVA"), Port: port, Name: "Preview QA", Players: []string{player}}); e != nil {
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

func TestSavedCrazyCraftHostLive(t *testing.T) {
	downloads, addr, player := os.Getenv("GH_PACK18_DOWNLOADS"), os.Getenv("GH_TEST_ADDRESS"), os.Getenv("GH_TEST_PLAYER")
	if downloads == "" || addr == "" || player == "" {
		t.Skip("set GH_PACK18_DOWNLOADS, GH_TEST_ADDRESS and GH_TEST_PLAYER for a disposable LAN host")
	}
	old := modDownloads
	modDownloads = func() (string, error) { return downloads, nil }
	t.Cleanup(func() { modDownloads = old })
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
	defer cancel()
	list, err := savedModpacks(ctx)
	if err != nil {
		t.Fatal(err)
	}
	var selected savedPack
	for _, row := range list.(map[string]any)["files"].([]savedPack) {
		if row.Project == "XwZZEnUI" && row.Version == "3GU7BA0G" && row.Reason == "" {
			selected = row
			break
		}
	}
	if selected.ID == "" {
		t.Fatal("the saved Crazy Craft release is missing or ineligible")
	}
	result, err := recoverPack(ctx, selected.ID, selected.Project, selected.Version)
	if err != nil {
		t.Fatal(err)
	}
	p := result.(minecraft.Pack)
	if p.Game != "1.16.5" || p.Family() != "forge" || p.Loader != "36.2.39" || len(p.Mods) != 132 {
		t.Fatalf("unexpected host plan for %s, %s %s, %d mods", p.Game, p.Family(), p.Loader, len(p.Mods))
	}
	root := t.TempDir()
	if err := minecraft.SaveDownloadedPack(root, p); err != nil {
		t.Fatal(err)
	}
	packs, err := minecraft.DownloadedPacks(root)
	if err != nil || len(packs) != 1 || !reflect.DeepEqual(packs[0], p) {
		t.Fatal("could not reload the verified Crazy Craft plan", err)
	}
	world, err := minecraft.Create(root, "Crazy Craft QA", packs[0])
	if err != nil {
		t.Fatal(err)
	}
	listener, err := net.Listen("tcp4", net.JoinHostPort(addr, "0"))
	if err != nil {
		t.Fatal(err)
	}
	port := listener.Addr().(*net.TCPAddr).Port
	listener.Close()
	host := minecraft.New()
	if err := host.Start(minecraft.Launch{
		World: world, DataDirectory: root, Address: addr, Name: "Crazy Craft QA",
		Players: []string{player}, Port: port,
	}); err != nil {
		t.Fatal(err)
	}
	stop := func() {
		t.Helper()
		if err := host.Stop(); err != nil {
			t.Error(err)
		}
		stopCtx, done := context.WithTimeout(context.Background(), 90*time.Second)
		defer done()
		if err := host.Wait(stopCtx); err != nil {
			t.Error(err)
		}
	}
	defer stop()
	last := ""
	for deadline := time.Now().Add(12 * time.Minute); time.Now().Before(deadline); time.Sleep(time.Second) {
		s := host.Status()
		if s.Message != last {
			t.Logf("%s: %s", s.State, s.Message)
			last = s.Message
		}
		switch s.State {
		case "running":
			conn, err := net.DialTimeout("tcp4", s.Address, 3*time.Second)
			if err != nil {
				t.Fatal(err)
			}
			conn.Close()
			stop()
			if s = host.Status(); s.State != "stopped" {
				t.Fatal(s)
			}
			if _, err := os.Stat(filepath.Join(world.Directory(root), "world", "level.dat")); err != nil {
				t.Fatal("the stopped world did not save", err)
			}
			t.Log("Minecraft 1.16.5 with Forge 36.2.39 accepted TCP on the home network and saved the world on stop.")
			return
		case "stopped", "failed", "needs-attention":
			t.Fatal(s)
		}
	}
	t.Fatal(host.Status())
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
