package main

import (
	"bytes"
	"crypto/sha1"
	"crypto/sha512"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func runSources(t *testing.T, a *app, op string, q sourceRequest) (map[string]any, error) {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for {
		payload, _ := json.Marshal(q)
		value, err := a.sources(op, string(payload))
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
			t.Fatal("source job timed out")
		}
		op, q = "poll", sourceRequest{Job: job}
		time.Sleep(5 * time.Millisecond)
	}
}

// sourceFixture makes a Fabric 26.3 profile and records calls to the copy function.
func sourceFixture(t *testing.T) (a *app, mods, downloads string, copies *[]map[string][]byte) {
	t.Helper()
	data := t.TempDir()
	t.Setenv("APPDATA", data)
	instance := filepath.Join(data, "PrismLauncher", "instances", "Friends")
	mods, downloads = filepath.Join(instance, "minecraft", "mods"), filepath.Join(data, "Downloads")
	for _, dir := range []string{mods, downloads} {
		if err := os.MkdirAll(dir, 0700); err != nil {
			t.Fatal(err)
		}
	}
	putSource(t, filepath.Join(instance, "instance.cfg"), []byte("[General]\nname=Friday\n"))
	putSource(t, filepath.Join(instance, "mmc-pack.json"), []byte(`{"components":[{"uid":"net.minecraft","version":"26.3"},{"uid":"net.fabricmc.fabric-loader","version":"0.20.1"}]}`))
	putSource(t, filepath.Join(mods, "old.jar"), modArchive(t, "fabric.mod.json", `{"id":"old"}`))
	copies = &[]map[string][]byte{}
	oldCopy, oldDownloads, oldKey := sourcesCopy, sourceDownloads, sourceEnvKey
	sourcesCopy = func(id, name string, extras map[string][]byte) (string, error) {
		if id != "Friends" {
			return "", errors.New("wrong profile")
		}
		*copies = append(*copies, extras)
		return name, nil
	}
	sourceDownloads = func() (string, error) { return downloads, nil }
	sourceEnvKey = ""
	t.Cleanup(func() { sourcesCopy, sourceDownloads, sourceEnvKey = oldCopy, oldDownloads, oldKey })
	return &app{home: t.TempDir()}, mods, downloads, copies
}

func putSource(t *testing.T, path string, data []byte) {
	t.Helper()
	if err := os.WriteFile(path, data, 0600); err != nil {
		t.Fatal(err)
	}
}

func modrinthRow(project, release, file string, jar []byte, deps string) string {
	return fmt.Sprintf(`{"id":%q,"project_id":%q,"name":"One","version_number":"1.0","status":"listed","version_type":"release",
		"date_published":"2026-10-01T10:00:00.5Z","game_versions":["26.3"],"loaders":["fabric"],"dependencies":[%s],
		"files":[{"primary":true,"filename":%q,"url":"https://cdn.modrinth.com/data/%s/versions/%s/%s","size":%d,
		"hashes":{"sha1":"%x","sha512":"%x"}}]}`, release, project, deps, file, project, release, file, len(jar), sha1.Sum(jar), sha512.Sum512(jar))
}

func TestSourceConflictReview(t *testing.T) {
	profile := sourceProfile{jars: map[string]sourceJar{
		"lib.jar": {project: "modrinth/Library1", release: "Release1", file: "Lib.jar"},
	}, files: map[string]bool{"lib.jar": true}}
	top := sourceItem{source: "modrinth", project: "Example1", release: "Example2", file: "demo.jar", link: "verified",
		deps: []sourceDep{{"Library1", "Release1"}}, conflicts: []sourceDep{{"Library1", "Release2"}}}
	links, err := dependencyReview(profile, []sourceItem{top})
	if err != nil || len(links) != 1 || links[0]["kept"] != true || links[0]["target"] != "Lib.jar" || links[0]["pin"] != "Release1" {
		t.Fatal(links, err)
	}
	for _, dep := range []sourceDep{{"Library1", ""}, {"Library1", "Release1"}, {"", "Release1"}} {
		top.conflicts = []sourceDep{dep}
		if _, err := savePlan(profile, []sourceItem{top}, ""); err == nil || !strings.Contains(err.Error(), "incompatible with Lib.jar") {
			t.Fatal(dep, err)
		}
	}
	if _, err := dependencyReview(profile.without(map[string]bool{"lib.jar": true}), []sourceItem{top}); err != nil {
		t.Fatal("replaced file caused a false conflict", err)
	}
}

