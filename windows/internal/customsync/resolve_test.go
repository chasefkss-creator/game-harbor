package customsync

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"reflect"
	"strings"
	"testing"
)

// resolveFake serves Modrinth metadata from memory and rejects any other request.
type resolveFake struct {
	t        *testing.T
	versions map[string]map[string]any
	projects map[string]map[string]any
	extra    []map[string]any // Appended to every project response.
	respond  func(*http.Request) *http.Response
	batches  []int
	requests int
}

func resolveReply(status int, body string) *http.Response {
	return &http.Response{StatusCode: status, Header: http.Header{}, Body: io.NopCloser(strings.NewReader(body))}
}

func (f *resolveFake) RoundTrip(r *http.Request) (*http.Response, error) {
	f.requests++
	if err := r.Context().Err(); err != nil {
		return nil, err
	}
	if r.URL.Scheme != "https" || r.URL.Host != "api.modrinth.com" {
		f.t.Errorf("unexpected request to %s", r.URL)
		return nil, errors.New("unexpected host")
	}
	if f.respond != nil {
		if resp := f.respond(r); resp != nil {
			resp.Request = r
			return resp, nil
		}
	}
	var out any
	switch r.Method + " " + r.URL.Path {
	case "POST /v2/version_files":
		var in struct {
			Hashes    []string
			Algorithm string
		}
		if err := json.NewDecoder(r.Body).Decode(&in); err != nil || in.Algorithm != "sha512" {
			f.t.Errorf("bad hash request: %v %q", err, in.Algorithm)
		}
		f.batches = append(f.batches, len(in.Hashes))
		found := map[string]any{}
		for _, hash := range in.Hashes {
			if v, ok := f.versions[hash]; ok {
				found[hash] = v
			}
		}
		out = found
	case "GET /v2/projects":
		var ids []string
		if err := json.Unmarshal([]byte(r.URL.Query().Get("ids")), &ids); err != nil {
			f.t.Errorf("bad project request: %v", err)
		}
		f.batches = append(f.batches, len(ids))
		found := []map[string]any{}
		for _, id := range ids {
			if p, ok := f.projects[id]; ok {
				found = append(found, p)
			}
		}
		out = append(found, f.extra...)
	default:
		f.t.Errorf("unexpected request %s %s", r.Method, r.URL)
		return nil, errors.New("unexpected path")
	}
	raw, err := json.Marshal(out)
	if err != nil {
		return nil, err
	}
	resp := resolveReply(200, "")
	resp.Body = io.NopCloser(bytes.NewReader(raw))
	resp.Request = r
	return resp, nil
}

func resolveFixture(t *testing.T, count int) (*resolveFake, []File) {
	fake := &resolveFake{t: t, versions: map[string]map[string]any{}, projects: map[string]map[string]any{}}
	files := make([]File, count)
	for i := range files {
		hash := fmt.Sprintf("%0128x", i+1)
		project := fmt.Sprintf("P%07d", i)
		files[i] = File{Name: fmt.Sprintf("local-%d.jar", i), SHA512: hash, Size: int64(100 + i)}
		fake.versions[hash] = map[string]any{
			"id": fmt.Sprintf("V%07d", i), "project_id": project, "status": "listed",
			"game_versions": []string{"1.20.1", "1.21.1"}, "loaders": []string{"fabric", "quilt"},
			"files": []map[string]any{
				{"filename": "sources.jar", "size": 1, "hashes": map[string]string{"sha512": strings.Repeat("f", 128)}},
				{"filename": fmt.Sprintf("mod-%d.jar", i), "size": 100 + i, "hashes": map[string]string{"sha512": hash}},
			},
		}
		fake.projects[project] = map[string]any{"id": project, "project_type": "mod", "status": "approved", "client_side": "required"}
	}
	return fake, files
}

