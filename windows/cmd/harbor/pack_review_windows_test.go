package main

import (
	"archive/zip"
	"bytes"
	"crypto/sha512"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func reviewArchive(t *testing.T, files [][2]string) []byte {
	t.Helper()
	var out bytes.Buffer
	z := zip.NewWriter(&out)
	for _, f := range files {
		w, err := z.Create(f[0])
		if err != nil {
			t.Fatal(err)
		}
		if _, err = w.Write([]byte(f[1])); err != nil {
			t.Fatal(err)
		}
	}
	if err := z.Close(); err != nil {
		t.Fatal(err)
	}
	return out.Bytes()
}

func reviewEntry(name, data, project, client string) string {
	return fmt.Sprintf(`{"path":"mods/%s","fileSize":%d,"hashes":{"sha512":"%x"},"env":{"client":"%s"},"downloads":["https://cdn.modrinth.com/data/%s/versions/File0001/%s"]}`,
		name, len(data), sha512.Sum512([]byte(data)), client, project, name)
}

func reviewPack(t *testing.T, family, loader string, entries []string, overrides ...[2]string) []byte {
	index := fmt.Sprintf(`{"formatVersion":1,"game":"minecraft","dependencies":{"minecraft":"1.21.1","%s":"%s"},"files":[%s]}`,
		family, loader, strings.Join(entries, ","))
	return reviewArchive(t, append([][2]string{{"modrinth.index.json", index}}, overrides...))
}

func reviewRelease(id, number, day, kind, loader string, pack []byte) string {
	return fmt.Sprintf(`{"id":"%s","project_id":"Pack0001","version_number":"%s","status":"listed","version_type":"%s",
		"date_published":"%sT00:00:00Z","game_versions":["1.21.1"],"loaders":["%s"],"files":[{"primary":true,"filename":"p.mrpack",
		"url":"https://cdn.modrinth.com/data/Pack0001/versions/%s/p.mrpack","size":%d,"hashes":{"sha512":"%x"}}]}`,
		id, number, kind, day, loader, id, len(pack), sha512.Sum512(pack))
}

func reviewLoader(t *testing.T, f prismFixture, uid, version, game string) {
	putPrism(t, filepath.Join(f.instance, "mmc-pack.json"), []byte(fmt.Sprintf(
		`{"formatVersion":1,"components":[{"uid":"net.minecraft","version":"%s"},{"uid":"%s","version":"%s"}]}`, game, uid, version)))
}

func TestPackReviewCompare(t *testing.T) {
	f := newPrismFixture(t)
	if err := os.RemoveAll(f.mods); err != nil {
		t.Fatal(err)
	}
	for name, data := range map[string]string{"a-1.jar": "a1", "b.jar.disabled": "b", "c.jar": "edited", "mine.jar": "mine"} {
		putPrism(t, filepath.Join(f.mods, name), []byte(data))
	}
	config := "[General]\nManagedPack=true\nManagedPackType=modrinth\nManagedPackID=Pack0001\nManagedPackVersionID=Rel00001\nManagedPackName=Sea Breeze\n"
	putPrism(t, filepath.Join(f.instance, "instance.cfg"), []byte(config))
	reviewLoader(t, f, "net.neoforged", "21.1.1", "1.21.1")
	packs := map[string][]byte{
		"Rel00001": reviewPack(t, "neoforge", "21.1.1", []string{reviewEntry("a-1.jar", "a1", "ModAAAAA", "required"),
			reviewEntry("b.jar", "b", "ModBBBBB", "required"), reviewEntry("gone.jar", "g", "ModGGGGG", "required"),
			reviewEntry("maybe.jar", "m", "ModMMMMM", "optional"), reviewEntry("host.jar", "h", "ModHHHHH", "unsupported")},
			[2]string{"overrides/mods/c.jar", "c"}, [2]string{"overrides/config/x.toml", "1"}, [2]string{"overrides/config/old.toml", "1"}),
		"Rel00002": reviewPack(t, "neoforge", "21.1.9", []string{reviewEntry("a-2.jar", "a2", "ModAAAAA", "required"),
			reviewEntry("b.jar", "b", "ModBBBBB", "required"), reviewEntry("n.jar", "n", "ModNNNNN", "required")},
			[2]string{"overrides/mods/c.jar", "c"}, [2]string{"overrides/config/x.toml", "2"}),
	}
	next := func() string {
		return reviewRelease("Rel00002", "2.0", "2026-02-01", "release", "neoforge", packs["Rel00002"])
	}
	target := next()
	downloads := 0
	stubMods(t, func(r *http.Request) (int, string) {
		if r.URL.Host+r.URL.Path == "api.modrinth.com/v2/project/Pack0001/version" {
			return 200, "[" + strings.Join([]string{reviewRelease("Rel00001", "1.0", "2026-01-01", "release", "neoforge", packs["Rel00001"]), target,
				reviewRelease("Beta0001", "3b", "2026-03-01", "beta", "neoforge", []byte("x")),
				reviewRelease("Forge001", "3f", "2026-03-01", "release", "forge", []byte("x"))}, ",") + "]"
		}
		for id, raw := range packs {
			if r.URL.Host+r.URL.Path == "cdn.modrinth.com/data/Pack0001/versions/"+id+"/p.mrpack" {
				downloads++
				return 200, string(raw)
			}
		}
		t.Error("unexpected request", r.URL)
		return 404, ""
	})
	revision, _ := f.inspect(t)
	q := prismRequest{Instance: "Friends", Revision: revision}
	if _, err := f.run(t, "packversions", q); err == nil {
		t.Fatal("went online without approval")
	}
	q.Confirm = true
	listed, err := f.run(t, "packversions", q)
	if err != nil || listed["number"] != "1.0" || len(listed["versions"].([]any)) != 1 || listed["versions"].([]any)[0].(map[string]any)["version"] != "Rel00002" {
		t.Fatal(listed, err)
	}
	for _, bad := range []string{"Beta0001", "Forge001", "Rel00001", "../../x"} {
		q.Target = bad
		if _, err = f.run(t, "packcompare", q); err == nil || downloads != 0 {
			t.Fatal("accepted", bad)
		}
	}
	q.Target = "Rel00002"
	result, err := f.run(t, "packcompare", q)
	if err != nil {
		t.Fatal(err)
	}
	raw, _ := json.Marshal(map[string]any{"mods": result["mods"], "files": result["files"], "local": result["local"], "loader": result["loader"], "edited": result["edited"]})
	want := `{"edited":false,"files":{"added":{"items":[],"total":0},"changed":{"items":[{"from":"config/x.toml","to":"config/x.toml"}],"total":1},"removed":{"items":["config/old.toml"],"total":1}},` +
		`"loader":["21.1.1","21.1.9"],"local":{"added":{"items":["mine.jar"],"total":1},"changed":{"items":["c.jar"],"total":1},"missing":{"items":["gone.jar"],"total":1},"off":{"items":["b.jar"],"total":1}},` +
		`"mods":{"added":{"items":["mods/n.jar"],"total":1},"changed":{"items":[{"from":"mods/a-1.jar","to":"mods/a-2.jar"}],"total":1},"removed":{"items":["mods/gone.jar","mods/maybe.jar"],"total":2}}}`
	if string(raw) != want {
		t.Fatalf("got %s\nwant %s", raw, want)
	}
	if after, _ := f.inspect(t); after != revision {
		t.Fatal("changed the original")
	}
	good := packs["Rel00002"]
	packs["Rel00002"] = append(bytes.Clone(good[:len(good)-1]), 'x')
	if _, err = f.run(t, "packcompare", q); err == nil || !strings.Contains(err.Error(), "checksum") {
		t.Fatal("accepted a changed pack", err)
	}
	for _, pack := range [][]byte{reviewPack(t, "forge", "1", nil), reviewPack(t, "neoforge", "1", nil, [2]string{"overrides/../../x", "x"})} {
		packs["Rel00002"] = pack
		target = next()
		if _, err = f.run(t, "packcompare", q); err == nil {
			t.Fatal("accepted an unsafe pack or loader change")
		}
	}
	q.Revision = strings.Repeat("0", 64)
	if _, err = f.run(t, "packcompare", q); err == nil {
		t.Fatal("accepted a stale revision")
	}
}

func TestPackReviewLoaders(t *testing.T) {
	stubMods(t, func(*http.Request) (int, string) { t.Error("unexpected network request"); return 400, "" })
	f := newPrismFixture(t)
	if err := os.RemoveAll(f.mods); err != nil {
		t.Fatal(err)
	}
	fabric, toml := `{"id":"one","version":"1"}`, "[[mods]]\nmodId=\"two\"\n"
	for name, files := range map[string][][2]string{
		"fabric.jar": {{"fabric.mod.json", fabric}}, "forge.jar": {{"META-INF/mods.toml", toml}},
		"neo.jar": {{"META-INF/neoforge.mods.toml", toml}}, "library.jar": {{"x", "x"}},
		"off.jar.disabled": {{"fabric.mod.json", fabric}},
		"both.jar":         {{"fabric.mod.json", fabric}, {"META-INF/neoforge.mods.toml", toml}},
	} {
		putPrism(t, filepath.Join(f.mods, name), reviewArchive(t, files))
	}
	for _, test := range []struct{ uid, game, wrong, unknown string }{
		{"net.neoforged", "1.21.1", "fabric.jar forge.jar", "library.jar"},
		{"net.neoforged", "1.20.1", "fabric.jar", "forge.jar library.jar"},
		{"net.minecraftforge", "1.20.1", "both.jar fabric.jar neo.jar", "library.jar"},
		{"org.quiltmc.quilt-loader", "1.21.1", "forge.jar neo.jar", "library.jar"},
	} {
		reviewLoader(t, f, test.uid, "1", test.game)
		revision, _ := f.inspect(t)
		result, err := f.run(t, "loadercheck", prismRequest{Instance: "Friends", Revision: revision})
		if err != nil {
			t.Fatal(err)
		}
		var wrong, unknown []string
		for _, row := range result["wrong"].([]any) {
			wrong = append(wrong, row.(map[string]any)["file"].(string))
		}
		for _, file := range result["unknown"].([]any) {
			unknown = append(unknown, file.(string))
		}
		if strings.Join(wrong, " ") != test.wrong || strings.Join(unknown, " ") != test.unknown || result["checked"] != float64(5) {
			t.Fatal(test, result)
		}
	}
}