func TestSourcesModrinth(t *testing.T) {
	a, mods, _, copies := sourceFixture(t)
	top := modArchive(t, "fabric.mod.json", `{"id":"top","depends":{"minecraft":">=26.3","lib":"*"}}`)
	lib := modArchive(t, "fabric.mod.json", `{"id":"lib","depends":{"minecraft":"26.x"}}`)
	served := top
	topRow := modrinthRow("TTTTTTTT", "tttttttt", "top.jar", top, `{"project_id":"LLLLLLLL","version_id":null,"dependency_type":"required"},{"project_id":"OOOOOOOO","dependency_type":"optional"}`)
	libRow := modrinthRow("LLLLLLLL", "llllllll", "lib.jar", lib, "")
	stubMods(t, func(r *http.Request) (int, string) {
		if r.Header.Get("x-api-key") != "" {
			t.Error("sent a key to Modrinth")
		}
		switch r.URL.Host + r.URL.Path {
		case "api.modrinth.com/v2/search":
			return 200, `{"hits":[
				{"project_id":"TTTTTTTT","project_type":"mod","slug":"top","title":"Top","author":"Sam","categories":["fabric"],"versions":["26.3"]},
				{"project_id":"FFFFFFFF","project_type":"mod","slug":"forge","title":"Forge","categories":["forge"],"versions":["26.3"]},
				{"project_id":7}]}`
		case "api.modrinth.com/v2/project/TTTTTTTT":
			return 200, `{"id":"TTTTTTTT","status":"approved","project_type":"mod","slug":"top","title":"Top"}`
		case "api.modrinth.com/v2/project/LLLLLLLL":
			return 200, `{"id":"LLLLLLLL","status":"approved","project_type":"mod","slug":"lib","title":"Lib"}`
		case "api.modrinth.com/v2/project/TTTTTTTT/version":
			return 200, "[" + topRow + `,{"id":5}]`
		case "api.modrinth.com/v2/project/LLLLLLLL/version":
			return 200, "[" + libRow + "]"
		case "api.modrinth.com/v2/version/tttttttt":
			return 200, topRow
		case "api.modrinth.com/v2/version/llllllll":
			return 200, libRow
		case "cdn.modrinth.com/data/TTTTTTTT/versions/tttttttt/top.jar":
			return 200, string(served)
		case "cdn.modrinth.com/data/LLLLLLLL/versions/llllllll/lib.jar":
			return 200, string(lib)
		}
		return 404, ""
	})
	q := sourceRequest{Source: "modrinth", Instance: "Friends", Project: "TTTTTTTT", Release: "tttttttt"}
	found, err := runSources(t, a, "search", q)
	if err != nil || len(found["results"].([]any)) != 1 {
		t.Fatal(found, err)
	}
	versions, err := runSources(t, a, "versions", q)
	if err != nil || len(versions["versions"].([]any)) != 1 {
		t.Fatal(versions, err)
	}
	review := func() sourceRequest {
		t.Helper()
		plan, err := runSources(t, a, "plan", q)
		if err != nil || len(plan["mods"].([]any)) != 2 || plan["plan"] == "" {
			t.Fatal(plan, err)
		}
		links := plan["dependencies"].([]any)
		if len(links) != 1 || links[0].(map[string]any)["target"] != "lib.jar" {
			t.Fatal(links)
		}
		return sourceRequest{Instance: "Friends", Plan: plan["plan"].(string), Name: "With mods", Confirm: true}
	}

	original := topRow
	topRow = strings.Replace(original, `"project_id":"OOOOOOOO","dependency_type":"optional"`, `"file_name":"other.jar","dependency_type":"incompatible"`, 1)
	if topRow == original {
		t.Fatal("missing test dependency")
	}
	review()
	topRow = strings.Replace(topRow, `"dependency_type":"incompatible"`, `"dependency_type":"required"`, 1)
	if _, err := runSources(t, a, "plan", q); err == nil {
		t.Fatal("accepted unidentified required dependency")
	}
	topRow = original
	topRow = strings.Replace(topRow, `"project_id":"OOOOOOOO","dependency_type":"optional"`, `"project_id":"LLLLLLLL","dependency_type":"incompatible"`, 1)
	if _, err := runSources(t, a, "plan", q); err == nil || !strings.Contains(err.Error(), "incompatible with lib.jar") {
		t.Fatal("published incompatibility accepted", err)
	}
	topRow = original
	add := review()
	unapproved := add
	unapproved.Confirm = false
	if _, err = runSources(t, a, "add", unapproved); err == nil {
		t.Fatal("added without approval")
	}
	result, err := runSources(t, a, "add", add)
	if err != nil || result["instance"] != "With mods" || result["added"] != float64(2) || len(*copies) != 1 {
		t.Fatal(result, err)
	}
	extras := (*copies)[0]
	record := fmt.Sprintf(".index/harbor-%x.pw.toml", sha512.Sum512(top))
	record = record[:len(".index/harbor-")+32] + ".pw.toml"
	if len(extras) != 4 || !bytes.Equal(extras["top.jar"], top) || !bytes.Equal(extras["lib.jar"], lib) {
		t.Fatal(len(extras))
	}
	if parsed := parsePackwiz(extras[record]); parsed["filename"] != "top.jar" || parsed["update.modrinth.version"] != "tttttttt" {
		t.Fatal(parsed)
	}
	if _, err = runSources(t, a, "add", add); err == nil {
		t.Fatal("reused an approval")
	}

	// A new review may reuse both files. Corrupt both the cached and the
	// remote top-level JAR to exercise fallback and the final checksum check.
	served = bytes.Clone(top)
	served[len(served)/2] ^= 1
	if _, err = runSources(t, a, "add", review()); err != nil || len(*copies) != 2 || !bytes.Equal((*copies)[1]["top.jar"], top) {
		t.Fatal("did not reuse the verified copy", err)
	}
	cache := filepath.Join(a.home, modCacheFolder)
	entries, err := os.ReadDir(cache)
	if err != nil || len(entries) != 2 {
		t.Fatal("expected the approved JAR and its dependency", entries, err)
	}
	for _, entry := range entries {
		file := filepath.Join(cache, entry.Name())
		if data, err := os.ReadFile(file); err == nil && bytes.Equal(data, top) {
			putSource(t, file, served)
		}
	}
	if _, err = runSources(t, a, "add", review()); err == nil || !strings.Contains(err.Error(), "checksum") {
		t.Fatal("accepted changed bytes", err)
	}
	served = top
	stale := review()
	putSource(t, filepath.Join(mods, "new.jar"), modArchive(t, "fabric.mod.json", `{"id":"new"}`))
	if _, err = runSources(t, a, "add", stale); !errors.Is(err, errSourceChanged) {
		t.Fatal("accepted a changed profile", err)
	}
	if len(*copies) != 2 {
		t.Fatal("created an extra profile")
	}

	// Prism's own record identifies the installed release.
	putSource(t, filepath.Join(mods, "top.jar"), top)
	if err = os.Mkdir(filepath.Join(mods, ".index"), 0700); err != nil {
		t.Fatal(err)
	}
	putSource(t, filepath.Join(mods, ".index", "top.pw.toml"), extras[record])
	if _, err = runSources(t, a, "plan", q); err == nil || !strings.Contains(err.Error(), "already enabled") {
		t.Fatal("added an installed mod", err)
	}
}

