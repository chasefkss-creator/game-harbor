package packhub

import (
	"encoding/json"
	"fmt"
	"path/filepath"
	"strings"
	"testing"
)

func TestVanillaOverhaulCompat(t *testing.T) {
	const (
		plugin   = "mods/LaunchCompat164.jar"
		peaceful = "config/wuppy29_peacefulpack.cfg"
		slime    = "config/wuppy29_slimedungeon.cfg"
		original = "general {\r\n    B:\"Check Updates\"=true\r\n    B:changeWeb=true\r\n}\r\n"
		disabled = "general {\r\n    B:\"Check Updates\"=false\r\n    B:changeWeb=true\r\n}\r\n"
	)
	for _, tc := range []struct {
		name, pack, version, game, forge string
		compat                           bool
	}{
		{"tested release", "VanillaOverhaul", "1.1.5b", "1.6.4", "9.11.1.965", true},
		{"other pack", "Other", "1.1.5b", "1.6.4", "9.11.1.965", false},
		{"other release", "VanillaOverhaul", "1.1.5", "1.6.4", "9.11.1.965", false},
		{"other game", "VanillaOverhaul", "1.1.5b", "1.6.2", "9.11.1.965", false},
		{"other loader", "VanillaOverhaul", "1.1.5b", "1.6.4", "9.11.1.964", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			base := atlBase + "packs/" + tc.pack + "/versions/" + tc.version + "/"
			c := adapterRoutes{
				atlTestIndexURL:       fmt.Sprintf(`[{"name":%q,"type":"public","versions":[{"version":%q}]}]`, tc.pack, tc.version),
				base + "Configs.json": fmt.Sprintf(`{"minecraft":%q,"mods":[{"type":"forge","version":%q}]}`, tc.game, tc.forge),
				base + "Configs.zip":  adapterZip(t, peaceful, original, slime, original, "config/unrelated.cfg", original),
			}.client()
			p, err := ATLauncher(c).Resolve(t.Context(), tc.pack, tc.version)
			if err != nil {
				t.Fatal(err)
			}
			review, err := assess("atlauncher", tc.pack, tc.version, p)
			if err != nil {
				t.Fatal(err)
			}
			warnings := strings.Join(review.Warnings, " ")
			if strings.Contains(warnings, plugin) != tc.compat {
				t.Fatal(warnings)
			}
			root := t.TempDir()
			id, err := c.install(t.Context(), p, Request{Target: "Legacy"}, root, func() error { return nil }, nil)
			if err != nil {
				t.Fatal(err)
			}
			metadata := installContents(t, filepath.Join(root, id, "mmc-pack.json"))
			if strings.Contains(metadata, "org.lwjgl") != tc.compat {
				t.Fatal(metadata)
			}
			for _, path := range []string{peaceful, slime, "config/unrelated.cfg"} {
				f := adapterFind(t, p, path)
				want := original
				if tc.compat && path != "config/unrelated.cfg" {
					want = disabled
					if !strings.Contains(warnings, path) {
						t.Fatal(warnings)
					}
				}
				if string(f.Data) != want || int64(len(f.Data)) != f.Size || adapterVerify(f.Data, f.Hash) != nil {
					t.Errorf("bad setting or checksum in %s", path)
				}
			}
			if !tc.compat {
				if len(p.Files) != 3 {
					t.Fatal("added compatibility files to an unrelated release")
				}
				return
			}
			jar := adapterFind(t, p, plugin)
			if jar.Optional || jar.Hash != "a78f8d8c6981977c7752006806022d50aa548ac3f26bbafc611e1dc81a5fadd7" || adapterVerify(jar.Data, jar.Hash) != nil {
				t.Fatal("unexpected compatibility plugin")
			}
			var pack struct {
				Components []struct {
					UID, Version   string
					DependencyOnly bool
					CachedRequires []struct{ UID, Suggests string }
				}
			}
			if err := json.Unmarshal([]byte(metadata), &pack); err != nil {
				t.Fatal(err)
			}
			parts := pack.Components
			if len(parts) != 3 || parts[0].UID != "org.lwjgl" || parts[0].Version != "2.9.4-nightly-20150209" || !parts[0].DependencyOnly ||
				parts[1].UID != "net.minecraft" || len(parts[1].CachedRequires) != 1 || parts[1].CachedRequires[0].UID != "org.lwjgl" ||
				parts[1].CachedRequires[0].Suggests != parts[0].Version || parts[2].UID != "net.minecraftforge" {
				t.Fatal(metadata)
			}
		})
	}
}

func TestVanillaOverhaulRejectsChangedFiles(t *testing.T) {
	const key = `B:"Check Updates"=true`
	for _, tc := range []struct {
		name, setting string
		collision     bool
	}{
		{"wrong key", `# B:"Check Updates"=true`, false},
		{"duplicate key", key + "\n" + key, false},
		{"existing plugin", key, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var files adapterFiles
			files.add(File{Path: "config/wuppy29_peacefulpack.cfg", Data: []byte(tc.setting)})
			files.add(File{Path: "config/wuppy29_slimedungeon.cfg", Data: []byte(key)})
			if tc.collision {
				files.add(File{Path: "mods/launchcompat164.JAR", Data: []byte("provider")})
			}
			if err := addVanillaOverhaulCompat(&files); err == nil {
				t.Fatal("unexpected provider files accepted")
			}
		})
	}
}
