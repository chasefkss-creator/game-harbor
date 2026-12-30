package main

import (
	"archive/zip"
	"bytes"
	"crypto/sha1"
	"crypto/sha512"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func identifyFixture(t *testing.T) (prismFixture, prismRequest) {
	t.Helper()
	f := newPrismFixture(t)
	old := sourceEnvKey
	sourceEnvKey = ""
	t.Cleanup(func() { sourceEnvKey = old })
	putPrism(t, filepath.Join(f.mods, "a.jar"), []byte("private bytes"))
	putPrism(t, filepath.Join(f.mods, "b.jar.disabled"), []byte("h el\tlo\r\n"))
	record := fmt.Sprintf(`filename = "a.jar"
name = "Mod One"
x-prismlauncher-version-number = "1.2"
[download]
hash-format = "sha512"
hash = "%x"
mode = "url"
url = "https://cdn.modrinth.com/data/Project1/versions/Release1/a.jar"
[update.modrinth]
mod-id = "Project1"
version = "Release1"
`, sha512.Sum512([]byte("private bytes")))
	putPrism(t, filepath.Join(f.mods, ".index", "a.pw.toml"), []byte(record))
	if err := os.Remove(filepath.Join(f.mods, ".index", "b.pw.toml")); err != nil {
		t.Fatal(err)
	}
	rev, ids := f.inspect(t)
	return f, prismRequest{Instance: "Friends", Revision: rev, Source: "local", IDs: []string{ids["a.jar"], ids["b.jar"]}}
}

func identifyRows(t *testing.T, f prismFixture, q prismRequest) map[string]installedMatch {
	t.Helper()
	result, err := f.run(t, "identify", q)
	if err != nil {
		t.Fatal(err)
	}
	raw, _ := json.Marshal(result["matches"])
	if bytes.Contains(raw, []byte("private bytes")) || bytes.Contains(raw, []byte("a.jar")) ||
		bytes.Contains(raw, []byte(f.root)) || (sourceEnvKey != "" && bytes.Contains(raw, []byte(sourceEnvKey))) {
		t.Fatal("private data in results")
	}
	var rows []installedMatch
	if err = json.Unmarshal(raw, &rows); err != nil || len(rows) != len(q.IDs) {
		t.Fatal("missing files", err)
	}
	byID := map[string]installedMatch{}
	for _, r := range rows {
		byID[r.ID] = r
	}
	return byID
}

func TestPrismIdentifyLocal(t *testing.T) {
	stubMods(t, func(*http.Request) (int, string) { t.Error("unexpected network request"); return 400, "" })
	f, q := identifyFixture(t)
	record := fmt.Sprintf("filename='b.jar'\n[download]\nhash-format='sha1'\nhash='%x'\nmode='metadata:curseforge'\n[update.curseforge]\nproject-id=123\nfile-id=456\n", sha1.Sum([]byte("h el\tlo\r\n")))
	putPrism(t, filepath.Join(f.mods, ".index", "b.pw.toml"), []byte(record))
	for _, uid := range []string{"net.fabricmc.fabric-loader", "net.neoforged", "net.minecraftforge", "org.quiltmc.quilt-loader"} {
		putPrism(t, filepath.Join(f.instance, "mmc-pack.json"), []byte(fmt.Sprintf(`{"components":[{"uid":"net.minecraft","version":"1.21.4"},{"uid":"%s","version":"1"}]}`, uid)))
		q.Revision, _ = f.inspect(t)
		rows := identifyRows(t, f, q)
		a, b := rows[q.IDs[0]], rows[q.IDs[1]]
		if a.Source != "modrinth" || a.Via != "prism" || a.Project != "Project1" || a.Release != "Release1" || a.Number != "1.2" ||
			b.Source != "curseforge" || b.Project != "123" || b.Release != "456" {
			t.Fatal(rows)
		}
		online := q
		online.Source, online.Confirm = "modrinth", true
		identifyRows(t, f, online) // No unknown files.
	}
	putPrism(t, filepath.Join(f.mods, ".index", "duplicate.pw.toml"), []byte(record))
	if got := identifyRows(t, f, q)[q.IDs[1]].State; got != "ambiguous" {
		t.Fatal(got)
	}
	putPrism(t, filepath.Join(f.mods, "a.jar"), []byte("changed"))
	if _, err := f.run(t, "identify", q); err == nil {
		t.Fatal("accepted old snapshot")
	}
	rev, ids := f.inspect(t)
	q.Revision, q.IDs[0] = rev, ids["a.jar"]
	if got := identifyRows(t, f, q)[q.IDs[0]].State; got != "stale" {
		t.Fatal(got)
	}
}

func TestPrismIdentifyOnline(t *testing.T) {
	f, q := identifyFixture(t)
	q.Source = "modrinth"
	var status int
	var reply, wantURL, wantBody, key string
	requests := 0
	stubMods(t, func(r *http.Request) (int, string) {
		requests++
		body, err := io.ReadAll(r.Body)
		if err != nil || r.URL.String() != wantURL || r.Method != "POST" || r.Header.Get("x-api-key") != key ||
			r.Header.Get("Content-Type") != "application/json" || string(body) != wantBody {
			t.Error("unexpected request", r.URL, string(body))
		}
		return status, reply
	})
	if _, err := f.run(t, "identify", q); err == nil {
		t.Fatal("no online consent")
	}
	q.Confirm = true
	for _, invalid := range []prismRequest{
		{Source: "curseforge", Confirm: true, Instance: q.Instance, Revision: q.Revision, IDs: q.IDs}, // No key.
		{Source: "modrinth", Confirm: true, Instance: q.Instance, Revision: q.Revision, IDs: []string{"b.jar.disabled"}},
		{Source: "modrinth", Confirm: true, Instance: q.Instance, Revision: q.Revision, IDs: make([]string, 51)},
	} {
		if _, err := f.run(t, "identify", invalid); err == nil {
			t.Fatal("invalid request accepted")
		}
	}
	raw := []byte("h el\tlo\r\n")
	digest := fmt.Sprintf("%x", sha512.Sum512(raw))
	wantURL = "https://api.modrinth.com/v2/version_files"
	wantBody = fmt.Sprintf(`{"algorithm":"sha512","hashes":["%s"]}`, digest)
	status = 200
	reply = fmt.Sprintf(`{"%s":{"id":"Release2","project_id":"Project2","version_number":"2","status":"listed","files":[{"size":%d,"filename":"published.jar","primary":false,"hashes":{"sha512":"%s"}}]}}`, digest, len(raw), digest)
	rows := identifyRows(t, f, q)
	if requests != 1 || rows[q.IDs[0]].Via != "prism" || rows[q.IDs[1]].Release != "Release2" {
		t.Fatal(rows)
	}
	if rows[q.IDs[1]].Archived {
		t.Fatal("listed release labelled archived")
	}
	listed := reply
	reply = strings.Replace(listed, `"status":"listed"`, `"status":"archived"`, 1)
	if got := identifyRows(t, f, q)[q.IDs[1]]; got.State != "matched" || got.Release != "Release2" || !got.Archived {
		t.Fatal(got)
	}
	for _, hidden := range []string{"draft", "unlisted", "scheduled", "unknown"} {
		reply = strings.Replace(listed, `"status":"listed"`, `"status":"`+hidden+`"`, 1)
		if got := identifyRows(t, f, q)[q.IDs[1]].State; got != "unknown" {
			t.Fatal(hidden, got)
		}
	}
	reply = strings.Replace(listed, `"sha512":"`+digest, `"sha512":"other`, 1)
	if got := identifyRows(t, f, q)[q.IDs[1]].State; got != "unknown" {
		t.Fatal(got)
	}
	q.Source = "curseforge"
	key = "synthetic-key-for-tests"
	sourceEnvKey = key
	wantURL = "https://api.curseforge.com/v1/fingerprints/432"
	wantBody = `{"fingerprints":[2788266382]}`
	file := fmt.Sprintf(`{"id":123,"file":{"id":555,"modId":123,"gameId":432,"fileLength":%d,"fileName":"published.jar","displayName":"Two","fileStatus":4,"isAvailable":true,"fileFingerprint":2788266382,"hashes":[{"algo":1,"value":"%x"}]}}`, len(raw), sha1.Sum(raw))
	reply = fmt.Sprintf(`{"data":{"exactMatches":[%s]}}`, file)
	if got := identifyRows(t, f, q)[q.IDs[1]]; got.Release != "555" || got.Via != "online" {
		t.Fatal(got)
	}
	reply = fmt.Sprintf(`{"data":{"exactMatches":[%s,%s]}}`, file, file)
	if got := identifyRows(t, f, q)[q.IDs[1]].State; got != "ambiguous" {
		t.Fatal(got)
	}
	reply = fmt.Sprintf(`{"data":{"exactMatches":[%s],"partialMatches":[%s]}}`, strings.Replace(file, `"value":"`, `"value":"wrong`, 1), file)
	if got := identifyRows(t, f, q)[q.IDs[1]].State; got != "unknown" {
		t.Fatal(got)
	}
	for _, code := range []int{302, 401, 429, 500, 200} {
		status = code
		reply = fmt.Sprintf(`{"data":{"exactMatches":[],"error":"%s"}}`, key)
		if _, err := f.run(t, "identify", q); err == nil || !strings.Contains(err.Error(), "incomplete") || strings.Contains(err.Error(), key) {
			t.Fatal("unsafe provider failure", err)
		}
	}
}

func TestPrismIdentifyFingerprint(t *testing.T) {
	for value, want := range map[string]uint32{"hello": 2788266382, "h el\tlo\r\n": 2788266382, "hello!": 1699130272, "hello!!": 2965434741, "hello!!!": 1857649207, strings.Repeat("a", 1048577): 3252030658} {
		var normalized curseLength
		_, _ = normalized.Write([]byte(value))
		got, err := curseFingerprint(strings.NewReader(value), normalized)
		if err != nil || got != want {
			t.Fatal(len(value), got, err)
		}
	}
}

func TestPrismIdentifyDescriptors(t *testing.T) {
	f, q := identifyFixture(t)
	stubMods(t, func(*http.Request) (int, string) { t.Error("unexpected network request"); return 400, "" })
	for _, tc := range []struct {
		file, body string
		want       []installedDescriptor
	}{
		{"fabric.mod.json", `{"id":"example","version":"1","name":"Example\u202e\n Mod","project":"fake"}`,
			[]installedDescriptor{{"Fabric", "example", "Example Mod", "1"}}},
		{"quilt.mod.json", `{"quilt_loader":{"id":"quilt","metadata":{"name":"Quilt mod"},"version":"2"}}`,
			[]installedDescriptor{{"Quilt", "quilt", "Quilt mod", "2"}}},
		{"META-INF/mods.toml", `modLoader="javafml"
[[mods]]
modId = "one"
displayName = 'First' # comment
version = "1.5"
description = """
[[mods]]
modId = "decoy"
"""
[[mods]]
modId = "two"
version = "${file.jarVersion}"
[[dependencies.two]]
modId = "required"`,
			[]installedDescriptor{{"Forge", "one", "First", "1.5"}, {"Forge", "two", "two", ""}}},
		{"META-INF/neoforge.mods.toml", "[[mods]]\nmodId = 'neo'\nversion = '3'\n",
			[]installedDescriptor{{"NeoForge", "neo", "neo", "3"}}},
		{"mcmod.info", `{"modList":[{"modid":"A","name":"Legacy"},{"modid":"B","version":"1.2"}]}`,
			[]installedDescriptor{{"Legacy Forge", "A", "Legacy", ""}, {"Legacy Forge", "B", "B", "1.2"}}},
		{"mcmod.info", `[{"modid":"old"}]`, []installedDescriptor{{"Legacy Forge", "old", "old", ""}}},
		{"subdir/fabric.mod.json", `{"id":"hidden"}`, nil},
		{"fabric.mod.json", `{"id":"../bad"}`, nil},
		{"fabric.mod.json", `{"id":"large"}` + strings.Repeat(" ", 128<<10), nil},
		{"META-INF/mods.toml", "[[mods]]\nmodId = 'bad'\nmodId = 'again'", nil},
	} {
		t.Run(tc.file, func(t *testing.T) {
			putPrism(t, filepath.Join(f.mods, "b.jar.disabled"), modArchive(t, tc.file, tc.body))
			rev, ids := f.inspect(t)
			q.Revision, q.IDs = rev, []string{ids["b.jar"]}
			row := identifyRows(t, f, q)[ids["b.jar"]]
			if row.State != "unknown" || row.Source != "" || row.Project != "" || !slices.Equal(row.Descriptors, tc.want) {
				t.Fatal(row)
			}
		})
	}
}

func TestPrismIdentifyDescriptorStillChecksOnline(t *testing.T) {
	f, q := identifyFixture(t)
	raw := modArchive(t, "fabric.mod.json", `{"id":"hidden","name":"Secret title"}`)
	putPrism(t, filepath.Join(f.mods, "b.jar.disabled"), raw)
	rev, ids := f.inspect(t)
	q.Revision, q.IDs = rev, []string{ids["b.jar"]}
	q.Source, q.Confirm = "modrinth", true
	sent := false
	stubMods(t, func(r *http.Request) (int, string) {
		body, err := io.ReadAll(r.Body)
		if err != nil || string(body) != fmt.Sprintf(`{"algorithm":"sha512","hashes":["%x"]}`, sha512.Sum512(raw)) {
			t.Error("unexpected request")
		}
		sent = true
		return 200, "{}"
	})
	if got := identifyRows(t, f, q)[q.IDs[0]]; got.State != "unknown" || !sent {
		t.Fatal(got)
	}
}

func TestPrismIdentifyIgnoresUnusableEntries(t *testing.T) {
	f, q := identifyFixture(t)
	var raw bytes.Buffer
	jar := zip.NewWriter(&raw)
	add := func(name, body string, mode os.FileMode) {
		header := &zip.FileHeader{Name: name}
		header.SetMode(mode)
		w, err := jar.CreateHeader(header)
		if err != nil {
			t.Fatal(err)
		}
		if _, err = io.WriteString(w, body); err != nil {
			t.Fatal(err)
		}
	}
	add("fabric.mod.json", `{"id":"first"}`, 0600)
	add("fabric.mod.json", `{"id":"duplicate"}`, 0600)
	add("quilt.mod.json", `{"quilt_loader":{"id":"link"}}`, os.ModeSymlink|0777)
	add("META-INF/neoforge.mods.toml", "[[mods]]\nmodId='real'", 0600)
	var legacy []map[string]string
	for i := 0; i < 20; i++ {
		legacy = append(legacy, map[string]string{"modid": fmt.Sprintf("old%d", i), "name": strings.Repeat("x", 500)})
	}
	data, err := json.Marshal(legacy)
	if err != nil {
		t.Fatal(err)
	}
	add("mcmod.info", string(data), 0600)
	if err = jar.Close(); err != nil {
		t.Fatal(err)
	}
	putPrism(t, filepath.Join(f.mods, "a.jar"), raw.Bytes())
	rev, ids := f.inspect(t)
	q.Revision, q.IDs = rev, []string{ids["a.jar"]}
	row := identifyRows(t, f, q)[q.IDs[0]]
	if row.State != "stale" || len(row.Descriptors) != 16 || row.Descriptors[0].ModID != "real" ||
		row.Descriptors[1].ModID != "old0" || len(row.Descriptors[1].Name) != 100 {
		t.Fatal(row)
	}
}
