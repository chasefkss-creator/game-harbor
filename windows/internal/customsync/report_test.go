package customsync

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"testing"
)

const testCurseKey = "synthetic-key-for-tests"

// inspectFake adds CurseForge to the Modrinth fake. Each JAR in the directory
// starts out published on both, with matching project and file details.
type inspectFake struct {
	t        *testing.T
	modrinth *resolveFake
	files    []File
	releases []map[string]any // By file index.
	projects []map[string]any
	status   int
	body     string // Replaces every CurseForge response.
	asked    []int  // Fingerprints per request.
	calls    int
}

func (f *inspectFake) RoundTrip(r *http.Request) (*http.Response, error) {
	if r.URL.Host != "api.curseforge.com" {
		if r.Header.Get("x-api-key") != "" {
			f.t.Error("sent the CurseForge key to another host")
		}
		return f.modrinth.RoundTrip(r)
	}
	f.calls++
	if err := r.Context().Err(); err != nil {
		return nil, err
	}
	raw, err := io.ReadAll(r.Body)
	if err != nil {
		return nil, err
	}
	if r.URL.Scheme != "https" || r.Method != "POST" || r.Header.Get("x-api-key") != testCurseKey ||
		strings.Contains(r.URL.String()+string(raw), testCurseKey) {
		f.t.Errorf("unsafe request to %s", r.URL)
	}
	if f.status != 0 || f.body != "" {
		status := f.status
		if status == 0 {
			status = 200
		}
		resp := resolveReply(status, f.body)
		resp.Header.Set("Location", "https://example.com/")
		resp.Request = r
		return resp, nil
	}
	var in struct {
		Fingerprints []uint32
		ModIds       []int
	}
	if err := json.Unmarshal(raw, &in); err != nil {
		f.t.Error(err)
	}
	var out any
	switch r.URL.Path {
	case "/v1/fingerprints/432":
		f.asked = append(f.asked, len(in.Fingerprints))
		rows := []map[string]any{}
		for _, release := range f.releases {
			for _, print := range in.Fingerprints {
				if release["fileFingerprint"] == print {
					rows = append(rows, map[string]any{"id": release["modId"], "file": release})
				}
			}
		}
		out = map[string]any{"data": map[string]any{"exactMatches": rows}}
	case "/v1/mods":
		rows := []map[string]any{}
		for _, p := range f.projects {
			for _, id := range in.ModIds {
				if p["id"] == id {
					rows = append(rows, p)
				}
			}
		}
		out = map[string]any{"data": rows}
	default:
		f.t.Errorf("unexpected path %s", r.URL.Path)
	}
	raw, _ = json.Marshal(out)
	resp := resolveReply(200, string(raw))
	resp.Request = r
	return resp, nil
}

func inspectFixture(t *testing.T, count int) (*inspectFake, string) {
	t.Helper()
	dir := t.TempDir()
	for i := range count {
		scanWrite(t, dir, fmt.Sprintf("mod-%03d.jar", i), scanFixture(t, fmt.Sprintf("Class%d.class", i)))
	}
	files, err := Scan(t.Context(), dir)
	if err != nil {
		t.Fatal(err)
	}
	stamp, err := snapshot(t.Context(), dir)
	if err != nil {
		t.Fatal(err)
	}
	fake := &inspectFake{t: t, files: files}
	var samples []File
	fake.modrinth, samples = resolveFixture(t, count)
	var all []int
	for i, file := range files {
		all = append(all, i)
		v := fake.modrinth.versions[samples[i].SHA512]
		delete(fake.modrinth.versions, samples[i].SHA512)
		row := v["files"].([]map[string]any)[1]
		row["size"], row["hashes"] = file.Size, map[string]string{"sha512": file.SHA512, "sha1": file.SHA1}
		fake.modrinth.versions[file.SHA512] = v
	}
	prints, err := curseFingerprints(t.Context(), stamp, files, all)
	if err != nil {
		t.Fatal(err)
	}
	for i, file := range files {
		fake.releases = append(fake.releases, map[string]any{
			"id": 5000 + i, "modId": 100 + i, "gameId": 432, "fileLength": file.Size, "fileStatus": 4,
			"fileFingerprint": prints[i], "fileName": fmt.Sprintf("curse-%d.jar", i), "isAvailable": true,
			"gameVersions": []string{"1.21.1", "Fabric"}, "downloadUrl": "https://edge.forgecdn.net/files/5/0/x.jar",
			"hashes": []map[string]any{{"algo": 2, "value": "ignored"}, {"algo": 1, "value": file.SHA1}},
		})
		fake.projects = append(fake.projects, map[string]any{"id": 100 + i, "gameId": 432, "classId": 6, "status": 4,
			"slug": fmt.Sprintf("mod-%d", i), "isAvailable": true, "allowModDistribution": true})
	}
	return fake, dir
}

func (f *inspectFake) miss(i int) { delete(f.modrinth.versions, f.files[i].SHA512) }

