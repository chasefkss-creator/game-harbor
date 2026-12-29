package main

import (
	"archive/zip"
	"bytes"
	"crypto/sha512"
	"encoding/hex"
	"encoding/json"
	"gameharbor.local/pack-helper/internal/packverify"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
)

type mockTransport func(*http.Request) (*http.Response, error)

func (f mockTransport) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }
func fixture() packverify.Manifest {
	return packverify.Manifest{Format: 1, Game: "minecraft", Name: "Fictional", Version: "release", Dependencies: map[string]string{"minecraft": "1.21.4", "fabric-loader": "0.16.10"}, Files: []packverify.Entry{{
		Path: "mods/test.jar", Downloads: []string{"https://cdn.modrinth.com/data/aaaaaaaa/versions/bbbbbbbb/test.jar"},
		Size: 300, Hashes: packverify.HashPair{SHA1: strings.Repeat("1", 40), SHA512: strings.Repeat("2", 128)},
	}}}
}
func pack(t *testing.T, m packverify.Manifest, names ...string) []byte {
	var buf bytes.Buffer
	z := zip.NewWriter(&buf)
	w, err := z.Create("modrinth.index.json")
	if err != nil {
		t.Fatal(err)
	}
	if err = json.NewEncoder(w).Encode(m); err != nil {
		t.Fatal(err)
	}
	for _, n := range names {
		w, err = z.Create(n)
		if err != nil {
			t.Fatal(err)
		}
		io.WriteString(w, "{}")
	}
	if err = z.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}
func fake(t *testing.T) (string, *http.Client, map[string][]byte) {
	raw := pack(t, fixture(), "overrides/config/test.json", "client-overrides/options.txt")
	hash := sha512.Sum512(raw)
	digest := hex.EncodeToString(hash[:])
	code := "GH1.ABCDefgh.a1234567.1.21.4.0.16.10." + digest
	location := "https://cdn.modrinth.com/data/ABCDefgh/versions/a1234567/test.mrpack"
	version, _ := json.Marshal(map[string]any{
		"id": "a1234567", "project_id": "ABCDefgh", "status": "listed", "game_versions": []string{"1.21.1", "1.21.4"}, "loaders": []string{"fabric"},
		"files": []any{map[string]any{"url": location, "filename": "test.mrpack", "primary": true, "hashes": map[string]string{"sha512": digest}, "size": len(raw)}}})
	requests := map[string][]byte{
		packverify.API + "project/ABCDefgh": []byte("{\"id\":\"ABCDefgh\",\"status\":\"approved\",\"project_type\":\"modpack\",\"title\":\"Test\"}"),
		packverify.API + "version/a1234567": version, location: raw,
	}
	client := &http.Client{Transport: mockTransport(func(r *http.Request) (*http.Response, error) {
		b, ok := requests[r.URL.String()]
		if !ok || r.Method != "GET" {
			t.Fatalf("unexpected request to %s", r.URL)
		}
		return &http.Response{StatusCode: 200, ContentLength: int64(len(b)), Body: io.NopCloser(bytes.NewReader(b))}, nil
	})}
	return code, client, requests
}

