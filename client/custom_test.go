package main

import (
	"archive/zip"
	"bytes"
	"crypto/sha512"
	"encoding/hex"
	"encoding/json"
	"gameharbor.local/pack-helper/internal/packverify"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func digestOf(b []byte) string {
	sum := sha512.Sum512(b)
	return hex.EncodeToString(sum[:])
}
func fakeJar(t *testing.T, id string) []byte {
	var buf bytes.Buffer
	z := zip.NewWriter(&buf)
	w, e := z.Create("fabric.mod.json")
	if e != nil {
		t.Fatal(e)
	}
	if json.NewEncoder(w).Encode(map[string]string{"id": id}) != nil || z.Close() != nil {
		t.Fatal("fixture")
	}
	return buf.Bytes()
}
func customFile(t *testing.T, m packverify.Manifest, missing []extraMod) ([]byte, string) {
	var b bytes.Buffer
	z := zip.NewWriter(&b)
	write := func(key string, value any) {
		w, e := z.Create(key)
		if e != nil || json.NewEncoder(w).Encode(value) != nil {
			t.Fatal("fixture")
		}
	}
	write("modrinth.index.json", m)
	if missing != nil {
		write("game-harbor.missing.json", missing)
	}
	if z.Close() != nil {
		t.Fatal("fixture")
	}
	return b.Bytes(), "GH2." + digestOf(b.Bytes())
}
func TestServerOnlyNeedsNoPrism(t *testing.T) {
	m := fixture()
	for i := range m.Files {
		m.Files[i].Env = map[string]string{"client": "unsupported", "server": "required"}
	}
	data, code := customFile(t, m, nil)
	s := new(session)
	got := s.dispatch("custom", code, "", bytes.NewReader(data))
	if !strings.Contains(got["message"], m.Dependencies["minecraft"]) || s.approval != "" || s.custom != nil {
		t.Fatal(got)
	}
}

func TestCustomLocalFiles(t *testing.T) {
	first, second := fakeJar(t, "apple"), fakeJar(t, "banana")
	m := fixture()
	server := m.Files[0]
	server.Path = "mods/server.jar"
	server.Hashes.SHA512 = strings.Repeat("a", 128)
	server.Env = map[string]string{"client": "unsupported", "server": "required"}
	m.Files = append(m.Files, server)
	b, code := customFile(t, m, []extraMod{
		{Name: "apple.jar", SHA512: digestOf(first), Size: int64(len(first)), Side: "both", CurseProject: 120, CurseFile: 440, CurseSlug: "test-mod"},
		{Name: "banana.jar", SHA512: digestOf(second), Size: int64(len(second)), Side: "client"},
		{Name: "server-extra.jar", SHA512: strings.Repeat("c", 128), Size: 40, Side: "server"},
	})
	imported := 0
	s := session{host: "127.0.0.1:44", token: ticket(), cache: t.TempDir(), launcher: "mock", launch: func(name string, args ...string) error {
		imported++
		if len(args) != 2 || args[0] != "-I" || name != "mock" {
			t.Fatal("unexpected launcher args")
		}
		data, e := os.ReadFile(args[1])
		if e != nil {
			t.Fatal(e)
		}
		mods, files := entries(t, data)
		if len(mods.Files) != 1 || len(files) != 2 {
			t.Fatal("wrong count")
		}
		for _, jar := range [][]byte{first, second} {
			if !bytes.Equal(files["overrides/mods/game-harbor-"+digestOf(jar)[:32]+".jar"], jar) {
				t.Fatal("wrong jar")
			}
		}
		return nil
	}}
	defer s.reset()
	post := func(path, header, value string, data []byte) result {
		r := httptest.NewRequest("POST", "http://"+s.host+path, bytes.NewReader(data))
		r.Header.Set("Origin", "http://"+s.host)
		r.Header.Set("Content-Type", "application/octet-stream")
		r.Header.Set("X-Harbor", s.token)
		r.Header.Set(header, value)
		w := httptest.NewRecorder()
		s.ServeHTTP(w, r)
		var resp result
		if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &resp) != nil {
			t.Fatal(w.Code)
		}
		return resp
	}
	if r := post("/custom", "X-Pack-Code", code, append(b, 0)); r["error"] == "" {
		t.Fatal("wrong hash")
	}
	r := post("/custom", "X-Pack-Code", code, b)
	if r["source:apple.jar"] != "https://www.curseforge.com/minecraft/mc-mods/test-mod/files/440" {
		t.Fatal("missing source hint")
	}
	upload := r["upload"]
	if r["approval"] != "" || upload == "" || !strings.Contains(r["missing"], "120") || strings.Contains(r["missing"], "server-extra") {
		t.Fatal(r)
	}
	if s.action("import", "", upload)["error"] == "" {
		t.Fatal("imported prematurely")
	}
	if post("/extra", "X-File-Check", upload, []byte("wrong"))["error"] == "" {
		t.Fatal("wrong jar")
	}
	r = post("/extra", "X-File-Check", upload, second)
	if r["approval"] != "" || !strings.Contains(r["missing"], "apple.jar") || strings.Contains(r["missing"], "banana.jar") {
		t.Fatal(r)
	}
	dir := s.custom.folder
	r = post("/extra", "X-File-Check", upload, first)
	if r["approval"] == "" || r["upload"] != "" || !strings.Contains(r["omissions"], "2") || imported != 0 {
		t.Fatal(r)
	}
	if s.action("import", "", r["approval"])["message"] == "" || imported != 1 {
		t.Fatal("did not import")
	}
	if _, e := os.Stat(dir); !os.IsNotExist(e) {
		t.Fatal("temporary files remain")
	}
}
func TestLocalLimitsAndConsent(t *testing.T) {
	m := fixture()
	for _, key := range []string{"unknown", "redirect", "files", "size", "name", "sha", "unsafe", "loader", "hooks", "large"} {
		t.Run(key, func(t *testing.T) {
			source := fixture()
			var missing []extraMod
			switch key {
			case "unknown":
				source.Dependencies["quilt"] = "0.1"
			case "redirect":
				source.Files[0].Downloads[0] = "https://cdn.modrinth.com.bad.invalid/data/abcdefgh/versions/12345678/sample.jar"
			case "files":
				source.Files = append(source.Files, m.Files[0])
			case "size":
				source.Files[0].Size = packverify.MaxPack + 1
			case "name":
				source.Files[0].Path = "mods/../x.jar"
			case "sha":
				source.Files[0].Hashes.SHA512 = "bad"
			case "unsafe":
				missing = []extraMod{{Name: "../p.jar", SHA512: strings.Repeat("c", 128), Size: 100, Side: "both"}}
			case "loader":
				source.Dependencies["minecraft"] = "latest"
			}
			b, c := customFile(t, source, missing)
			if key == "hooks" {
				b = pack(t, source, "overrides/options.txt")
				c = "GH2." + digestOf(b)
			}
			if key == "large" {
				b = make([]byte, maxCustom+1)
				c = "GH2." + digestOf(b)
			}
			if _, e := customManifest(b, c); e == nil {
				t.Fatal("should reject unsupported input")
			}
		})
	}
	s := session{launcher: "mock", cache: t.TempDir(), launch: func(string, ...string) error { t.Fatal("unexpected launch"); return nil }}
	defer s.reset()
	b, c := customFile(t, m, nil)
	first := s.dispatch("custom", c, "", bytes.NewReader(b))
	if first["approval"] == "" {
		t.Fatal(first)
	}
	jar := fakeJar(t, "manual")
	m.Files = []packverify.Entry{}
	b, c = customFile(t, m, []extraMod{{Name: "manual.jar", SHA512: digestOf(jar), Side: "both", Size: int64(len(jar))}})
	r := s.dispatch("custom", c, "", bytes.NewReader(b))
	if r["upload"] == "" || s.action("import", "", first["approval"])["error"] == "" {
		t.Fatal("stale approval")
	}
	r = s.dispatch("extra", "", r["upload"], bytes.NewReader(jar))
	if r["approval"] == "" {
		t.Fatal(r)
	}
	if os.WriteFile(filepath.Join(s.custom.folder, digestOf(jar)), []byte("changed"), 0600) != nil {
		t.Fatal("fixture")
	}
	if s.action("import", "", r["approval"])["error"] == "" {
		t.Fatal("staged contents changed")
	}
}

