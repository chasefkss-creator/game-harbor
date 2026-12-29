package main

import (
	"archive/zip"
	"bytes"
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

type modTransport func(*http.Request) (int, string)

func (f modTransport) RoundTrip(r *http.Request) (*http.Response, error) {
	status, body := f(r)
	return &http.Response{StatusCode: status, Header: http.Header{}, Body: io.NopCloser(strings.NewReader(body)), Request: r}, nil
}

func stubMods(t *testing.T, f modTransport) {
	old := modHTTP.Transport
	modHTTP.Transport = f
	t.Cleanup(func() { modHTTP.Transport = old })
}

// runMods follows the same job polling as mods.js and returns decoded JSON.
func runMods(t *testing.T, a *app, operation string, q modRequest) (map[string]any, error) {
	t.Helper()
	deadline := time.Now().Add(20 * time.Second)
	if operation == "download" {
		deadline = time.Now().Add(5 * time.Minute)
	}
	for {
		payload, _ := json.Marshal(q)
		value, err := a.mods(operation, string(payload))
		if err != nil {
			return nil, err
		}
		raw, err := json.Marshal(value)
		if err != nil {
			t.Fatal(err)
		}
		var result map[string]any
		if err = json.Unmarshal(raw, &result); err != nil {
			t.Fatal(err)
		}
		job, waiting := result["job"].(string)
		if !waiting {
			return result, nil
		}
		if time.Now().After(deadline) {
			t.Fatal("mod job timed out")
		}
		operation, q = "poll", modRequest{Job: job}
		time.Sleep(5 * time.Millisecond)
	}
}

func modArchive(t *testing.T, name, body string) []byte {
	t.Helper()
	var out bytes.Buffer
	z := zip.NewWriter(&out)
	w, err := z.Create(name)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = w.Write([]byte(body)); err != nil {
		t.Fatal(err)
	}
	if err = z.Close(); err != nil {
		t.Fatal(err)
	}
	return out.Bytes()
}

func TestModrinthImport(t *testing.T) {
	index := `{"formatVersion":1,"game":"minecraft","name":"Test pack","dependencies":{"minecraft":"26.3","fabric-loader":"0.20.1"},
		"files":[{"path":"mods/a.jar","env":{"server":"required"},"hashes":{"sha512":"` + strings.Repeat("a", 128) + `"},
		"downloads":["https://cdn.modrinth.com/data/AAAAAAAA/versions/BBBBBBBB/a.jar"],"fileSize":10}]}`
	pack := modArchive(t, "modrinth.index.json", index)
	body := pack
	var manualRows string
	release := fmt.Sprintf(`{"id":"VVVVVVVV","project_id":"PPPPPPPP","name":"One","version_number":"1","status":"listed",
		"version_type":"release","game_versions":["26.3"],"loaders":["fabric"],"files":[{"primary":true,"filename":"test 1.mrpack",
		"url":"https://cdn.modrinth.com/data/PPPPPPPP/versions/VVVVVVVV/test%%201.mrpack","size":%d,"hashes":{"sha512":"%x"}}]}`,
		len(pack), sha512.Sum512(pack))
	stubMods(t, func(r *http.Request) (int, string) {
		switch r.URL.Host + r.URL.Path {
		case "api.modrinth.com/v2/search":
			return 200, `{"hits":[
				{"project_id":"PPPPPPPP","project_type":"modpack","title":"Good","categories":["fabric"],"versions":["26.3"]},
				{"project_id":"CCCCCCCC","project_type":"modpack","title":"Client","server_side":"unsupported","categories":["fabric"],"versions":["26.3"]}]}`
		case "api.modrinth.com/v2/project/PPPPPPPP":
			return 200, `{"id":"PPPPPPPP","status":"approved","project_type":"modpack"}`
		case "api.modrinth.com/v2/project/PPPPPPPP/version":
			return 200, "[" + manualRows + release + "]"
		case "api.modrinth.com/v2/version/VVVVVVVV":
			return 200, release
		case "cdn.modrinth.com/data/PPPPPPPP/versions/VVVVVVVV/test 1.mrpack":
			return 200, string(body)
		}
		return 404, ""
	})
	a := &app{home: t.TempDir(), packs: []minecraft.Pack{minecraft.Vanilla("")}}
	found, err := runMods(t, a, "search", modRequest{Game: "26.3"})
	if err != nil || len(found["results"].([]any)) != 2 {
		t.Fatal(found, err)
	}
	q := modRequest{Game: "26.3", Project: "PPPPPPPP", Version: "VVVVVVVV"}
	versions, err := runMods(t, a, "versions", q)
	if err != nil || len(versions["versions"].([]any)) != 1 {
		t.Fatal(versions, err)
	}
	for range 2 { // Importing again reuses the same entry.
		result, err := runMods(t, a, "import", q)
		if err != nil || result["index"] != float64(1) || len(a.packs) != 2 || a.packs[1].Name != "Test pack" {
			t.Fatal(result, err, a.packs)
		}
	}
	saved, err := minecraft.DownloadedPacks(a.home)
	if err != nil || len(saved) != 1 || saved[0].SyncCode != fmt.Sprintf("GH1.PPPPPPPP.VVVVVVVV.26.3.0.20.1.%x", sha512.Sum512(pack)) {
		t.Fatal("missing persisted pack or sync code", err)
	}
	// A multi-tag release can target the second listed version.
	single := release
	release = strings.Replace(single, `["26.3"]`, `["26.4.1","26.3"]`, 1)
	auto := q
	auto.Game = ""
	listed, err := runMods(t, a, "versions", auto)
	if err != nil {
		t.Fatal(err)
	}
	choice := listed["versions"].([]any)[0].(map[string]any)
	if choice["game"] != "" || choice["supported"] != true {
		t.Fatal(choice)
	}
	multi := &app{}
	if _, err := runMods(t, multi, "import", auto); err != nil || len(multi.packs) != 1 || multi.packs[0].Game != "26.3" || multi.packs[0].SyncCode != saved[0].SyncCode {
		t.Fatal("manifest not selected", err, multi.packs)
	}
	strict := q
	strict.Game = "26.4.1"
	if _, err := runMods(t, multi, "import", strict); err == nil {
		t.Fatal("ignored explicit filter")
	}
	release = strings.Replace(single, `["26.3"]`, `["26.4.1"]`, 1)
	if _, err := runMods(t, multi, "import", auto); err == nil {
		t.Fatal("accepted unlisted manifest target")
	}
	release = single
	// The newest compatible download stays selectable beyond the page limit.
	for i := 0; i < 51; i++ {
		manual := strings.ReplaceAll(single, "VVVVVVVV", fmt.Sprintf("M%07d", i))
		manualRows += strings.Replace(manual, `["fabric"]`, `["forge"]`, 1) + ","
	}
	listed, err = runMods(t, a, "versions", auto)
	if err != nil {
		t.Fatal(err)
	}
	rows := listed["versions"].([]any)
	if len(rows) != 50 || rows[49].(map[string]any)["version"] != q.Version {
		t.Fatal("hostable release cut off")
	}
	broken := &app{home: filepath.Join(t.TempDir(), "missing")}
	if _, err := runMods(t, broken, "import", q); err == nil || len(broken.packs) != 0 {
		t.Fatal("exposed a pack after failed persistence")
	}
	body = bytes.Clone(pack)
	body[len(body)/2] ^= 1
	if _, err = runMods(t, a, "import", q); err == nil || !strings.Contains(err.Error(), "checksum") || len(a.packs) != 2 {
		t.Fatal("accepted a changed pack", err)
	}
	if _, err = runMods(t, a, "import", modRequest{Game: "26.3", Project: "../../x", Version: "VVVVVVVV"}); err == nil {
		t.Fatal("accepted an invalid project")
	}
}

func TestModrinthRejectsOtherHosts(t *testing.T) {
	var r modrinthRelease
	raw := `{"id":"VVVVVVVV","project_id":"PPPPPPPP","status":"listed","game_versions":["26.3"],"loaders":["fabric"],
		"files":[{"primary":true,"filename":"a.mrpack","url":"https://example.com/a.mrpack","size":9,"hashes":{"sha512":"` + strings.Repeat("a", 128) + `"}}]}`
	if err := json.Unmarshal([]byte(raw), &r); err != nil {
		t.Fatal(err)
	}
	if _, err := r.download("PPPPPPPP", "26.3"); err == nil {
		t.Fatal("accepted another host")
	}
}

func TestPrismReview(t *testing.T) {
	data := t.TempDir()
	t.Setenv("APPDATA", data)
	a := &app{}
	empty, err := runMods(t, a, "prism", modRequest{})
	if err != nil || len(empty["profiles"].([]any)) != 0 {
		t.Fatal(empty, err)
	}
	instance := filepath.Join(data, "PrismLauncher", "instances", "Friends")
	mods := filepath.Join(instance, "minecraft", "mods")
	if err := os.MkdirAll(mods, 0700); err != nil {
		t.Fatal(err)
	}
	for path, body := range map[string][]byte{
		filepath.Join(instance, "instance.cfg"):  []byte("[General]\r\nname=Friday\r\n"),
		filepath.Join(instance, "mmc-pack.json"): []byte(`{"components":[{"uid":"net.minecraft","version":"26.3"},{"uid":"net.fabricmc.fabric-loader","version":"0.20.1"}]}`),
		filepath.Join(mods, "a.jar"):             modArchive(t, "fabric.mod.json", "{\"id\":\"one\",\"description\":\"two\nlines\",\"environment\":\"client\",\"depends\":{\"minecraft\":\"*\",\"lib\":\"*\"}}"),
		filepath.Join(mods, "b.jar"):             modArchive(t, "fabric.mod.json", `{"id":"one"}`),
		filepath.Join(mods, "c.jar.disabled"):    modArchive(t, "fabric.mod.json", `{"id":"one"}`),
		filepath.Join(mods, "d.jar"):             []byte("not a zip"),
	} {
		if err := os.WriteFile(path, body, 0600); err != nil {
			t.Fatal(err)
		}
	}
	listed, err := runMods(t, a, "prism", modRequest{})
	if err != nil || listed["profiles"].([]any)[0].(map[string]any)["name"] != "Friday" {
		t.Fatal(listed, err)
	}
	result, err := runMods(t, a, "review", modRequest{Instance: "Friends"})
	if err != nil {
		t.Fatal(err)
	}
	rows := result["mods"].([]any)
	if len(rows) != 4 {
		t.Fatal(rows)
	}
	for i, want := range []string{"lib", "Duplicate of a.jar", "", "not a readable JAR"} {
		problem := rows[i].(map[string]any)["problem"].(string)
		if (want == "" && problem != "") || !strings.Contains(problem, want) {
			t.Fatalf("row %d: %q", i, problem)
		}
	}
	for _, id := range []string{"", "..", `..\Friends`, "C:x", "missing"} {
		if _, err := runMods(t, a, "review", modRequest{Instance: id}); err == nil {
			t.Fatalf("accepted %q", id)
		}
	}
}

func TestWorkshopLookup(t *testing.T) {
	for value, want := range map[string]string{
		"123": "123",
		"https://steamcommunity.com/sharedfiles/filedetails/?id=456":        "456",
		"https://steamcommunity.com/workshop/filedetails/?id=7&searchtext=": "7",
		"http://steamcommunity.com/sharedfiles/filedetails/?id=4":           "",
		"https://steamcommunity.com.example/sharedfiles/filedetails/?id=4":  "",
		"https://steamcommunity.com/sharedfiles/filedetails/?id=4&id=5":     "",
		"0": "",
	} {
		if got, err := workshopTarget(value); got != want || (err == nil) != (want != "") {
			t.Fatalf("%q: %q %v", value, got, err)
		}
	}
	stubMods(t, func(r *http.Request) (int, string) {
		if r.URL.Host != "api.steampowered.com" || r.Method != "POST" || r.ParseForm() != nil {
			return 400, ""
		}
		if strings.Contains(r.URL.Path, "GetCollectionDetails") {
			return 200, `{"response":{"result":1,"collectiondetails":[{"publishedfileid":"10","result":1,"children":[
				{"publishedfileid":"11","filetype":0},{"publishedfileid":"12","filetype":0},{"publishedfileid":"11","filetype":0}]}]}}`
		}
		if r.PostForm.Get("itemcount") != "2" || r.PostForm.Get("publishedfileids[1]") != "12" {
			return 400, ""
		}
		return 200, `{"response":{"result":1,"publishedfiledetails":[
			{"publishedfileid":"11","result":1,"consumer_app_id":108600,"visibility":0,"banned":0,"title":"Town",
			 "description":"[b]Mod ID:[/b] \\Town\r\nMod ID: Town\r\nMod ID: bad;id\r\nMap Folder: Town &amp; Lake\r\nRequired items"},
			{"publishedfileid":"12","result":1,"consumer_app_id":4000,"visibility":0,"banned":false}]}}`
	})
	result, err := runMods(t, &app{}, "workshop", modRequest{Input: "10"})
	if err != nil {
		t.Fatal(err)
	}
	items := result["items"].([]any)
	if len(items) != 1 || len(result["warnings"].([]any)) != 2 {
		t.Fatal(result)
	}
	item := items[0].(map[string]any)
	if fmt.Sprint(item["ids"]) != "[Town]" || fmt.Sprint(item["maps"]) != "[Town & Lake]" || len(item["warnings"].([]any)) != 1 {
		t.Fatal(item)
	}
}

func TestModrinthManualDownload(t *testing.T) {
	folder := t.TempDir()
	old := modDownloads
	modDownloads = func() (string, error) { return folder, nil }
	t.Cleanup(func() { modDownloads = old })
	body := "synthetic client archive"
	original := body
	release := fmt.Sprintf(`{"id":"oGMvaNza","project_id":"IiVeusYY","status":"listed","name":"DreamcraftRPG","loaders":["forge"],"game_versions":["1.20.1"],"environment":"client_only","files":[{"primary":true,"filename":"Dreamcraft 1.mrpack","size":%d,"hashes":{"sha512":"%x"},"url":"https://cdn.modrinth.com/data/IiVeusYY/versions/oGMvaNza/Dreamcraft%%201.mrpack"}]}`, len(body), sha512.Sum512([]byte(body)))
	stubMods(t, func(r *http.Request) (int, string) {
		switch r.URL.Host + r.URL.Path {
		case "api.modrinth.com/v2/search":
			facets := r.URL.Query().Get("facets")
			if strings.Contains(facets, "categories:") {
				return 400, ""
			}
			if strings.Contains(facets, "versions:26.3") {
				return 200, `{"hits":[]}`
			}
			return 200, `{"hits":[{"project_type":"modpack","project_id":"IiVeusYY","title":"DreamcraftRPG","categories":["forge"],"versions":["1.20.1"],"server_side":"unsupported"}]}`
		case "api.modrinth.com/v2/project/IiVeusYY":
			return 200, `{"id":"IiVeusYY","status":"approved","project_type":"modpack","server_side":"unsupported"}`
		case "api.modrinth.com/v2/project/IiVeusYY/version":
			if r.URL.Query().Has("loaders") {
				return 400, ""
			}
			return 200, "[" + release + "]"
		case "api.modrinth.com/v2/version/oGMvaNza":
			return 200, release
		case "cdn.modrinth.com/data/IiVeusYY/versions/oGMvaNza/Dreamcraft 1.mrpack":
			return 200, body
		}
		return 404, ""
	})
	a := &app{home: t.TempDir()}
	for _, game := range []string{"", "26.3"} {
		res, err := runMods(t, a, "search", modRequest{Query: "dreamcraft", Game: game})
		if err != nil || res["game"] != "" || len(res["results"].([]any)) != 1 {
			t.Fatal(res, err)
		}
	}
	q := modRequest{Project: "IiVeusYY", Version: "oGMvaNza"}
	rows, err := runMods(t, a, "versions", q)
	if err != nil {
		t.Fatal(err)
	}
	first := rows["versions"].([]any)[0].(map[string]any)
	if first["fabric"] != false || first["clientOnly"] != true || first["games"] != "1.20.1" {
		t.Fatal(first)
	}
	q.Game = "26.3"
	if _, err = runMods(t, a, "import", q); err == nil {
		t.Fatal("client-only project staged")
	}
	var previous string
	for range 2 {
		res, err := runMods(t, a, "download", q)
		if err != nil {
			t.Fatal(err)
		}
		path := res["path"].(string)
		data, err := os.ReadFile(path)
		if err != nil || string(data) != original || filepath.Dir(filepath.Dir(path)) != folder || filepath.Ext(path) != ".mrpack" || path == previous {
			t.Fatal(path, err)
		}
		previous = path
	}
	body = strings.ToUpper(original)
	if _, err = runMods(t, a, "download", q); err == nil {
		t.Fatal("bad checksum saved")
	}
	if files, _ := os.ReadDir(folder); len(files) != 2 || len(a.packs) != 0 {
		t.Fatal("incomplete download or server modification")
	}
	if !strings.HasSuffix(cursePackSearch("a&b #+"), "?class=modpacks&search=a%26b+%23%2B") {
		t.Fatal("unsafe search link")
	}
}

func TestModrinthDreamcraftLive(t *testing.T) {
	if os.Getenv("GH_MODRINTH_LIVE_TEST") != "1" {
		t.Skip("opt-in public Modrinth search and download")
	}
	folder := t.TempDir()
	old := modDownloads
	modDownloads = func() (string, error) { return folder, nil }
	t.Cleanup(func() { modDownloads = old })
	a := &app{home: t.TempDir()}
	for _, game := range []string{"", "26.3"} {
		res, err := runMods(t, a, "search", modRequest{Query: "dreamcraft", Game: game})
		if err != nil {
			t.Fatal(err)
		}
		found := false
		for _, hit := range res["results"].([]any) {
			if hit.(map[string]any)["project"] == "IiVeusYY" {
				found = true
			}
		}
		if !found {
			t.Fatal("missing DreamcraftRPG")
		}
	}
	q := modRequest{Project: "IiVeusYY", Version: "oGMvaNza"}
	rows, err := runMods(t, a, "versions", q)
	if err != nil || len(rows["versions"].([]any)) == 0 {
		t.Fatal(rows, err)
	}
	t.Log(rows)
	saved, err := runMods(t, a, "download", q)
	if err != nil {
		t.Fatal(err)
	}
	info, err := os.Stat(saved["path"].(string))
	if err != nil || info.Size() != 154088960 || len(a.packs) != 0 {
		t.Fatal("manual archive unavailable", err)
	}
}

func TestModrinthNoFabricToolsForOtherLoaders(t *testing.T) {
	dir := t.TempDir()
	root, err := os.OpenRoot(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()
	if err := os.WriteFile(filepath.Join(dir, "instance.cfg"), []byte("name=Local"), 0600); err != nil {
		t.Fatal(err)
	}
	fabric := `{"uid":"net.fabricmc.fabric-loader","version":"0.20.1"}`
	for _, components := range []string{
		fabric + `,{"uid":"net.neoforged","version":"21.1.90"}`,
		`{"uid":"net.minecraftforge","version":"47.2.17"},` + fabric,
		`{"uid":"net.fabricmc.fabric-loader","version":"0.20.1","disabled":true}`,
	} {
		data := `{"components":[{"uid":"net.minecraft","version":"1.21.1"},` + components + `]}`
		if err := os.WriteFile(filepath.Join(dir, "mmc-pack.json"), []byte(data), 0600); err != nil {
			t.Fatal(err)
		}
		if p, err := readPrismProfile(root, "Local"); err != nil || p.Fabric {
			t.Fatal(p, err)
		}
	}
}