func TestSourcesCurseForge(t *testing.T) {
	a, _, _, copies := sourceFixture(t)
	const key = "$2a$10$test-key"
	jar := modArchive(t, "fabric.mod.json", `{"id":"curse"}`)
	allowed := true
	stubMods(t, func(r *http.Request) (int, string) {
		if r.Header.Get("x-api-key") != key {
			t.Error("missing key")
		}
		file := fmt.Sprintf(`{"id":5123456,"gameId":432,"modId":77,"isAvailable":true,"displayName":"Curse 1","fileName":"curse+1.jar",
			"releaseType":1,"fileStatus":4,"hashes":[{"value":"%x","algo":1},{"value":"00","algo":2}],"fileDate":"2026-10-01T10:00:00Z",
			"fileLength":%d,"downloadUrl":"https://edge.forgecdn.net/files/5123/456/curse%%2B1.jar","gameVersions":["26.3","Fabric"],"dependencies":[]}`, sha1.Sum(jar), len(jar))
		project := fmt.Sprintf(`{"id":77,"gameId":432,"classId":6,"status":4,"isAvailable":true,"allowModDistribution":%t,"name":"Curse","slug":"curse","authors":[{"name":"Sam"}]}`, allowed)
		switch r.URL.Host + r.URL.Path {
		case "api.curseforge.com/v1/mods/search":
			return 200, `{"data":[` + project + `]}`
		case "api.curseforge.com/v1/mods/77":
			return 200, `{"data":` + project + `}`
		case "api.curseforge.com/v1/mods/77/files/5123456":
			return 200, `{"data":` + file + `}`
		case "edge.forgecdn.net/files/5123/456/curse+1.jar":
			return 200, string(jar)
		}
		return 404, ""
	})
	q := sourceRequest{Source: "curseforge", Instance: "Friends", Project: "77", Release: "5123456"}
	found, err := runSources(t, a, "search", q) // The stub rejects any request without a key.
	if err != nil || len(found["results"].([]any)) != 0 || found["message"] == "" {
		t.Fatal(found, err)
	}
	if _, err = runSources(t, a, "saveKey", sourceRequest{Key: key}); err == nil {
		t.Fatal("saved a key without approval")
	}
	state, err := runSources(t, a, "saveKey", sourceRequest{Key: key, Confirm: true})
	if err != nil || state["ready"] != true || strings.Contains(fmt.Sprint(state), key) {
		t.Fatal(state, err)
	}
	sealed, err := os.ReadFile(filepath.Join(a.home, curseKeyFile))
	if err != nil || bytes.Contains(sealed, []byte(key)) {
		t.Fatal("key was not encrypted", err)
	}
	if found, err = runSources(t, a, "search", q); err != nil || len(found["results"].([]any)) != 1 {
		t.Fatal(found, err)
	}
	plan, err := runSources(t, a, "plan", q)
	if err != nil || plan["plan"] == "" {
		t.Fatal(plan, err)
	}
	if _, err = runSources(t, a, "add", sourceRequest{Instance: "Friends", Plan: plan["plan"].(string), Name: "Curse", Confirm: true}); err != nil {
		t.Fatal(err)
	}
	if len(*copies) != 1 || !bytes.Equal((*copies)[0]["curse+1.jar"], jar) {
		t.Fatal(*copies)
	}
	allowed = false
	plan, err = runSources(t, a, "plan", q)
	if err != nil || plan["plan"] != "" || plan["mods"].([]any)[0].(map[string]any)["manual"] != true {
		t.Fatal("restricted file was not manual", plan, err)
	}
	if state, err = runSources(t, a, "removeKey", sourceRequest{}); err != nil || state["saved"] != false || state["ready"] != false {
		t.Fatal(state, err)
	}
}

