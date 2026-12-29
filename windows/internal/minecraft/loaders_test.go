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
func TestWindowsLoaderSetup(t *testing.T) {
	if runtime.GOOS != "windows" || os.Getenv("GH_LOADER_LIVE") == "" {
		t.Skip("opt-in official installer test, no game or mods run")
	}
	for i, r := range loaders {
		t.Run(r.family, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(context.Background(), 8*time.Minute)
			defer cancel()
			files, e := filepath.Glob(filepath.Join(os.Getenv("GH_LOADER_LIVE"), "Game-Harbor-"+r.project+"-*", r.project+"-"+r.release+".mrpack"))
			if e != nil || len(files) == 0 {
				t.Fatal("missing QA fixture", e)
			}
			p, e := Import(files[0])
			if e != nil {
				t.Fatal(e)
			}
			if p.Family() != r.family || p.Loader != r.version || p.Name != r.title || p.ClientCode() == "" || len(p.Mods) != []int{65, 10}[i] {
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
			java, clean, e := managedJava(ctx, home, rel.Java)
			if e != nil {
				t.Fatal(e)
			}
			defer clean()
			same, done, e := managedJava(ctx, home, rel.Java)
			if e != nil || same != java {
				t.Fatal("JRE reuse", e)
			}
			defer done()
			if e = r.install(ctx, dir, java); e != nil {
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
