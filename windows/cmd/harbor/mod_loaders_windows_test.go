package main

import (
	"archive/zip"
	"bytes"
	"context"
	"crypto/sha1"
	"crypto/sha512"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// loaderArchive takes pairs of names and contents.
func loaderArchive(t *testing.T, parts ...string) []byte {
	t.Helper()
	var out bytes.Buffer
	z := zip.NewWriter(&out)
	for n := 0; n < len(parts); n += 2 {
		w, err := z.Create(parts[n])
		if err == nil {
			_, err = w.Write([]byte(parts[n+1]))
		}
		if err != nil {
			t.Fatal(err)
		}
	}
	if err := z.Close(); err != nil {
		t.Fatal(err)
	}
	return out.Bytes()
}

// loaderJar makes one mod. The extra text joins quilt_loader or ends the TOML.
func loaderJar(t *testing.T, loader, id, version, extra string) []byte {
	t.Helper()
	body := "modLoader=\"javafml\"\nloaderVersion=\"[1,)\"\n[[mods]]\nmodId=\"" + id + "\"\nversion=\"" + version + "\"\n" + extra
	switch loader {
	case "quilt":
		return loaderArchive(t, "quilt.mod.json", `{"schema_version":1,"quilt_loader":{"id":"`+id+`","version":"`+version+`"`+extra+`}}`)
	case "forge":
		return loaderArchive(t, "META-INF/mods.toml", body)
	case "neoforge":
		return loaderArchive(t, "META-INF/neoforge.mods.toml", body)
	}
	t.Fatal("unknown loader", loader)
	return nil
}

// put publishes these exact bytes for one loader.
func (s *fakeUpdates) put(t *testing.T, loader, project, release string, month int, data []byte) {
	t.Helper()
	s.publish(t, project, release, "release", month, "unused")
	s.files[release] = data
	row := s.releases[release]
	row["loaders"] = []string{loader}
	file := row["files"].([]any)[0].(map[string]any)
	file["size"] = len(data)
	file["hashes"] = map[string]string{"sha1": fmt.Sprintf("%x", sha1.Sum(data)), "sha512": fmt.Sprintf("%x", sha512.Sum512(data))}
}

var testLoaders = map[string]string{
	"forge":    `{"uid":"net.minecraftforge","version":"64.0.1"}`,
	"neoforge": `{"uid":"net.neoforged","version":"26.3.0"}`,
	"quilt":    `{"uid":"net.fabricmc.intermediary","version":"26.3"},{"uid":"org.quiltmc.quilt-loader","version":"0.29.1"}`,
}

func setLoader(t *testing.T, f prismFixture, components string) {
	t.Helper()
	putPrism(t, filepath.Join(f.instance, "mmc-pack.json"),
		[]byte(`{"formatVersion":1,"components":[{"uid":"net.minecraft","version":"26.3"},`+components+`]}`))
}

// loaderFixture installs AlphaR01.jar and a.jar. The update is AlphaR02.
func loaderFixture(t *testing.T, loader string, old, next, kept []byte) (prismFixture, *fakeUpdates) {
	t.Helper()
	f := newPrismFixture(t)
	key := sourceEnvKey
	sourceEnvKey = ""
	t.Cleanup(func() { sourceEnvKey = key })
	if err := os.RemoveAll(f.mods); err != nil {
		t.Fatal(err)
	}
	setLoader(t, f, testLoaders[loader])
	s := &fakeUpdates{releases: map[string]map[string]any{}, files: map[string][]byte{}}
	s.put(t, loader, "AlphaMod", "AlphaR01", 1, old)
	s.put(t, loader, "AlphaMod", "AlphaR02", 5, next)
	putPrism(t, filepath.Join(f.mods, "AlphaR01.jar"), old)
	putPrism(t, filepath.Join(f.mods, "a.jar"), kept)
	stubMods(t, func(r *http.Request) (int, string) { return s.reply(t, r) })
	return f, s
}

func reviewAlpha(t *testing.T, f prismFixture) (map[string]any, error) {
	t.Helper()
	rev, ids := f.inspect(t)
	q := checked(t, f, prismRequest{Instance: "Friends", Revision: rev, Confirm: true, IDs: []string{ids["AlphaR01.jar"]}})
	return f.run(t, "updateplan", q)
}

func TestPrismUpdatesOtherLoaders(t *testing.T) {
	for loader := range testLoaders {
		t.Run(loader, func(t *testing.T) {
			depends := "[[dependencies.alpha]]\nmodId=\"lib\"\ntype=\"required\"\nmandatory=true\nversionRange=\"[2,)\"\nside=\"BOTH\"\n" +
				"[[dependencies.alpha]]\nmodId=\"minecraft\"\nmandatory=true\nversionRange=\"[26.3,26.4)\"\n"
			filter := loader
			if loader == "quilt" {
				depends, filter = `,"depends":[{"id":"lib","versions":">=2"},{"id":"minecraft","versions":["26.x"]},"quilt_loader"]`, "quilt,fabric"
			}
			f, s := loaderFixture(t, loader, loaderJar(t, loader, "alpha", "1.0", ""), loaderJar(t, loader, "alpha", "2.0", depends),
				loaderJar(t, loader, "keep", "1.0", ""))
			s.put(t, loader, "LibrMod1", "LibrRe01", 1, loaderJar(t, loader, "lib", "1.0", ""))
			s.put(t, loader, "LibrMod1", "LibrRe02", 3, loaderJar(t, loader, "lib", "2.0", ""))
			s.depend("AlphaR02", [2]string{"LibrMod1", "LibrRe02"})
			putPrism(t, filepath.Join(f.mods, "LibrRe01.jar"), s.files["LibrRe01"])
			before := tree(t, f.instance)

			_, ids := f.inspect(t)
			q, rows := checkUpdatesNow(t, f, ids) // Also requires that updates can be applied.
			if rows[ids["AlphaR01.jar"]]["to"] != "AlphaR02" || !slices.Equal(s.filters, []string{filter + " 26.3 release"}) {
				t.Fatal(rows, s.filters)
			}
			q.IDs = []string{ids["AlphaR01.jar"]}
			unconfirmed := q
			unconfirmed.Confirm = false
			if _, err := f.run(t, "updateplan", unconfirmed); err == nil {
				t.Fatal("reviewed without consent")
			}
			review, err := f.run(t, "updateplan", q)
			if err != nil || len(review["mods"].([]any)) != 2 {
				t.Fatal(review, err)
			}
			if s.downloads != 0 {
				t.Fatal("downloaded before approval")
			}
			if err = copyNow(t, f, review, "Updated"); err != nil {
				t.Fatal(err)
			}
			if !maps.Equal(tree(t, f.instance), before) {
				t.Fatal("original changed")
			}
			copied := filepath.Join(f.root, "Updated")
			if names := modNames(t, filepath.Join(copied, "minecraft", "mods")); names != "AlphaR02.jar,LibrRe02.jar,a.jar" {
				t.Fatal(names)
			}
			manifest, err := os.ReadFile(filepath.Join(copied, "mmc-pack.json"))
			if err != nil || string(manifest) != before[filepath.Join(f.instance, "mmc-pack.json")] {
				t.Fatal("loader changed", err)
			}
			if err = copyNow(t, f, review, "Again"); err == nil {
				t.Fatal("approval reused")
			}
		})
	}
}

func TestPrismUpdatesOtherLoadersRefuse(t *testing.T) {
	second := "[[mods]]\nmodId=\"second\"\nversion=\"1\"\n"
	need := func(mod, kind, rule string) string {
		return "[[dependencies.alpha]]\nmodId=\"" + mod + "\"\ntype=\"" + kind + "\"\nmandatory=true\nversionRange=\"" + rule + "\"\n"
	}
	for _, test := range []struct {
		name, loader, old, id, extra, want string
	}{
		{"wrong game", "neoforge", "", "alpha", need("minecraft", "required", "[1.21,1.22)"), "work with Minecraft 26.3"},
		{"wrong Forge", "forge", "", "alpha", need("forge", "required", "[99,)"), "work with forge"},
		{"old dependency", "forge", "", "alpha", need("keep", "required", "[2,)"), "work with keep"},
		{"conflict", "neoforge", "", "alpha", need("keep", "incompatible", "[1,2)"), "work with keep"},
		{"renamed", "forge", "", "renamed", "", "different mod"},
		{"lost a mod", "neoforge", second, "alpha", "", "different mod"},
		{"repeats a kept mod", "neoforge", "", "alpha", strings.ReplaceAll(second, "second", "keep"), "duplicates"},
		{"broken metadata", "forge", "", "alpha", "[[mods", "readable Forge mod"},
		{"Quilt conflict", "quilt", "", "alpha", `,"breaks":[{"id":"keep","versions":"<2"}]`, "work with keep"},
		{"Quilt loader", "quilt", "", "alpha", `,"depends":[{"id":"org.quiltmc:quilt_loader","versions":">=0.30"}]`, "work with quilt_loader"},
		{"Quilt alias", "quilt", "", "alpha", `,"provides":["keep"]`, "would provide keep"},
	} {
		t.Run(test.name, func(t *testing.T) {
			f, _ := loaderFixture(t, test.loader, loaderJar(t, test.loader, "alpha", "1.0", test.old),
				loaderJar(t, test.loader, test.id, "2.0", test.extra), loaderJar(t, test.loader, "keep", "1.0", ""))
			before := tree(t, f.instance)
			review, err := reviewAlpha(t, f)
			if err != nil {
				t.Fatal(err)
			}
			refused(t, f, test.want, copyNow(t, f, review, "Updated"))
			if !maps.Equal(tree(t, f.instance), before) {
				t.Fatal("original changed")
			}
		})
	}
	t.Run("made for another loader", func(t *testing.T) {
		f, _ := loaderFixture(t, "neoforge", loaderJar(t, "neoforge", "alpha", "1.0", ""), loaderJar(t, "forge", "alpha", "2.0", ""),
			loaderJar(t, "neoforge", "keep", "1.0", ""))
		review, err := reviewAlpha(t, f)
		if err != nil {
			t.Fatal(err)
		}
		refused(t, f, "readable NeoForge mod", copyNow(t, f, review, "Updated"))
	})
	t.Run("checksum", func(t *testing.T) {
		f, s := loaderFixture(t, "forge", loaderJar(t, "forge", "alpha", "1.0", ""), loaderJar(t, "forge", "alpha", "2.0", ""),
			loaderJar(t, "forge", "keep", "1.0", ""))
		review, err := reviewAlpha(t, f)
		if err != nil {
			t.Fatal(err)
		}
		changed := bytes.Clone(s.files["AlphaR02"])
		changed[len(changed)/2] ^= 1
		s.files["AlphaR02"] = changed
		refused(t, f, "checksum", copyNow(t, f, review, "Updated"))
	})
}

func TestPrismUpdatesMixedLoaders(t *testing.T) {
	f, _ := loaderFixture(t, "neoforge", loaderJar(t, "neoforge", "alpha", "1.0", ""), loaderJar(t, "neoforge", "alpha", "2.0", ""),
		loaderJar(t, "neoforge", "keep", "1.0", ""))
	// Adding mods outside a reviewed update still needs Fabric.
	if _, err := copyPrismForMods("Friends", "Bad", map[string][]byte{"web.jar": loaderJar(t, "neoforge", "web", "1", "")}); err == nil {
		t.Fatal("added a mod to a NeoForge profile")
	}
	setLoader(t, f, testLoaders["neoforge"]+`,{"uid":"net.fabricmc.fabric-loader","version":"0.20.1"}`)
	rev, ids := f.inspect(t)
	q := prismRequest{Instance: "Friends", Revision: rev, Confirm: true, IDs: []string{ids["AlphaR01.jar"]}}
	result, err := f.run(t, "updates", q)
	if err != nil || result["apply"] != false {
		t.Fatal(result, err)
	}
	q.Check = result["check"].(string)
	_, err = f.run(t, "updateplan", q)
	refused(t, f, "exactly one mod loader", err)
}

func TestPrismUpdatesQuiltFabricAPI(t *testing.T) {
	f, s := loaderFixture(t, "quilt", loaderJar(t, "quilt", "alpha", "1.0", ""), loaderJar(t, "quilt", "alpha", "2.0", ""),
		loaderJar(t, "quilt", "quilted_fabric_api", "1.0", `,"provides":[{"id":"fabric-api","version":"1"}]`))
	s.depend("AlphaR02", [2]string{"P7dR8mSH", ""})
	review, err := reviewAlpha(t, f)
	if err != nil || len(review["mods"].([]any)) != 1 {
		t.Fatal("added a second Fabric API", review, err)
	}
	if err = copyNow(t, f, review, "Updated"); err != nil {
		t.Fatal(err)
	}
}

func TestLoaderDescriptors(t *testing.T) {
	const neo = "META-INF/neoforge.mods.toml"
	manifest := "Manifest-Version: 1.0\r\nImplementation-Version: 2.\r\n 5\r\n\r\nName: x\r\nImplementation-Version: 9\r\n"
	read := func(loader string, parts ...string) (sourceMeta, error) {
		raw := loaderArchive(t, parts...)
		return readSourceJar(bytes.NewReader(raw), int64(len(raw)), loader)
	}
	fabric := `{"id":"old","version":"1","provides":["alias"]}`
	quilt := `{"quilt_loader":{"id":"new","version":"2"},"minecraft":{"environment":"dedicated_server"}}`

	m, err := read("neoforge", neo, "[[mods]]\nmodId=\"a\"\nversion=\"${file.jarVersion}\"\n[[mods]]\nmodId=\"b\"\nversion=\"${other}\"\n", "META-INF/MANIFEST.MF", manifest)
	if err != nil || !slices.Equal(m.mods(), []sourceID{{"a", "2.5"}, {"b", ""}}) {
		t.Fatal(m.mods(), err)
	}
	if m, err = read("quilt", "fabric.mod.json", fabric, "quilt.mod.json", quilt); err != nil || m.id != "new" || m.environment != "server" {
		t.Fatal(m, err)
	}
	if m, err = read("quilt", "fabric.mod.json", fabric); err != nil || m.id != "old" || !slices.Equal(m.provides, []string{"alias"}) {
		t.Fatal(m, err)
	}
	if m, err = read("", "fabric.mod.json", fabric, "quilt.mod.json", quilt); err != nil || m.id != "old" || m.provides != nil {
		t.Fatal(m, err)
	}
	for _, parts := range [][]string{
		{"META-INF/MANIFEST.MF", "Manifest-Version: 1.0\nFMLModType: LIBRARY\n"},
		{"META-INF/jarjar/metadata.json", `{"jars":[]}`},
	} {
		if m, err = read("neoforge", parts...); err != nil || len(m.mods()) != 0 {
			t.Error("library refused", parts, err)
		}
	}
	mod := "[[mods]]\nmodId=\"a\"\n"
	for _, parts := range [][]string{
		{"readme.txt", "x"},
		{neo, mod, neo, mod},
		{neo, mod + mod},
		{neo, "[[mods]]\nmodId=\"../a\"\n"},
		{neo, "mods=1\n"},
		{neo, mod + "[[dependencies]]\nmodId=\"b\"\n"},
		{"META-INF/mods.toml", mod, "META-INF/jarjar/metadata.json", "{}"},
		{"fabric.mod.json", fabric},
	} {
		if _, err = read("neoforge", parts...); !errors.Is(err, errSourceLoader) {
			t.Error("accepted", parts, err)
		}
	}
}

func TestLoaderRules(t *testing.T) {
	for _, row := range []struct {
		rule, version string
		want          int
	}{
		{"[1.21,1.22)", "1.21.1", 1}, {"[1.21,1.22)", "1.22", -1}, {"[1.0]", "1.0.0", 1}, {"[1.0]", "1.1", -1},
		{"(,1.0], [2,)", "1.5", -1}, {"(,1.0], [2,)", "2.1", 1}, {"(1.0,)", "1.0", -1}, {"(1.0,)", "1.0+3", 0},
		{"", "odd", 1}, {"1.0", "9", 0}, {"[1,)", "2-beta", 0}, {"[1,2", "1", 0}, {"(1.0)", "1.0", 0}, {"[1,)", "", 0},
	} {
		if got := mavenRange(row.rule, row.version); got != row.want {
			t.Error("Maven", row, got)
		}
	}
	for _, row := range []struct {
		rule, version string
		want          int
	}{
		{`">=2"`, "1.0", -1}, {`"1.0"`, "1.5", 0}, {`"1.0"`, "2.0", -1}, {`["1.x","2.x"]`, "2.1", 1},
		{`{"all":[">=1","<2"]}`, "2.1", -1}, {`{"any":["<1",">=2"]}`, "2.1", 1}, {`"*"`, "odd", 1}, {``, "odd", 1},
		{`">=1"`, "2-beta", 0}, {`{"none":["1"]}`, "1", 0}, {`7`, "1", 0},
	} {
		if got := quiltRules(json.RawMessage(row.rule), row.version, 0); got != row.want {
			t.Error("Quilt", row, got)
		}
	}
}

func TestCurseForgeLoaderFilters(t *testing.T) {
	var asked []string
	stubMods(t, func(r *http.Request) (int, string) {
		switch r.URL.Path {
		case "/v1/mods/77":
			return 200, `{"data":{"id":77,"gameId":432,"classId":6,"status":4,"isAvailable":true,"allowModDistribution":true,"name":"One","slug":"one"}}`
		case "/v1/mods/77/files":
			asked = append(asked, r.URL.Query().Get("modLoaderType"))
			return 200, `{"data":[{"id":5123456,"gameId":432,"modId":77,"isAvailable":true,"displayName":"One","fileName":"one.jar","releaseType":1,
				"fileStatus":4,"fileDate":"2026-10-01T10:00:00Z","fileLength":9,"gameVersions":["26.3","Quilt","Fabric","Forge"]}]}`
		}
		return 404, ""
	})
	for _, test := range []struct {
		loader, asked string
		count         int
	}{{"", "4", 1}, {"quilt", "5,4", 1}, {"forge", "1", 1}, {"neoforge", "6", 0}} {
		asked = nil
		items, err := sourceClient{key: "test-key", loader: test.loader}.releases(context.Background(), "curseforge", "77", "26.3")
		if err != nil || len(items) != test.count || strings.Join(asked, ",") != test.asked {
			t.Error(test, items, asked, err)
		}
	}
}
