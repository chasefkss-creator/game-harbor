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
	deadline := time.Now().Add(10 * time.Second)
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
			return 200, "[" + release + "]"
		case "api.modrinth.com/v2/version/VVVVVVVV":
			return 200, release
		case "cdn.modrinth.com/data/PPPPPPPP/versions/VVVVVVVV/test 1.mrpack":
			return 200, string(body)
		}
		return 404, ""
	})
	a := &app{packs: []minecraft.Pack{minecraft.Vanilla("")}}
	found, err := runMods(t, a, "search", modRequest{Game: "26.3"})
	if err != nil || len(found["results"].([]any)) != 1 {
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