func TestSourcesDownloads(t *testing.T) {
	a, _, downloads, copies := sourceFixture(t)
	putSource(t, filepath.Join(downloads, "manual.jar"), modArchive(t, "fabric.mod.json", `{"id":"manual"}`))
	putSource(t, filepath.Join(downloads, "notes.txt"), []byte("notes"))
	pick := func() map[string]any {
		t.Helper()
		listed, err := runSources(t, a, "downloads", sourceRequest{})
		if err != nil || len(listed["files"].([]any)) != 1 {
			t.Fatal(listed, err)
		}
		plan, err := runSources(t, a, "local", sourceRequest{Instance: "Friends", File: listed["files"].([]any)[0].(map[string]any)["id"].(string)})
		if err != nil {
			t.Fatal(err)
		}
		return plan
	}
	add := sourceRequest{Instance: "Friends", Plan: pick()["plan"].(string), Name: "Local", Confirm: true}
	if _, err := runSources(t, a, "add", add); err != nil || len(*copies) != 1 || len((*copies)[0]) != 1 {
		t.Fatal(err, *copies)
	}
	add.Plan = pick()["plan"].(string)
	putSource(t, filepath.Join(downloads, "manual.jar"), modArchive(t, "fabric.mod.json", `{"id":"another"}`))
	if _, err := runSources(t, a, "add", add); err == nil || len(*copies) != 1 {
		t.Fatal("accepted a replaced file", err)
	}
}

