package minecraft

import (
	"archive/zip"
	"bytes"
	"context"
	"crypto/sha512"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"testing"
)

// Opt in with the unmodified Ultimate Vanilla+ 26.4.1.2 download. This runs the
// production staging path in a temporary world, never Java or a mod entry point.
func TestStageUltimateVanilla(t *testing.T) {
	file := os.Getenv("HARBOR_ULTIMATE_VANILLA")
	if file == "" {
		t.Skip("set HARBOR_ULTIMATE_VANILLA to the 6aL9CY00 archive")
	}
	raw, err := os.ReadFile(file)
	if err != nil || fmt.Sprintf("%x", sha512.Sum512(raw)) != "bd26a4cfbf352346c991b6b624e41e488924f545ad114cf0e0abf5de93281777dddb387ddbe5caa77e916c1b08858566f199b40976addf974f97dc5a4bd128f4" {
		t.Fatal("Wrong archive")
	}
	p, err := Import(file)
	if err != nil {
		t.Fatal(err)
	}
	if p.Game != "26.4.1" || p.Loader != "0.20.1" || len(p.Mods) != 75 || !p.ServerDefaults {
		t.Fatal("unexpected pack metadata")
	}
	dir := t.TempDir()
	if err := preparePack(context.Background(), dir, p); err != nil {
		t.Fatal(err)
	}
	folder := filepath.Join(dir, "mods")
	files, e := os.ReadDir(folder)
	if e != nil || len(files) != 74 {
		t.Fatalf("staged %d server mods: %v", len(files), e)
	}
	for _, m := range p.Mods {
		_, ok := verifiedLocal(folder, m.SHA512[:32]+".jar", m)
		if ok == bytes.Contains([]byte(m.URL), []byte("/E0SdeAoH/")) {
			t.Fatal("wrong side for", m.URL)
		}
	}
	t.Log("Verified 74 Fabric server mods and skipped disabled and client files")
	before := downloader
	defer func() { downloader = before }()
	downloader = &http.Client{Transport: offlineTransport{}}
	if err := preparePack(context.Background(), dir, p); err != nil {
		t.Fatalf("second preparation should work offline: %v", err)
	}
}

func TestImportClientAssets(t *testing.T) {
	mod := Presets()[1].Mods[0]
	testPack := func(extra []string, side string, withMod bool) (Pack, error) {
		out := filepath.Join(t.TempDir(), "example.mrpack")
		file, err := os.Create(out)
		if err != nil {
			t.Fatal(err)
		}
		z := zip.NewWriter(file)
		manifest, _ := z.Create("modrinth.index.json")
		files := []any{
			map[string]any{"path": "resourcepacks/lighting.zip", "env": map[string]string{"server": "required"}},
			map[string]any{"path": "shaderpacks/bright.zip"},
			map[string]any{"path": "mods/optional.jar.disabled", "env": map[string]string{"server": "required"}},
		}
		if withMod {
			files = append(files, map[string]any{"path": "mods/enabled.jar", "env": map[string]string{"server": side}, "fileSize": mod.Size, "downloads": []string{mod.URL}, "hashes": map[string]string{"sha512": mod.SHA512}})
		}
		if err = json.NewEncoder(manifest).Encode(map[string]any{"formatVersion": 1, "game": "minecraft", "name": "Test", "dependencies": map[string]string{"minecraft": "26.4.1", "fabric-loader": "0.20.1"}, "files": files}); err != nil {
			t.Fatal(err)
		}
		for _, n := range extra {
			if _, err := z.Create(n); err != nil {
				t.Fatal(err)
			}
		}
		if z.Close() != nil || file.Close() != nil {
			t.Fatal("write failed")
		}
		return Import(out)
	}
	p, err := testPack([]string{"overrides/config/gui.json5", "overrides/shaderpacks/Test.zip.txt", "overrides/data/fabric_default_resource_packs.json", "overrides/options.txt"}, "required", true)
	if err != nil || len(p.Mods) != 1 || p.Mods[0] != mod || !p.ServerDefaults {
		t.Fatal(p, err)
	}
	p, err = testPack(nil, "unsupported", true)
	if err != nil || len(p.Mods) != 0 || p.Loader != "" {
		t.Fatal(p, err)
	}
	for _, bad := range []string{"overrides/config/../../x.txt", "overrides/mods/extra.jar", "overrides/server.properties", "server-overrides/config/mod.json", "overrides/config/run.bat", "modrinth.index.json", "overrides/world/level.dat", "overrides/datapacks/new.zip"} {
		if _, err = testPack([]string{bad}, "required", true); err == nil {
			t.Fatal("accepted", bad)
		}
	}
	if _, err = testPack(nil, "wrong", true); err == nil {
		t.Fatal("bad side")
	}
	if _, err = testPack(nil, "required", false); err == nil {
		t.Fatal("empty pack")
	}
}

func TestCDNVersionComponents(t *testing.T) {
	for _, example := range []struct {
		version string
		ok      bool
	}{
		{"6aL9CY00", true}, {"1.1.1%2B1.17", true}, {"1.1.1+1.17", true}, {"1.1.1", true}, {"..", false}, {"1.1%252B1.17", false}, {"1%2F2", false}, {"1.0%0d", false}, {"1.0%2B../", false}, {"1.0?url=x", false},
	} {
		url := "https://cdn.modrinth.com/data/sGmHWmeL/versions/" + example.version + "/mixintrace-1.1.1%2B1.17.jar"
		if validURL(url) != example.ok {
			t.Error(example)
		}
	}
}

type offlineTransport struct{}

func (offlineTransport) RoundTrip(r *http.Request) (*http.Response, error) {
	return nil, fmt.Errorf("unexpected download from %s", r.URL.Host)
}

func TestPlayerPanoramas(t *testing.T) {
	for name, want := range map[string]bool{
		"overrides/credits.txt":                                   true,
		"overrides/mods/.panorama/day/screenshots/panorama_0.png": true,
		"overrides/mods/.panorama/day/panorama_name.txt":          true,
		"overrides/mods/.panorama/day/evil.jar":                   false,
		"overrides/mods/mod.jar":                                  false,
		"overrides/credits.txt.exe":                               false,
	} {
		if ignorableExtra(name) != want {
			t.Error(name)
		}
	}
}