func TestResolveMatchesInInputOrder(t *testing.T) {
	sides := []string{"required", "optional", "unsupported", "unknown"}
	fake, files := resolveFixture(t, len(sides))
	want := make([]Match, len(files))
	for i, side := range sides {
		project := fmt.Sprintf("P%07d", i)
		fake.projects[project]["client_side"] = side
		want[i] = Match{File: files[i], ProjectID: project, VersionID: fmt.Sprintf("V%07d", i), Filename: fmt.Sprintf("mod-%d.jar", i), Side: side}
	}
	files[0], files[3] = files[3], files[0]
	want[0], want[3] = want[3], want[0]
	got, err := Resolve(context.Background(), &http.Client{Transport: fake}, "1.21.1", "fabric", files)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got %+v\nwant %+v", got, want)
	}
}

func TestResolveBatches(t *testing.T) {
	fake, files := resolveFixture(t, 205)
	got, err := Resolve(context.Background(), &http.Client{Transport: fake}, "1.21.1", "fabric", files)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != len(files) {
		t.Fatalf("got %d matches", len(got))
	}
	if want := []int{100, 100, 5, 100, 100, 5}; !reflect.DeepEqual(fake.batches, want) {
		t.Fatalf("batches %v, want %v", fake.batches, want)
	}
}

func TestResolveSharedProject(t *testing.T) {
	fake, files := resolveFixture(t, 2)
	fake.versions[files[1].SHA512]["project_id"] = "P0000000"
	got, err := Resolve(context.Background(), &http.Client{Transport: fake}, "1.21.1", "fabric", files)
	if err != nil {
		t.Fatal(err)
	}
	if got[0].Side != "required" || got[1].Side != "required" || !reflect.DeepEqual(fake.batches, []int{2, 1}) {
		t.Fatalf("got %+v, batches %v", got, fake.batches)
	}
}

func TestResolveFailsClosed(t *testing.T) {
	version := func(key string, value any) func(*resolveFake, []File) {
		return func(f *resolveFake, files []File) { f.versions[files[1].SHA512][key] = value }
	}
	project := func(key string, value any) func(*resolveFake, []File) {
		return func(f *resolveFake, _ []File) { f.projects["P0000001"][key] = value }
	}
	remote := func(key string, value any) func(*resolveFake, []File) {
		return func(f *resolveFake, files []File) {
			f.versions[files[1].SHA512]["files"].([]map[string]any)[1][key] = value
		}
	}
	reply := func(status int, body string) func(*resolveFake, []File) {
		return func(f *resolveFake, _ []File) {
			f.respond = func(*http.Request) *http.Response { return resolveReply(status, body) }
		}
	}
	for name, change := range map[string]func(*resolveFake, []File){
		"missing version":   func(f *resolveFake, files []File) { delete(f.versions, files[1].SHA512) },
		"wrong game":        version("game_versions", []string{"1.21"}),
		"wrong loader":      version("loaders", []string{"forge"}),
		"draft version":     version("status", "draft"),
		"missing status":    version("status", nil),
		"bad version ID":    version("id", "../evil"),
		"bad project ID":    version("project_id", "a/b"),
		"no files":          version("files", nil),
		"wrong size":        remote("size", 5),
		"wrong digest":      remote("hashes", map[string]string{"sha512": strings.Repeat("e", 128)}),
		"missing digest":    remote("hashes", map[string]string{"sha1": strings.Repeat("e", 40)}),
		"path filename":     remote("filename", "../mod.jar"),
		"filename clash":    remote("filename", "MOD-0.jar"),
		"missing project":   func(f *resolveFake, _ []File) { delete(f.projects, "P0000001") },
		"duplicate project": func(f *resolveFake, _ []File) { f.extra = append(f.extra, f.projects["P0000001"]) },
		"unasked project":   func(f *resolveFake, _ []File) { f.extra = append(f.extra, map[string]any{"id": "Other000"}) },
		"wrong type":        project("project_type", "modpack"),
		"withheld project":  project("status", "withheld"),
		"missing side":      project("client_side", nil),
		"invalid side":      project("client_side", "sometimes"),
		"null response":     reply(200, "null"),
		"truncated JSON":    reply(200, `{"a":`),
		"trailing JSON":     reply(200, `{} {}`),
		"unasked hash":      reply(200, `{"abc":{}}`),
		"server error":      reply(500, `{}`),
		"rate limited":      reply(429, `{}`),
		"ambiguous file": func(f *resolveFake, files []File) {
			v := f.versions[files[1].SHA512]
			rows := v["files"].([]map[string]any)
			v["files"] = append(rows, rows[1])
		},
	} {
		t.Run(name, func(t *testing.T) {
			fake, files := resolveFixture(t, 2)
			change(fake, files)
			got, err := Resolve(context.Background(), &http.Client{Transport: fake}, "1.21.1", "fabric", files)
			if err == nil || got != nil {
				t.Fatalf("got %+v, %v", got, err)
			}
		})
	}
}

