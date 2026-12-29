package minecraft

import (
	"context"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

func TestLoaderLimits(t *testing.T) {
	if SupportsLoader("1.20.1", "fabric") || !SupportsLoader("1.20.1", "forge") || SupportsLoader("1.20.1", "neoforge") || SupportsRelease("DrK7FwQ7", "Mp1gCapq") {
		t.Fatal("mixed loaders")
	}
	p := Presets()[1]
	p.LoaderFamily = "forge"
	if p.validate() == nil || p.loaderRelease() != nil {
		t.Fatal("cross-loader fallback")
	}
	p.Loader = "47.2.17"
	p.Game = "1.20.1"
	if p.loaderRelease() == nil || strings.Contains(p.loaderRelease().argPath(), "..") {
		t.Fatal("no launch arguments")
	}
	p.Loader = "47.2.17 -Dextra"
	if p.validate() == nil {
		t.Fatal("unapproved installer")
	}
	dir := t.TempDir()
	if e := os.Mkdir(filepath.Join(dir, "libraries"), 0700); e != nil {
		t.Fatal(e)
	}
	if e := loaders[0].install(context.Background(), dir, ""); e == nil {
		t.Fatal("accepted partial install")
	}
}

func TestCrazyCraftImport(t *testing.T) {
	if Vanilla("1.16.5").validate() == nil || SupportsLoader("1.16.5", "fabric") {
		t.Fatal("legacy Minecraft must use the pinned Forge release")
	}
	if PackLimit("XwZZEnUI", "3GU7BA0G") != crazySize || PackLimit("XwZZEnUI", "another1") != HostingPackLimit {
		t.Fatal("the larger hosting limit must be release-specific")
	}
	file := os.Getenv("GH_CRAZY_CRAFT_ARCHIVE")
	if file == "" {
		t.Skip("set GH_CRAZY_CRAFT_ARCHIVE to the original Modrinth file")
	}
	p, err := Import(file)
	if err != nil {
		t.Fatal(err)
	}
	if p.Name != "Crazy Craft 5.0 (Chaos Edition)" || p.SyncCode != crazyCode || len(p.Mods) != 132 {
		t.Fatalf("wrong Crazy Craft plan: %q, %d mods", p.Name, len(p.Mods))
	}
	embeddedCount := 0
	for _, mod := range p.Mods {
		if strings.HasPrefix(mod.URL, embedded) {
			embeddedCount++
		}
	}
	if embeddedCount != 54 {
		t.Fatalf("got %d embedded mods", embeddedCount)
	}
}
func TestWindowsLoaderSetup(t *testing.T) {
	if runtime.GOOS != "windows" || os.Getenv("GH_LOADER_LIVE") == "" {
		t.Skip("opt-in official installer test, no game or mods run")
	}
	for _, r := range loaders {
		t.Run(r.family+"-"+r.version, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(context.Background(), 8*time.Minute)
			defer cancel()
			files, e := filepath.Glob(filepath.Join(os.Getenv("GH_LOADER_LIVE"), "Game-Harbor-"+r.project+"-*", r.project+"-"+r.release+".mrpack"))
			if e == nil && len(files) == 0 && r.game == "1.16.5" {
				t.Skip("optional Crazy Craft archive is unavailable")
			}
			if e != nil || len(files) == 0 {
				t.Fatal("missing QA fixture", e)
			}
			p, e := Import(files[0])
			if e != nil {
				t.Fatal(e)
			}
			want := map[string]int{"3GU7BA0G": 132, "rQYtNAVI": 65, "Mp1gCapq": 10}
			if p.Family() != r.family || p.Loader != r.version || p.Name != r.title || p.ClientCode() == "" || len(p.Mods) != want[r.release] {
				t.Fatal("incorrect server pack", p.Name, p.Game, p.Loader, len(p.Mods))
			}
			home := t.TempDir()
			if e := SaveDownloadedPack(home, p); e != nil {
				t.Fatal(e)
			}
			shelf, e := DownloadedPacks(home)
			if e != nil || len(shelf) != 1 {
				t.Fatal(e)
			}
			world, e := Create(home, "First world", shelf[0])
			if e != nil {
				t.Fatal(e)
			}
			dir := world.directory(home)
			rel, _ := FindRelease(p.Game)
			java, e := prepareJava(ctx, home, rel.Java, func(string) {})
			if e != nil {
				t.Fatal(e)
			}
			same, e := prepareJava(ctx, home, rel.Java, func(string) {})
			if e != nil || same != java {
				t.Fatal("JRE reuse", e)
			}
			if e = r.install(ctx, dir, java); e != nil {
				if log, err := os.ReadFile(filepath.Join(dir, "forge-installer.log")); err == nil {
					t.Logf("Installer output: %s", log[max(0, len(log)-4096):])
				}
				t.Fatal(e)
			}
			if e = preparePack(ctx, dir, p); e != nil {
				t.Fatal(e)
			}
			if e = r.install(ctx, dir, java); e != nil {
				t.Fatal(e)
			}
			if e = preparePack(ctx, dir, p); e != nil {
				t.Fatal(e)
			}
			if e = os.WriteFile(filepath.Join(dir, r.argPath()), []byte("unexpected"), 0600); e != nil {
				t.Fatal(e)
			}
			if e = r.install(ctx, dir, java); e == nil {
				t.Fatal("edited loader allowed")
			}
			t.Logf("Fresh Java %d, official %s %s, %d server files, verified restart preparation", rel.Java, r.family, r.version, len(p.Mods))
		})
	}
}
