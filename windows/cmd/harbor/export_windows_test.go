package main

import (
	"archive/zip"
	"bytes"
	"crypto/sha1"
	"crypto/sha512"
	"encoding/json"
	"fmt"
	"gameharbor/windows/internal/minecraft"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

type exportFixture struct {
	t                           *testing.T
	a                           *app
	instance, mods, saves, home string
}

func newExportFixture(t *testing.T) *exportFixture {
	t.Helper()
	data := t.TempDir()
	t.Setenv("APPDATA", data)
	f := &exportFixture{t: t, saves: t.TempDir(), home: t.TempDir()}
	f.a = &app{home: f.home, packs: []minecraft.Pack{minecraft.Vanilla("")}}
	f.instance = filepath.Join(data, "PrismLauncher", "instances", "Private name")
	f.mods = filepath.Join(f.instance, "minecraft", "mods")
	if err := os.MkdirAll(filepath.Join(f.mods, ".index"), 0700); err != nil {
		t.Fatal(err)
	}
	f.write(filepath.Join(f.instance, "instance.cfg"), "[General]\r\nname=Private label\r\n")
	f.write(filepath.Join(f.instance, "mmc-pack.json"), `{"formatVersion":1,"components":[{"uid":"net.minecraft","version":"26.3"},{"uid":"net.fabricmc.fabric-loader","version":"0.20.1"}]}`)
	old := exportDownloads
	exportDownloads = func() (string, error) { return f.saves, nil }
	t.Cleanup(func() { exportDownloads = old })
	return f
}

func (f *exportFixture) write(path, body string) {
	f.t.Helper()
	if err := os.WriteFile(path, []byte(body), 0600); err != nil {
		f.t.Fatal(err)
	}
}

// add writes a mod and, for a known source, its Prism metadata.
func (f *exportFixture) add(name, descriptor, source, side string) []byte {
	f.t.Helper()
	raw := modArchive(f.t, "fabric.mod.json", descriptor)
	f.write(filepath.Join(f.mods, name), string(raw))
	meta := "filename = '" + name + "'\nname = 'x'\nside = '" + side + "'\nx-prismlauncher-loaders = [ 'fabric' ]\nx-prismlauncher-mc-versions = [\n    '26.3',\n]\n\n[download]\n"
	switch source {
	case "":
		return raw
	case "modrinth":
		meta += fmt.Sprintf("hash = '%x'\nhash-format = 'sha512'\nmode = 'url'\nurl = 'https://cdn.modrinth.com/data/AAAAAAAA/versions/BBBBBBBB/%s'\n\n[update.modrinth]\nmod-id = 'AAAAAAAA'\nversion = 'BBBBBBBB'\n", sha512.Sum512(raw), name)
	case "curseforge":
		meta += fmt.Sprintf("hash = \"%x\"\nhash-format = \"sha1\"\nmode = \"metadata:curseforge\"\nurl = \"\"\n[update.curseforge]\nproject-id = 1000\nfile-id = 2000\n", sha1.Sum(raw))
	}
	f.write(filepath.Join(f.mods, ".index", strings.TrimSuffix(name, ".jar")+".pw.toml"), meta)
	return raw
}

func (f *exportFixture) run(op string, q exportRequest) (map[string]any, error) {
	f.t.Helper()
	q.Instance = "Private name"
	deadline := time.Now().Add(20 * time.Second)
	for {
		payload, _ := json.Marshal(q)
		value, err := f.a.exportPack(op, string(payload))
		if err != nil {
			return nil, err
		}
		raw, err := json.Marshal(value)
		if err != nil {
			f.t.Fatal(err)
		}
		var result map[string]any
		if err = json.Unmarshal(raw, &result); err != nil {
			f.t.Fatal(err)
		}
		job, waiting := result["job"].(string)
		if !waiting {
			return result, nil
		}
		if time.Now().After(deadline) {
			f.t.Fatal("export job timed out")
		}
		op, q = "poll", exportRequest{Job: job}
		time.Sleep(5 * time.Millisecond)
	}
}

func (f *exportFixture) revision() string {
	f.t.Helper()
	result, err := f.run("inspect", exportRequest{})
	if err != nil {
		f.t.Fatal(err)
	}
	return result["revision"].(string)
}

func readExport(t *testing.T, path string) ([]byte, exportIndex, []exportMissing) {
	t.Helper()
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	z, err := zip.NewReader(bytes.NewReader(raw), int64(len(raw)))
	if err != nil {
		t.Fatal(err)
	}
	var index exportIndex
	var missing []exportMissing
	for _, entry := range z.File {
		in, err := entry.Open()
		if err != nil {
			t.Fatal(err)
		}
		data, err := io.ReadAll(in)
		in.Close()
		if err != nil {
			t.Fatal(err)
		}
		var target any = &index
		if entry.Name == "game-harbor.missing.json" {
			target = &missing
		} else if entry.Name != "modrinth.index.json" {
			t.Fatal("unexpected entry", entry.Name)
		}
		if err = json.Unmarshal(data, target); err != nil {
			t.Fatal(err)
		}
	}
	return raw, index, missing
}

func TestExportForFriends(t *testing.T) {
	f := newExportFixture(t)
	f.add("game mod.jar", `{"id":"game","depends":{"lib":"*","minecraft":"*"}}`, "modrinth", "both")
	f.add("lib.jar", `{"id":"library","provides":["lib"]}`, "", "")
	f.add("view.jar", `{"id":"view","environment":"client"}`, "curseforge", "both")
	f.write(filepath.Join(f.mods, "off.jar.disabled"), "not read")
	rev := f.revision()
	result, err := f.run("export", exportRequest{Revision: rev})
	if err != nil {
		t.Fatal(err)
	}
	raw, index, missing := readExport(t, result["path"].(string))
	code := fmt.Sprintf("GH2.%x", sha512.Sum512(raw))
	message := result["message"].(string)
	if result["code"] != code || strings.Count(message, code) != 1 || strings.Count(message, "GH") != 1 {
		t.Fatal(result)
	}
	if len(index.Files) != 1 || index.Files[0].Path != "mods/game mod.jar" || index.Files[0].Env["server"] != "required" ||
		index.Files[0].Downloads[0] != "https://cdn.modrinth.com/data/AAAAAAAA/versions/BBBBBBBB/game%20mod.jar" ||
		index.Dependencies["fabric-loader"] != "0.20.1" {
		t.Fatalf("%+v", index)
	}
	if len(missing) != 2 || missing[0].Name != "lib.jar" || missing[0].Side != "both" ||
		missing[1].Side != "client" || missing[1].CurseProject != 1000 || missing[1].CurseFile != 2000 || missing[1].CurseSlug != "view" {
		t.Fatalf("%+v", missing)
	}
	if bytes.Contains(raw, []byte("Private")) || strings.Contains(message, "Private") {
		t.Fatal("the profile name was shared")
	}
	again, err := f.run("export", exportRequest{Revision: rev})
	if err != nil || again["path"] != result["path"] || again["code"] != code {
		t.Fatal("the same mods made another file", again, err)
	}
}

func TestExportRejectsChangesAndConflicts(t *testing.T) {
	f := newExportFixture(t)
	f.add("game.jar", `{"id":"game","depends":{"lib":"*"}}`, "modrinth", "both")
	f.add("lib.jar", `{"id":"lib"}`, "modrinth", "both")
	f.add("view.jar", `{"id":"view","environment":"client"}`, "", "")
	rev := f.revision()
	for _, sides := range []map[string]string{{"lib.jar": "client"}, {"view.jar": "server"}, {"other.jar": "both"}, {"lib.jar": "x"}} {
		if _, err := f.run("export", exportRequest{Revision: rev, Sides: sides}); err == nil {
			t.Fatal("accepted", sides)
		}
	}
	f.add("lib.jar", `{"id":"lib","version":"2"}`, "", "")
	if _, err := f.run("export", exportRequest{Revision: rev}); err == nil || err.Error() != errExportChanged.Error() {
		t.Fatal(err)
	}
	// The old metadata names different bytes, so it no longer supplies a link.
	result, err := f.run("inspect", exportRequest{})
	if err != nil || result["mods"].([]any)[1].(map[string]any)["available"] != false {
		t.Fatal(result, err)
	}
	f.add("copy.jar", `{"id":"lib"}`, "", "")
	if _, err := f.run("export", exportRequest{Revision: f.revision()}); err == nil || !strings.Contains(err.Error(), "same mod") {
		t.Fatal(err)
	}
	if entries, _ := os.ReadDir(f.saves); len(entries) != 0 {
		t.Fatal("a rejected pack was saved")
	}
}

func TestExportPreparesServer(t *testing.T) {
	f := newExportFixture(t)
	f.add("game.jar", `{"id":"game"}`, "modrinth", "both")
	f.add("view.jar", `{"id":"view","environment":"client"}`, "", "")
	for range 2 { // Preparing again reuses the same entry.
		result, err := f.run("prepare", exportRequest{Revision: f.revision()})
		if err != nil || result["index"] != float64(1) || len(f.a.packs) != 2 {
			t.Fatal(result, err)
		}
	}
	pack := f.a.packs[1]
	if pack.Loader != "0.20.1" || len(pack.Mods) != 1 || pack.Mods[0].URL == "" {
		t.Fatalf("%+v", pack)
	}
	if _, err := minecraft.Create(f.home, "Friday", pack); err != nil {
		t.Fatal("the prepared pack can't make a world", err)
	}

	local := f.add("local.jar", `{"id":"local"}`, "", "")
	q := exportRequest{Revision: f.revision(), Sides: map[string]string{"local.jar": "both"}}
	old := exportLocalMods
	defer func() { exportLocalMods = old }()
	exportLocalMods = false
	if _, err := f.run("prepare", q); err == nil || !strings.Contains(err.Error(), "local.jar") || len(f.a.packs) != 2 {
		t.Fatal(err)
	}
	exportLocalMods = true
	staged := filepath.Join(f.home, exportCache, fmt.Sprintf("%x.jar", sha512.Sum512(local)))
	for range 2 { // The second pass repairs a damaged copy.
		if _, err := f.run("prepare", q); err != nil {
			t.Fatal(err)
		}
		if data, err := os.ReadFile(staged); err != nil || !bytes.Equal(data, local) {
			t.Fatal("staged bytes differ", err)
		}
		f.write(staged, "damaged")
	}
	if entries, _ := os.ReadDir(filepath.Dir(staged)); len(entries) != 1 {
		t.Fatal("temporary files were left behind")
	}
	if pack = f.a.packs[2]; len(pack.Mods) != 2 || pack.Mods[1].URL != "harbor-local:"+pack.Mods[1].SHA512 {
		t.Fatalf("%+v", pack)
	}
}

func TestExportClientPackUsesVanillaServer(t *testing.T) {
	f := newExportFixture(t)
	f.add("view.jar", `{"id":"view","environment":"client"}`, "modrinth", "client")
	if _, err := f.run("prepare", exportRequest{Revision: f.revision()}); err != nil {
		t.Fatal(err)
	}
	pack := f.a.packs[1]
	if pack.Loader != "" || len(pack.Mods) != 0 || pack.Game != "26.3" {
		t.Fatalf("%+v", pack)
	}
	if _, err := minecraft.Create(f.home, "Friday", pack); err != nil {
		t.Fatal(err)
	}
}

func TestExportPublishedCode(t *testing.T) {
	f := newExportFixture(t)
	mod := f.add("game.jar", `{"id":"game"}`, "modrinth", "both")
	if _, err := f.run("published", exportRequest{Revision: f.revision()}); err == nil {
		t.Fatal("accepted a profile that is not from Modrinth")
	}
	f.write(filepath.Join(f.instance, "instance.cfg"), "[General]\nManagedPack=true\nManagedPackType=modrinth\nManagedPackID=PPPPPPPP\nManagedPackVersionID=VVVVVVVV\n")
	index := func(loader string) []byte {
		return modArchive(t, "modrinth.index.json", fmt.Sprintf(`{"formatVersion":1,"game":"minecraft","name":"Pack","versionId":"1",
			"dependencies":{"minecraft":"26.3","fabric-loader":"%s"},"files":[{"path":"mods/game.jar","hashes":{"sha1":"%x","sha512":"%x"},
			"downloads":["https://cdn.modrinth.com/data/AAAAAAAA/versions/BBBBBBBB/game.jar"],"fileSize":%d}]}`, loader, sha1.Sum(mod), sha512.Sum512(mod), len(mod)))
	}
	pack := index("0.20.1")
	stubMods(t, func(r *http.Request) (int, string) {
		switch r.URL.Host + r.URL.Path {
		case "api.modrinth.com/v2/project/PPPPPPPP":
			return 200, `{"id":"PPPPPPPP","status":"approved","project_type":"modpack","title":"Public pack","server_side":"unsupported"}`
		case "api.modrinth.com/v2/version/VVVVVVVV":
			return 200, fmt.Sprintf(`{"id":"VVVVVVVV","project_id":"PPPPPPPP","status":"listed","environment":"client_only","game_versions":["26.3"],
				"loaders":["fabric"],"files":[{"primary":true,"filename":"a.mrpack","url":"https://cdn.modrinth.com/data/PPPPPPPP/versions/VVVVVVVV/a.mrpack",
				"size":%d,"hashes":{"sha512":"%x"}}]}`, len(pack), sha512.Sum512(pack))
		case "cdn.modrinth.com/data/PPPPPPPP/versions/VVVVVVVV/a.mrpack":
			return 200, string(pack)
		}
		return 404, ""
	})
	result, err := f.run("published", exportRequest{Revision: f.revision()})
	want := fmt.Sprintf("GH1.PPPPPPPP.VVVVVVVV.26.3.0.20.1.%x", sha512.Sum512(pack))
	if err != nil || result["code"] != want || result["added"] != float64(0) || result["removed"] != float64(0) ||
		strings.Count(result["message"].(string), "GH1.") != 1 {
		t.Fatal(result, err)
	}
	f.add("extra.jar", `{"id":"extra"}`, "", "")
	if result, err = f.run("published", exportRequest{Revision: f.revision()}); err != nil || result["added"] != float64(1) {
		t.Fatal(result, err)
	}
	pack = index("0.19.0")
	if _, err = f.run("published", exportRequest{Revision: f.revision()}); err == nil || !strings.Contains(err.Error(), "different") {
		t.Fatal(err)
	}
}

func TestPrismMetadataIsStrict(t *testing.T) {
	good, err := parsePrismMetadata([]byte("a = 'x' # note\r\nn = 7\r\nb = true\r\nlist = [\r\n 'q=1'\r\n]\r\n[t.u]\r\na = \"y\\u0041\"\r\n"))
	if err != nil || good["a"] != "x" || good["n"] != int64(7) || good["b"] != true || good["t.u.a"] != "yA" {
		t.Fatal(good, err)
	}
	for _, raw := range []string{"a = 'x'\na = 'y'", "[t]\n[t]", "a = '''\nb'''", "a = 'x' b", "a", "a = \"x", "\xff = 1"} {
		if value, err := parsePrismMetadata([]byte(raw)); err == nil {
			t.Fatalf("accepted %q as %v", raw, value)
		}
	}
	// Prism records for other hosts, projects or path tricks give no source.
	hash := strings.Repeat("a", 128)
	for _, link := range []string{
		"https://cdn.modrinth.com.example/data/AAAAAAAA/versions/BBBBBBBB/a.jar",
		"https://cdn.modrinth.com/data/CCCCCCCC/versions/BBBBBBBB/a.jar",
		"https://cdn.modrinth.com/data/AAAAAAAA/versions/BBBBBBBB/..%2fa.jar",
		"https://cdn.modrinth.com/data/AAAAAAAA/versions/BBBBBBBB/a.jar?x=1",
	} {
		record := map[string]any{"download.hash-format": "sha512", "download.hash": hash, "download.mode": "url", "download.url": link,
			"update.modrinth.mod-id": "AAAAAAAA", "update.modrinth.version": "BBBBBBBB"}
		if source, ok := exportOrigin(record, "", hash); ok {
			t.Fatal("accepted", link, source)
		}
	}
}

func TestUltimateVanillaSharing(t *testing.T) {
	file := os.Getenv("HARBOR_ULTIMATE_VANILLA")
	if file == "" {
		t.Skip("set HARBOR_ULTIMATE_VANILLA for the original published file")
	}
	data, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	mods, err := publishedMods(data, &exportProfile{Minecraft: "26.4.1", Loader: "0.20.1", project: "kUSmramu", release: "6aL9CY00"})
	if err != nil || len(mods) == 0 {
		t.Fatal("published client mods", len(mods), err)
	}
	t.Log("Active client JARs", len(mods))
}

func TestLegacyPrismOrigin(t *testing.T) {
	hash := strings.Repeat("d", 128)
	meta := map[string]any{"download.hash-format": "sha512", "download.hash": hash, "download.mode": "url", "download.url": "https://cdn.modrinth.com/data/sGmHWmeL/versions/1.1.1%2B1.17/mixintrace-1.1.1%2B1.17.jar", "update.modrinth.mod-id": "sGmHWmeL", "update.modrinth.version": "LGYOH4RN", "x-prismlauncher-version-number": "1.1.1+1.17"}
	if source, ok := exportOrigin(meta, "", hash); !ok || source.URL != meta["download.url"] {
		t.Fatal("lost verified legacy URL")
	}
	record := map[string]string{}
	for k, v := range meta {
		record[k] = v.(string)
	}
	if id, release := sourceOrigin(record, sourceMeta{sha512: hash}); id != "modrinth/sGmHWmeL" || release != "LGYOH4RN" {
		t.Fatal(id, release)
	}
	meta["x-prismlauncher-version-number"] = "1.0"
	if _, ok := exportOrigin(meta, "", hash); ok {
		t.Fatal("wrong version number")
	}
}

func TestFOClientSharing(t *testing.T) {
	const extra = "overrides/config/crash_assistant/scripts/log_analysis/blame-mods.jexl"
	if !exportHelperSkips(exportOptimize, "WeBjFcra", extra) || exportHelperSkips(exportOptimize, "WeBjFcra", extra+".txt") || exportHelperSkips("other123", "WeBjFcra", extra) || exportHelperSkips(exportOptimize, "newer123", extra) {
		t.Fatal("unexpected helper exclusion")
	}
	if file := os.Getenv("HARBOR_FO16"); file != "" {
		data, err := os.ReadFile(file)
		if err != nil {
			t.Fatal(err)
		}
		mods, err := publishedMods(data, &exportProfile{Minecraft: "26.4.1", Loader: "0.20.1", project: exportOptimize, release: "WeBjFcra"})
		if err != nil || len(mods) == 0 {
			t.Fatal(len(mods), err)
		}
		t.Log("FO client mods", len(mods))
	}
}
