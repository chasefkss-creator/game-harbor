package main

import (
	"bytes"
	"crypto/sha512"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"testing"
)

// Uses only public pinned inputs in temporary profiles. No game process starts.
func TestLiveUpdateCopies(t *testing.T) {
	if os.Getenv("GH_UPDATE_COPIES_LIVE") != "1" {
		t.Skip("opt-in public Modrinth downloads")
	}
	for _, tc := range []struct {
		family, uid, version, url, file, digest string
		size                                    int64
	}{
		{"forge", "net.minecraftforge.forge", "52.1.0", "https://cdn.modrinth.com/data/1bokaNcj/versions/mQXYBXgl/xaerominimap-forge-1.21.1-26.3.0.jar", "xaerominimap-forge-1.21.1-26.3.0.jar", "55a1ed6c296a039bd7a80417dbf1b430a48021ec29dad4a4146578fcb8c7987c9dd6229c5c581bdfefb5f86c8f8fbde49f2e0e29117d54b8dc88244be76b734a", 2180609},
		{"neoforge", "net.neoforged", "21.1.262", "https://cdn.modrinth.com/data/AANobbMI/versions/S3DUMfBo/sodium-neoforge-0.8.12%2Bmc1.21.1.jar", "sodium-neoforge-0.8.12+mc1.21.1.jar", "2a689e1b1e16acc790c011b42ec21958956207c3b49cb99cb5c006e639786adf1cc36559f9840e2c1d27485c00da9712d34020fa4279eb6810eaa54bf20b19b0", 1291418},
		{"quilt", "org.quiltmc.quilt-loader", "0.27.1", "https://cdn.modrinth.com/data/mOgUt4GM/versions/3ib3Uvvv/modmenu-11.0.2.jar", "modmenu-11.0.2.jar", "740c9845a8447efa481607d1a9879a4774c7610eb5bc4072ccb2b7ed9b2afc295f0db41abb608ab2cbf589b42578bcd054fb51f7f7257d3151d5d3a0adc0b6ab", 975323},
		{"fabric", "net.fabricmc.fabric-loader", "0.16.14", "https://cdn.modrinth.com/data/AANobbMI/versions/KIRFiWG4/sodium-fabric-0.8.12%2Bmc1.21.1.jar", "sodium-fabric-0.8.12+mc1.21.1.jar", "8afe411eec65a9f677611ed6390ce656e5a3572f9be473e5dca51ae882a9426a547cd2e8c793278577bb14c17e48158030b11753108926ef33698614bd94ed7f", 1573180},
	} {
		t.Run(tc.family, func(t *testing.T) {
			f := newPrismFixture(t)
			raw := fmt.Sprintf(`{"formatVersion":1,"components":[{"uid":"net.minecraft","version":"1.21.1"},{"uid":%q,"version":%q}]}`, tc.uid, tc.version)
			putPrism(t, filepath.Join(f.instance, "mmc-pack.json"), []byte(raw))
			if err := os.RemoveAll(f.mods); err != nil {
				t.Fatal(err)
			}
			var data bytes.Buffer
			if err := modTransfer(t.Context(), "Modrinth", "GET", tc.url, nil, tc.size, &data); err != nil {
				t.Fatal(err)
			}
			if int64(data.Len()) != tc.size || fmt.Sprintf("%x", sha512.Sum512(data.Bytes())) != tc.digest {
				t.Fatal("public fixture did not match")
			}
			putPrism(t, filepath.Join(f.mods, tc.file), data.Bytes())
			before := tree(t, f.instance)
			rev, ids := f.inspect(t)
			q := prismRequest{Instance: "Friends", Revision: rev, Confirm: true, IDs: []string{ids[tc.file]}}
			result, err := f.run(t, "updates", q)
			if err != nil || result["apply"] != true {
				t.Fatal(result, err)
			}
			q.Check = result["check"].(string)
			plan, err := f.run(t, "updateplan", q)
			if err != nil || plan["plan"] == nil {
				t.Fatal(plan, err)
			}
			created, err := f.run(t, "updatecopy", prismRequest{Instance: "Friends", Plan: plan["plan"].(string), Name: "Updated", Confirm: true})
			if err != nil {
				t.Fatal(err)
			}
			copyDir := filepath.Join(f.root, created["instance"].(string))
			if !maps.Equal(before, tree(t, f.instance)) {
				t.Fatal("original changed")
			}
			names := modNames(t, filepath.Join(copyDir, "minecraft", "mods"))
			if names == "" || names == tc.file {
				t.Fatal("missing update")
			}
			t.Log(names)
		})
	}
}