func TestSourceChecks(t *testing.T) {
	const modrinth = "https://cdn.modrinth.com/data/PPPPPPPP/versions/VVVVVVVV/"
	for _, test := range []struct{ source, release, file, link, want string }{
		{"modrinth", "VVVVVVVV", "a+b.jar", modrinth + "a%2Bb.jar", modrinth + "a%2Bb.jar"},
		{"modrinth", "VVVVVVVV", "a.jar", modrinth + "b.jar", ""},
		{"modrinth", "VVVVVVVV", "a.jar", "https://example.com/a.jar", ""},
		{"modrinth", "VVVVVVVV", "nul.jar", modrinth + "nul.jar", ""},
		{"curseforge", "5123006", "a.jar", "https://edge.forgecdn.net/files/5123/6/a.jar", "https://edge.forgecdn.net/files/5123/6/a.jar"},
		{"curseforge", "5123006", "a.jar", "https://edge.forgecdn.net/files/5123/7/a.jar", ""},
		{"curseforge", "5123006", "a.jar", "https://mediafilez.forgecdn.net/files/5123/6/a.jar", ""},
	} {
		if got := sourceCDN(test.source, "PPPPPPPP", test.release, test.file, test.link); got != test.want {
			t.Errorf("%s: %q", test.link, got)
		}
	}
	for rule, ok := range map[string]bool{
		``: true, `"*"`: true, `"26.3"`: true, `">=26.3"`: true, `"~26.1"`: true, `"26.x"`: true, `["1.21.1","26.3"]`: true,
		`">=1.21 <26.0"`: false, `"1.21.x"`: false, `">26.3"`: false, `["1.21.1","1.21.4"]`: false,
	} {
		if err := checkSourceVersion(json.RawMessage(rule), "26.3"); (err == nil) != ok {
			t.Errorf("%s: %v", rule, err)
		}
	}
	for _, name := range []string{"../a.jar", `a\b.jar`, ".a.jar", "CON.jar", "a.jar.disabled", "a:b.jar", ""} {
		if validSourceFile(name) {
			t.Errorf("accepted %q", name)
		}
	}
	if parsePackwiz([]byte("a = 'x'\na = 'y'\n")) != nil {
		t.Error("accepted duplicate keys")
	}
	record := parsePackwiz([]byte("filename = 'a.jar'\r\nloaders = [ 'fabric' ]\r\n[update.curseforge]\r\nproject-id = 77\r\n"))
	if record["filename"] != "a.jar" || record["update.curseforge.project-id"] != "77" || len(record) != 2 {
		t.Error(record)
	}
	for _, q := range []sourceRequest{
		{Kind: "project", Source: "curseforge", Project: "77", Slug: "../x"},
		{Kind: "release", Source: "modrinth", Project: "PPPPPPPP", Release: "x"},
		{Kind: "https://example.com"},
	} {
		if page, err := sourcePage(q); err == nil {
			t.Errorf("opened %s", page)
		}
	}
}