func (f *inspectFake) inspect(dir, key string) Report {
	f.t.Helper()
	r, err := Inspect(context.Background(), &http.Client{Transport: f}, dir, "1.21.1", "fabric", key)
	if err != nil {
		f.t.Fatal(err)
	}
	if len(r.Outcomes) != len(f.files) {
		f.t.Fatalf("%d outcomes for %d files", len(r.Outcomes), len(f.files))
	}
	for i, o := range r.Outcomes {
		if o.File != f.files[i] || o.State == "" || o.Reason == "" {
			f.t.Fatalf("incomplete outcome %+v", o)
		}
	}
	if strings.Contains(fmt.Sprintf("%+v", r), testCurseKey) || strings.Contains(fmt.Sprintf("%+v", r), "forgecdn") {
		f.t.Fatal("report contains a key or download URL")
	}
	return r
}

func TestInspectMixedPack(t *testing.T) {
	fake, dir := inspectFixture(t, 7)
	fake.modrinth.projects["P0000001"]["client_side"] = "unsupported"
	fake.modrinth.projects["P0000002"]["client_side"] = "unknown"
	fake.modrinth.versions[fake.files[3].SHA512]["game_versions"] = []string{"1.20.1"}
	for _, i := range []int{4, 5, 6} {
		fake.miss(i)
	}
	fake.projects[5]["allowModDistribution"] = nil
	fake.releases[6]["hashes"] = []map[string]any{{"algo": 1, "value": strings.Repeat("0", 40)}}
	r := fake.inspect(dir, testCurseKey)
	want := []State{StateVerified, StateServerOnly, StateManual, StateConflict, StateManual, StateManual, StateUnknown}
	for i, o := range r.Outcomes {
		if o.State != want[i] {
			t.Errorf("file %d: %+v, want %s", i, o, want[i])
		}
	}
	if o := r.Outcomes[4]; o.Source != "curseforge" || o.ProjectID != "104" || o.ReleaseID != "5004" ||
		o.Page != "https://www.curseforge.com/minecraft/mc-mods/mod-4/files/5004" {
		t.Errorf("wrong CurseForge identity %+v", o)
	}
	if !strings.Contains(r.Outcomes[5].Reason, "author requires") || r.Outcomes[6].Page != "" {
		t.Errorf("wrong guidance %+v", r.Outcomes[5:])
	}
	if r.Ready() || r.Incomplete || fake.calls != 2 || fake.asked[0] != 3 {
		t.Errorf("ready %t, incomplete %t, %d calls", r.Ready(), r.Incomplete, fake.calls)
	}
}

func TestInspectCurseForgeIsOptIn(t *testing.T) {
	fake, dir := inspectFixture(t, 2)
	if r := fake.inspect(dir, testCurseKey); !r.Ready() || fake.calls != 0 {
		t.Fatalf("contacted CurseForge without a miss: %+v", r)
	}
	fake.miss(1)
	r := fake.inspect(dir, "")
	if fake.calls != 0 || r.Ready() || r.Outcomes[1].State != StateUnknown {
		t.Fatalf("%d calls, %+v", fake.calls, r)
	}
	if _, err := Inspect(t.Context(), &http.Client{Transport: fake}, dir, "1.21.1", "fabric", "bad key\r\nwith header"); err == nil || strings.Contains(err.Error(), "bad key") {
		t.Fatal(err)
	}
}

func TestInspectRejectsWeakCurseForgeMatches(t *testing.T) {
	for name, tc := range map[string]struct {
		want   State
		change func(release, project map[string]any)
	}{
		"size":         {StateUnknown, func(r, _ map[string]any) { r["fileLength"] = 1 }},
		"no SHA-1":     {StateUnknown, func(r, _ map[string]any) { r["hashes"] = nil }},
		"early access": {StateUnknown, func(r, _ map[string]any) { r["isEarlyAccessContent"] = true }},
		"server pack":  {StateUnknown, func(r, _ map[string]any) { r["isServerPack"] = true }},
		"unavailable":  {StateUnknown, func(r, _ map[string]any) { r["isAvailable"] = false }},
		"filename":     {StateUnknown, func(r, _ map[string]any) { r["fileName"] = "../mod.jar" }},
		"other class":  {StateUnknown, func(_, p map[string]any) { p["classId"] = 4471 }},
		"slug":         {StateUnknown, func(_, p map[string]any) { p["slug"] = "../../evil" }},
		"wrong game":   {StateConflict, func(r, _ map[string]any) { r["gameVersions"] = []string{"1.20.1", "Fabric"} }},
		"wrong loader": {StateConflict, func(r, _ map[string]any) { r["gameVersions"] = []string{"1.21.1", "Forge"} }},
	} {
		t.Run(name, func(t *testing.T) {
			fake, dir := inspectFixture(t, 2)
			fake.miss(1)
			tc.change(fake.releases[1], fake.projects[1])
			r := fake.inspect(dir, testCurseKey)
			if r.Outcomes[1].State != tc.want || r.Outcomes[0].State != StateVerified || r.Ready() {
				t.Fatalf("%+v", r)
			}
		})
	}
	fake, dir := inspectFixture(t, 1)
	fake.miss(0)
	fake.releases = append(fake.releases, fake.releases[0])
	if r := fake.inspect(dir, testCurseKey); r.Outcomes[0].State != StateUnknown || !strings.Contains(r.Outcomes[0].Reason, "more than one") {
		t.Fatalf("%+v", r)
	}
}