// Optional parser-only compatibility check. Sources must be a known local export
// and approved mod directory. No files are staged, launched or downloaded.
func TestCustomFOFixture(t *testing.T) {
	file, mods := os.Getenv("HARBOR_GH2_FIXTURE"), os.Getenv("HARBOR_GH2_MODS")
	if file == "" || mods == "" {
		t.Skip("External custom pack fixtures not supplied")
	}
	input, e := os.ReadFile(file)
	if e != nil {
		t.Fatal("read fixture")
	}
	p, e := customManifest(input, "GH2."+digestOf(input))
	if e != nil {
		t.Fatal(e)
	}
	if p.count != 70 || p.serverOnly != 2 || len(p.waiting) != 2 {
		t.Fatal(p.count, p.serverOnly, len(p.waiting))
	}
	for _, expected := range p.waiting {
		file := filepath.Join(mods, expected.Name)
		info, err := os.Lstat(file)
		if err != nil || !info.Mode().IsRegular() || info.Size() != expected.Size {
			t.Fatal("unexpected fixture")
		}
		data, err := os.ReadFile(file)
		if err != nil || digestOf(data) != expected.SHA512 || !isFabric(data) {
			t.Fatal("mod verification")
		}
	}
	t.Log("70 downloads, 2 server-only exclusions, 2 exact local JARs, Minecraft", p.minecraft, "Fabric", p.fabric)
}

func TestFabricDescriptorCompatibility(t *testing.T) {
	if !descriptor([]byte("{\"id\":\"test\",\"description\":\"two\nlines\"}")) {
		t.Fatal("multiline description")
	}
	if descriptor([]byte("{}")) || descriptor([]byte("{\"id\":\"  \"}")) || descriptor([]byte("{\"id\":0}")) {
		t.Fatal("invalid ID")
	}
}

func TestSourceHints(t *testing.T) {
	for _, item := range []extraMod{
		{CurseSlug: "hello", CurseFile: 1},
		{CurseSlug: "hello", CurseProject: 2},
		{CurseSlug: "hello", CurseProject: 2, CurseFile: -1},
		{CurseSlug: "hello/../../bad", CurseProject: 2, CurseFile: 1},
		{CurseSlug: "https://example.invalid", CurseProject: 2, CurseFile: 1},
		{CurseSlug: strings.Repeat("x", 101), CurseProject: 2, CurseFile: 1},
	} {
		if item.sourceHint() != "" {
			t.Fatal("unexpected source hint")
		}
	}
}
