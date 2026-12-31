package customsync

import (
	"archive/zip"
	"bytes"
	"crypto/sha512"
	"encoding/hex"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"gameharbor.local/pack-helper/packcheck"
)

func TestPrepareAndReviewLoaders(t *testing.T) {
	for _, v := range []struct{ game, loader, version, title, descriptor string }{
		{"1.21.1", "fabric", "0.16.14", "Custom Fabric pack", "fabric.mod.json"},
		{"1.20.1", "forge", "47.2.17", "Custom Forge pack", "META-INF/mods.toml"},
		{"1.21.1", "neoforge", "21.1.90", "Custom NeoForge pack", "META-INF/neoforge.mods.toml"},
		{"1.21.1", "quilt", "0.27.1", "Custom Quilt pack", "quilt.mod.json"},
		{"1.20.1", "fabric", "0.16.14", "Custom Fabric pack", "fabric.mod.json"},
	} {
		t.Run(v.loader+" "+v.game, func(t *testing.T) {
			dir := t.TempDir()
			var b bytes.Buffer
			z := zip.NewWriter(&b)
			w, err := z.Create(v.descriptor)
			if err != nil {
				t.Fatal(err)
			}
			if _, err = io.WriteString(w, "demo"); err != nil || z.Close() != nil {
				t.Fatal("fixture", err)
			}
			if err = os.WriteFile(filepath.Join(dir, "private.jar"), b.Bytes(), 0600); err != nil {
				t.Fatal(err)
			}
			files, err := Scan(t.Context(), dir)
			if err != nil {
				t.Fatal(err)
			}
			fake, initial := resolveFixture(t, 1)
			release := fake.versions[initial[0].SHA512]
			release["loaders"] = []string{v.loader}
			item := release["files"].([]map[string]any)[1]
			item["url"] = "https://cdn.modrinth.com/data/P0000000/versions/V0000000/mod-0.jar"
			item["size"] = files[0].Size
			item["hashes"] = map[string]string{"sha512": files[0].SHA512, "sha1": files[0].SHA1}
			fake.versions[files[0].SHA512] = release
			client := &http.Client{Transport: fake}

			pack, err := PrepareFor(t.Context(), client, dir, v.game, v.loader, v.version)
			if err != nil || pack.Required != 1 || !pack.Snapshot.Current() {
				t.Fatal(err)
			}
			digest, err := DigestFor(v.game, v.loader, v.version, pack.Manifest)
			if err != nil {
				t.Fatal(err)
			}
			info, err := ReviewFor(t.Context(), client, v.game, v.loader, v.version, pack.Manifest, digest)
			if err != nil {
				t.Fatal(err)
			}
			if info.Title != v.title || info.Loader != v.loader || info.LoaderVersion != v.version || (info.Fabric != "") != (v.loader == "fabric") || len(info.Files) != 1 {
				t.Fatalf("unexpected review %+v", info)
			}

			// The publisher must list this family. Another family is never assumed.
			release["loaders"] = []string{map[bool]string{true: "fabric", false: "quilt"}[v.loader == "quilt"]}
			if _, err = PrepareFor(t.Context(), client, dir, v.game, v.loader, v.version); err == nil {
				t.Fatal("prepared a mod for another loader")
			}
			if _, err = ReviewFor(t.Context(), client, v.game, v.loader, v.version, pack.Manifest, digest); err == nil {
				t.Fatal("reviewed a mod for another loader")
			}
		})
	}
}

func TestDigestBindsLoader(t *testing.T) {
	var entry packcheck.Entry
	entry.Hashes.SHA512, entry.Hashes.SHA1, entry.Size = strings.Repeat("a", 128), strings.Repeat("b", 40), 1
	manifest := encode([]packcheck.Entry{entry})

	// Preview 28 Fabric invitations and receipts depend on this exact form.
	sum := sha512.Sum512([]byte("Game Harbor custom Fabric v1\x001.21.1\x000.16.14\x00" + manifest))
	fabric, err := DigestFor("1.21.1", "fabric", "0.16.14", manifest)
	if old, e := Digest("1.21.1", "0.16.14", manifest); err != nil || e != nil || old != fabric || fabric != hex.EncodeToString(sum[:]) {
		t.Fatal("Fabric digest changed", err, e)
	}
	seen := map[string]bool{fabric: true}
	for _, v := range [][3]string{{"1.20.1", "forge", "47.2.17"}, {"1.20.1", "forge", "47.2.18"}, {"1.21.1", "neoforge", "21.1.90"}, {"1.21.1", "neoforge", "21.1.91"}, {"1.21.1", "quilt", "0.16.14"}} {
		digest, err := DigestFor(v[0], v[1], v[2], manifest)
		if err != nil || seen[digest] {
			t.Fatal("digest not bound to loader", v, err)
		}
		seen[digest] = true
		if _, err := ReviewFor(t.Context(), nil, v[0], v[1], v[2], manifest, fabric); err == nil {
			t.Fatal("accepted another loader's digest", v)
		}
	}
	for _, v := range [][3]string{{"26.3", "quilt", "0.27.1"}, {"1.21.1", "forge", "47.2.17"}, {"1.20.1", "neoforge", "21.1.90"}, {"1.21.1", "neoforge", "0.16.14"}, {"1.20.1", "", ""}} {
		if _, err := DigestFor(v[0], v[1], v[2], manifest); err == nil {
			t.Fatal("accepted unsupported loader", v)
		}
		if _, err := PrepareFor(t.Context(), nil, t.TempDir(), v[0], v[1], v[2]); err == nil || !strings.Contains(err.Error(), "supported") {
			t.Fatal("scanned for an unsupported loader", v, err)
		}
	}
}