func TestInspectKeepsResultsWhenCurseForgeFails(t *testing.T) {
	for name, tc := range map[string]struct {
		status int
		body   string
	}{
		"redirect": {status: 307}, "denied": {status: 403, body: testCurseKey}, "limited": {status: 429}, "error": {status: 500},
		"null": {body: "null"}, "empty": {body: `{"data":{}}`}, "truncated": {body: `{"data":`},
		"echoed key": {body: `{"data":{"exactMatches":[],"error":"` + testCurseKey + `"}}`},
	} {
		t.Run(name, func(t *testing.T) {
			fake, dir := inspectFixture(t, 2)
			fake.miss(1)
			fake.status, fake.body = tc.status, tc.body
			r := fake.inspect(dir, testCurseKey)
			if !r.Incomplete || r.Ready() || r.Outcomes[0].State != StateVerified || r.Outcomes[1].State != StateUnknown ||
				!strings.Contains(r.Outcomes[1].Reason, "CurseForge") || fake.calls != 1 {
				t.Fatalf("%d calls, %+v", fake.calls, r)
			}
		})
	}
}

func TestInspectBatches(t *testing.T) {
	fake, dir := inspectFixture(t, 52)
	for i := range fake.files {
		fake.miss(i)
	}
	r := fake.inspect(dir, testCurseKey)
	if len(fake.asked) != 2 || fake.asked[0] != 50 || fake.asked[1] != 2 || r.Outcomes[51].ProjectID != "151" {
		t.Fatalf("batches %v, last %+v", fake.asked, r.Outcomes[51])
	}
}

func TestInspectReportsDependenciesAndDuplicates(t *testing.T) {
	fake, dir := inspectFixture(t, 4)
	fake.modrinth.versions[fake.files[0].SHA512]["dependencies"] = []map[string]any{{"dependency_type": "required", "project_id": "Missing0"}}
	fake.modrinth.versions[fake.files[2].SHA512]["project_id"] = "P0000001"
	r := fake.inspect(dir, "")
	for i, want := range []State{StateConflict, StateConflict, StateConflict, StateVerified} {
		if r.Outcomes[i].State != want {
			t.Errorf("file %d: %+v", i, r.Outcomes[i])
		}
	}
}

func TestMissingClientDependencyNeverMasksConflict(t *testing.T) {
	missing := dependency{Kind: "required", Project: "Missing0"}
	core := &Match{ProjectID: "Core0000", VersionID: "Version1", Side: "required"}
	for name, extra := range map[string]dependency{
		"malformed":        {Kind: "required"},
		"incompatible":     {Kind: "incompatible", Project: "Core0000"},
		"version mismatch": {Kind: "required", Project: "Core0000", Version: "Version2"},
	} {
		core.dependencies = []dependency{missing, extra}
		out := []Outcome{{State: StateVerified}}
		inspectDependencies(out, []*Match{core})
		if out[0].State != StateConflict || out[0].MissingDependency {
			t.Fatalf("%s: %+v", name, out[0])
		}
	}
}

func TestInspectChangedAndCancelled(t *testing.T) {
	fake, dir := inspectFixture(t, 2)
	client := &http.Client{Transport: fake}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if r, err := Inspect(ctx, client, dir, "1.21.1", "fabric", testCurseKey); !errors.Is(err, context.Canceled) || r.Outcomes != nil {
		t.Fatal(r, err)
	}
	fake.modrinth.respond = func(r *http.Request) *http.Response {
		if r.Method == "POST" {
			scanWrite(t, dir, "added.jar", scanFixture(t, "Added.class"))
		}
		return nil
	}
	if r, err := Inspect(context.Background(), client, dir, "1.21.1", "fabric", ""); !errors.Is(err, scanChanged) || r.Outcomes != nil {
		t.Fatal(r, err)
	}
}

func TestCurseHash(t *testing.T) {
	for value, want := range map[string]uint32{"hello": 2788266382, "h el\tlo\r\n": 2788266382, "hello!": 1699130272,
		"hello!!": 2965434741, "hello!!!": 1857649207, strings.Repeat("a", 1048577): 3252030658} {
		length := uint32(0)
		for i := range len(value) {
			if !curseSpace(value[i]) {
				length++
			}
		}
		m := newCurseHash(length)
		m.write([]byte(value))
		if got := m.sum(); got != want {
			t.Errorf("%d bytes: got %d, want %d", len(value), got, want)
		}
	}
}