func TestResolveRejectsInputBeforeRequest(t *testing.T) {
	for name, change := range map[string]func(game, loader *string, files []File){
		"game":      func(game, _ *string, _ []File) { *game = "" },
		"loader":    func(_, loader *string, _ []File) { *loader = "vanilla" },
		"digest":    func(_, _ *string, files []File) { files[1].SHA512 = "abc" },
		"size":      func(_, _ *string, files []File) { files[1].Size = 0 },
		"name":      func(_, _ *string, files []File) { files[1].Name = "" },
		"duplicate": func(_, _ *string, files []File) { files[1].SHA512 = files[0].SHA512 },
	} {
		t.Run(name, func(t *testing.T) {
			fake, files := resolveFixture(t, 2)
			game, loader := "1.21.1", "fabric"
			change(&game, &loader, files)
			got, err := Resolve(context.Background(), &http.Client{Transport: fake}, game, loader, files)
			if err == nil || got != nil || fake.requests != 0 {
				t.Fatalf("got %+v, %v after %d requests", got, err, fake.requests)
			}
		})
	}
}

func TestResolveDoesNotFollowRedirects(t *testing.T) {
	fake, files := resolveFixture(t, 1)
	fake.respond = func(*http.Request) *http.Response {
		resp := resolveReply(http.StatusTemporaryRedirect, "")
		resp.Header.Set("Location", "https://example.com/")
		return resp
	}
	client := &http.Client{Transport: fake}
	if _, err := Resolve(context.Background(), client, "1.21.1", "fabric", files); err == nil {
		t.Fatal("redirect accepted")
	}
	if fake.requests != 1 || client.CheckRedirect != nil {
		t.Fatalf("made %d requests; caller's client changed: %t", fake.requests, client.CheckRedirect != nil)
	}
}

func TestResolveEmptyAndCancelled(t *testing.T) {
	fake, files := resolveFixture(t, 1)
	client := &http.Client{Transport: fake}
	got, err := Resolve(context.Background(), client, "1.21.1", "fabric", nil)
	if err != nil || len(got) != 0 || fake.requests != 0 {
		t.Fatalf("got %+v, %v after %d requests", got, err, fake.requests)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := Resolve(ctx, client, "1.21.1", "fabric", files); !errors.Is(err, context.Canceled) {
		t.Fatalf("got %v", err)
	}
}

func TestResolveFilename(t *testing.T) {
	for _, name := range []string{"sodium-fabric-0.6.jar", "[1.21] My Mod+2.JAR", "común.jar", "COM10.jar", "console.jar"} {
		if !resolveFilename(name) {
			t.Errorf("rejected %q", name)
		}
	}
	for _, name := range []string{"", ".jar", "mod.zip", "a/b.jar", `a\b.jar`, "C:mod.jar", "a\n.jar", "a\u202e.jar", " a.jar",
		"nul.jar", "CON.x.jar", "com1.jar", "LPT¹.jar", "bad\xff.jar", strings.Repeat("a", 200) + ".jar"} {
		if resolveFilename(name) {
			t.Errorf("accepted %q", name)
		}
	}
}