func TestCodes(t *testing.T) {
	code, _, _ := fake(t)
	for _, v := range []string{"1.21.4", "1.21", "26.3", "26.1.2"} {
		c, err := packverify.Parse("Join my world!\n" + strings.Replace(code, "1.21.4", v, 1) + "\nSee you there.")
		if err != nil || c.Minecraft != v || c.LoaderVersion != "0.16.10" {
			t.Fatal(c, err)
		}
	}
	for _, s := range []string{"", code + "a", code + " " + code, code[1:], code[:len(code)-1], strings.Replace(code, ".1.21.4.", ".latest.", 1)} {
		if _, err := packverify.Parse(s); err == nil {
			t.Fatal("accepted invalid code")
		}
	}
}
func TestApprovalAndFreshImport(t *testing.T) {
	code, client, _ := fake(t)
	var launched int
	cache := t.TempDir()
	s := session{client: client, cache: cache, launcher: "Prism", launch: func(name string, args ...string) error {
		launched++
		if name != "Prism" || len(args) != 2 || args[0] != "-I" || filepath.Dir(filepath.Dir(args[1])) != cache || !strings.HasSuffix(args[1], ".mrpack") {
			t.Fatal(name, args)
		}
		z, err := zip.OpenReader(args[1])
		if err != nil {
			t.Fatal(err)
		}
		defer z.Close()
		var paths []string
		for _, entry := range z.File {
			paths = append(paths, entry.Name)
		}
		if !slices.Equal(paths, []string{"modrinth.index.json", "overrides/config/test.json", "client-overrides/options.txt"}) {
			t.Fatal(paths)
		}
		return nil
	}}
	first := s.action("check", code, "")
	if first["approval"] == "" || first["minecraft"] != "1.21.4" || first["fabric"] != "0.16.10" || launched != 0 {
		t.Fatal(first)
	}
	second := s.action("check", code, "")
	if second["approval"] == first["approval"] || s.action("import", "", first["approval"])["error"] == "" || launched != 0 {
		t.Fatal("stale approval")
	}
	if s.action("import", "", second["approval"])["message"] == "" || launched != 1 {
		t.Fatal("missing import")
	}
	if s.action("import", "", second["approval"])["error"] == "" || launched != 1 {
		t.Fatal("duplicate import")
	}
}
func TestWrongMetadataAndBytes(t *testing.T) {
	for _, change := range []string{"status", "project", "primary", "size", "hash", "cdn", "archive"} {
		t.Run(change, func(t *testing.T) {
			code, client, reqs := fake(t)
			c, _ := packverify.Parse(code)
			key := packverify.API + "version/a1234567"
			update := func(a, b string) { reqs[key] = bytes.ReplaceAll(reqs[key], []byte(a), []byte(b)) }
			switch change {
			case "status":
				key = packverify.API + "project/ABCDefgh"
				update("approved", "draft")
			case "project":
				update("ABCDefgh", "deadbeef")
			case "primary":
				update("true", "false")
			case "size":
				update("\"size\":", "\"size\":1")
			case "hash":
				update(c.Digest, strings.Repeat("0", 128))
			case "cdn":
				update("cdn.modrinth.com", "untrusted.invalid")
			case "archive":
				reqs["https://cdn.modrinth.com/data/ABCDefgh/versions/a1234567/test.mrpack"][1]++
			}
			if _, _, err := c.Check(client); err == nil {
				t.Fatal("accepted changed data")
			}
		})
	}
}
func TestUnsupportedFiles(t *testing.T) {
	code, _, _ := fake(t)
	c, _ := packverify.Parse(code)
	for _, name := range []string{"overrides/../hook", "client-overrides/config/secret.exe", "overrides/instance.cfg", "overrides/config/nul.txt", "overrides/config/hello.ps1", "overrides/config/scripts/hello.json", "modrinth.index.json", "overrides/config/.hidden.json"} {
		if _, err := c.Normalize(pack(t, fixture(), name)); err == nil {
			t.Fatal(name)
		}
	}
	for _, change := range []string{"loader", "game", "external", "wrongPath", "enormous", "sha", "absolute", "repeated", "otherLoader"} {
		m := fixture()
		switch change {
		case "loader":
			m.Dependencies["fabric-loader"] = "0.15.10"
		case "game":
			m.Dependencies["minecraft"] = "1.21.1"
		case "external":
			m.Files[0].Downloads[0] = "https://example.org/pack.jar"
		case "wrongPath":
			m.Files[0].Path = "mods/../launch.jar"
		case "enormous":
			m.Files[0].Size = 1 << 38
		case "sha":
			m.Files[0].Hashes.SHA512 = "0"
		case "absolute":
			m.Files[0].Path = "/mods/a.jar"
		case "repeated":
			m.Files = append(m.Files, m.Files[0])
		case "otherLoader":
			m.Dependencies["forge"] = "1"
		}
		if _, err := c.Normalize(pack(t, m)); err == nil {
			t.Fatal(change)
		}
	}
}
func TestOnlyLocalBrowser(t *testing.T) {
	s := session{host: "127.0.0.1:1234", token: ticket()}
	for key, value := range map[string]string{"Host": "localhost", "Origin": "https://example.org", "X-Harbor": "bad", "Sec-Fetch-Site": "cross-site", "Content-Type": "text/plain", "valid": ""} {
		r := httptest.NewRequest("POST", "http://"+s.host+"/pack", strings.NewReader("{}"))
		r.Header.Set("Origin", "http://"+s.host)
		r.Header.Set("X-Harbor", s.token)
		r.Header.Set("Content-Type", "application/json")
		expected := 403
		if key == "Host" {
			r.Host = value
		} else if key == "valid" {
			expected = 200
		} else {
			r.Header.Set(key, value)
		}
		w := httptest.NewRecorder()
		s.ServeHTTP(w, r)
		if w.Code != expected {
			t.Fatal(key, w.Code)
		}
	}
}

