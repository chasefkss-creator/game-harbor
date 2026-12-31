package main

import (
	"archive/zip"
	"bytes"
	"io"
	"strings"
	"testing"

	"gameharbor.local/pack-helper/internal/packverify"
	"gameharbor.local/pack-helper/packcheck"
)

func loaderEntry() packcheck.Entry {
	e := packcheck.Entry{Path: "mods/demo.jar", Downloads: []string{"https://cdn.modrinth.com/data/abcdefgh/versions/ijklmnop/demo.jar"}, Size: 30, Env: map[string]string{"client": "required", "server": "required"}}
	e.Hashes.SHA1 = strings.Repeat("a", 40)
	e.Hashes.SHA512 = strings.Repeat("b", 128)
	return e
}

func modJar(t *testing.T, name, text string) []byte {
	t.Helper()
	var b bytes.Buffer
	z := zip.NewWriter(&b)
	w, err := z.Create(name)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = io.WriteString(w, text); err != nil || z.Close() != nil {
		t.Fatal("fixture", err)
	}
	return b.Bytes()
}

func TestCustomLoaderRoundTrip(t *testing.T) {
	for _, v := range []struct{ game, loader, version, fabric string }{
		{"1.21.1", "fabric", "0.16.14", "0.16.14"},
		{"1.20.1", "forge", "47.2.17", ""},
		{"1.21.1", "neoforge", "21.1.90", ""},
		{"1.21.4", "neoforge", "21.4.121", ""},
		{"1.21", "neoforge", "21.0.167", ""},
		{"1.20.6", "neoforge", "20.6.119", ""},
		{"1.21.10", "neoforge", "21.10.5", ""},
		{"1.20.1", "fabric", "0.16.14", "0.16.14"},
		{"1.21.1", "quilt", "0.27.1", ""},
		{"1.20.1", "quilt", "0.27.1", ""},
	} {
		raw, code, err := packcheck.CustomArchiveFor(v.game, v.loader, v.version, []packcheck.Entry{loaderEntry()})
		if err != nil {
			t.Fatal(v.loader, err)
		}
		p, err := customManifest(raw, code)
		if err != nil || p.count != 1 || p.minecraft != v.game || p.loader != v.loader || p.loaderVersion != v.version || p.fabric != v.fabric {
			t.Fatalf("%s: %v %+v", v.loader, err, p)
		}
		s := session{custom: p}
		if r := s.review(); r["loader"] != v.loader || r["loaderVersion"] != v.version || r["fabric"] != v.fabric {
			t.Fatal("review lost the loader", r)
		}
	}
}

func TestCustomLoaderRejectsMismatch(t *testing.T) {
	for _, v := range [][3]string{
		{"1.21.1", "forge", "47.2.17"}, {"1.20.1", "neoforge", "21.1.90"}, {"1.19.4", "fabric", "0.16.14"}, {"1.20", "fabric", "0.16.14"},
		{"1.21.0", "neoforge", "21.0.167"}, {"1.21.1", "neoforge", "21.10.5"}, {"1.21.4", "neoforge", "21.4.121-beta"},
		{"26.3", "quilt", "0.27.1"}, {"1.21.1", "quilt", "0.27.1-beta.1"}, {"1.21.1", "quilt", "21.1.90"},
		{"1.20.1", "forge", "0.16.14"}, {"1.20.1", "forge", "47.2"}, {"1.20.1", "forge", "47.2.17-beta"},
		{"1.21.1", "neoforge", "21.1.0"}, {"1.21.1", "neoforge", "21.4.90"}, {"1.21.1", "neoforge", "47.2.17"},
		{"1.16.5", "forge", "36.2.39"}, {"1.21.1", "", "0.16.14"},
	} {
		if _, _, err := packcheck.CustomArchiveFor(v[0], v[1], v[2], []packcheck.Entry{loaderEntry()}); err == nil {
			t.Fatal("accepted", v)
		}
	}
	for _, deps := range []map[string]string{
		{"minecraft": "1.20.1", "forge": "47.2.17", "fabric-loader": "0.16.14"},
		{"minecraft": "1.21.1", "quilt-loader": "0.27.1", "fabric-loader": "0.16.14"},
		{"minecraft": "1.21.1", "quilt": "0.27.1"},
		{"minecraft": "1.21.1", "forge": "21.1.90"},
		{"minecraft": "1.20.1"},
	} {
		m := packverify.Manifest{Format: 1, Game: "minecraft", Dependencies: deps, Files: []packverify.Entry{loaderEntry()}}
		data, code := customFile(t, m, nil)
		if _, err := customManifest(data, code); err == nil {
			t.Fatal("accepted", deps)
		}
	}
}

// A reviewed release omits these files. A custom pack must never drop a file
// from the approved list because of its name.
func TestCustomForgeKeepsReviewedExceptionsApart(t *testing.T) {
	e := loaderEntry()
	e.Path = "mods/ctov-friends-and-foes-compat-2.0.jar"
	raw, code, err := packcheck.CustomArchiveFor("1.20.1", "forge", "47.2.17", []packcheck.Entry{e})
	if err != nil {
		t.Fatal(err)
	}
	if p, err := customManifest(raw, code); err != nil || p.count != 1 {
		t.Fatal("silently omitted a custom mod", err)
	}
}

func TestCustomLocalLoaderFamily(t *testing.T) {
	const toml = "modLoader=\"javafml\"\n[[mods]]\nmodId=\"demo\"\n"
	jars := map[string][]byte{
		"fabric":   fakeJar(t, "demo"),
		"forge":    modJar(t, "META-INF/mods.toml", toml),
		"neoforge": modJar(t, "META-INF/neoforge.mods.toml", toml),
		"quilt":    modJar(t, "quilt.mod.json", `{"schema_version":1,"quilt_loader":{"id":"demo"}}`),
	}
	for family := range jars {
		p := &customPack{loader: family}
		for kind, jar := range jars {
			if p.fits(jar) != (kind == family) {
				t.Fatalf("%s mod in a %s pack", kind, family)
			}
		}
	}
	p := &customPack{loader: "forge"}
	for _, bad := range []string{"", "[[mods]]\n", "modId=\"demo\"\n", "#[[mods]]\n#modId=\"demo\"\n", "[[mods]]\nmodId=\"\"\n"} {
		if p.fits(modJar(t, "META-INF/mods.toml", bad)) {
			t.Fatalf("accepted descriptor %q", bad)
		}
	}
	if (&customPack{loader: "quilt"}).fits(jars["fabric"]) {
		t.Fatal("assumed a Fabric mod works on Quilt")
	}
}