func entries(t *testing.T, data []byte) (packverify.Manifest, map[string][]byte) {
	t.Helper()
	z, e := zip.NewReader(bytes.NewReader(data), int64(len(data)))
	if e != nil {
		t.Fatal(e)
	}
	files := map[string][]byte{}
	var m packverify.Manifest
	for _, entry := range z.File {
		if entry.FileInfo().IsDir() {
			continue
		}
		reader, e := entry.Open()
		if e != nil {
			t.Fatal(e)
		}
		b, e := io.ReadAll(io.LimitReader(reader, 8<<20))
		reader.Close()
		if e != nil {
			t.Fatal(e)
		}
		if entry.Name == "modrinth.index.json" {
			if e = json.Unmarshal(b, &m); e != nil {
				t.Fatal(e)
			}
		} else {
			files[entry.Name] = b
		}
	}
	return m, files
}
func TestOmissionsRequireReview(t *testing.T) {
	c := packverify.Invitation{Project: "1KVo5zza", Release: "TB8JallB", Minecraft: "1.21.4", LoaderVersion: "0.16.10"}
	m := fixture()
	first := m.Files[0]
	first.Path = "mods/server.jar"
	first.Env = map[string]string{"client": "unsupported", "server": "required"}
	m.Files = append(m.Files, first)
	const script = "overrides/config/crash_assistant/scripts/log_analysis/blame-mods.jexl"
	const resource = "overrides/resourcepacks/ModMenuHelper.zip"
	raw := pack(t, m, script, resource, "overrides/config/settings.toml")
	clean, err := c.Normalize(raw)
	if err != nil {
		t.Fatal(err)
	}
	index, configs := entries(t, clean.Data)
	if clean.ServerOnly != 1 || len(index.Files) != 1 || index.Files[0].Path != "mods/test.jar" || len(configs) != 1 || string(configs["overrides/config/settings.toml"]) != "{}" {
		t.Fatal("wrong client contents")
	}
	for _, name := range []string{"server only (1)", script, resource} {
		if !strings.Contains(clean.Omissions(), name) {
			t.Fatal("missing notice", name)
		}
	}
	if _, err = c.Normalize(pack(t, m, script+".jexl")); err == nil {
		t.Fatal("unexpected script")
	}
	c.Release = "other123"
	if _, err = c.Normalize(raw); err == nil {
		t.Fatal("unreviewed version")
	}
	m.Files = []packverify.Entry{first}
	if _, err = c.Normalize(pack(t, m)); err == nil {
		t.Fatal("server-only pack")
	}
}

// Optional local fixture. Neither the pack nor a derived copy is written to disk.
func TestFabulouslyOptimized15(t *testing.T) {
	folder := os.Getenv("HARBOR_FO_FIXTURE")
	if folder == "" {
		t.Skip("Set HARBOR_FO_FIXTURE to the folder containing fo.json and fo.mrpack.")
	}
	read := func(name string) []byte {
		data, err := os.ReadFile(filepath.Join(folder, name))
		if err != nil {
			t.Fatal(err)
		}
		return data
	}
	raw := read("fo.mrpack")
	meta := read("fo.json")
	hash := sha512.Sum512(raw)
	c := packverify.Invitation{Project: "1KVo5zza", Release: "TB8JallB", Minecraft: "26.3", LoaderVersion: "0.20.1", Digest: hex.EncodeToString(hash[:])}
	client := &http.Client{Transport: mockTransport(func(r *http.Request) (*http.Response, error) {
		var data []byte
		switch r.URL.String() {
		case packverify.API + "project/1KVo5zza":
			data = []byte("{\"id\":\"1KVo5zza\",\"status\":\"approved\",\"project_type\":\"modpack\",\"title\":\"Fabulously Optimized\"}")
		case packverify.API + "version/TB8JallB":
			data = meta
		case "https://cdn.modrinth.com/data/1KVo5zza/versions/TB8JallB/Fabulously.Optimized-v15.0.0.mrpack":
			data = raw
		default:
			t.Fatal("unexpected request")
		}
		return &http.Response{StatusCode: 200, ContentLength: int64(len(data)), Body: io.NopCloser(bytes.NewReader(data))}, nil
	})}
	_, clean, err := c.Check(client)
	if err != nil {
		t.Fatal(err)
	}
	before, original := entries(t, raw)
	after, copied := entries(t, clean.Data)
	for _, name := range clean.Skipped {
		if !c.SkipExtra(name) || !strings.Contains(clean.Omissions(), name) {
			t.Fatal("undisclosed omission")
		}
		delete(original, name)
	}
	if !reflect.DeepEqual(before.Files, after.Files) || !reflect.DeepEqual(before.Dependencies, after.Dependencies) || len(after.Files) != 50 {
		t.Fatal("client files or dependency changes")
	}
	if len(clean.Skipped) != 3 || len(copied) != 46 || !reflect.DeepEqual(original, copied) {
		t.Fatal("wrong override files", len(clean.Skipped), len(copied))
	}
	t.Log("50 client entries preserved, 46 text overrides byte-for-byte, 3 disclosed omissions")
}
