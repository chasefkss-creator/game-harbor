package customsync

import (
	"archive/zip"
	"bytes"
	"context"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestClientExport(t *testing.T) {
	fake, files := resolveFixture(t, 3)
	for i := range files {
		files[i].SHA1 = fmt.Sprintf("%040x", i+1)
		fake.versions[files[i].SHA512]["files"].([]map[string]any)[1]["hashes"].(map[string]string)["sha1"] = files[i].SHA1
	}
	matches, err := Resolve(context.Background(), &http.Client{Transport: fake}, "1.21.1", "fabric", files)
	if err != nil {
		t.Fatal(err)
	}
	for i, m := range matches {
		matches[i].URL = "https://cdn.modrinth.com/data/" + m.ProjectID + "/versions/" + m.VersionID + "/" + m.Filename
	}
	matches[1].Side = "optional"
	matches[2].Side = "unsupported"
	matches[0].dependencies = []dependency{{Kind: "required", Project: matches[1].ProjectID, Version: matches[1].VersionID}}
	build := func(ms []Match) (Export, error) { return assemble("1.21.1", "fabric", "0.16.14", files, ms) }
	pack, err := build(matches)
	if err != nil || pack.ServerOnly != 1 || pack.Optional != 1 || pack.Required != 1 {
		t.Fatal(err)
	}
	z, err := zip.NewReader(bytes.NewReader(pack.Archive), int64(len(pack.Archive)))
	if err != nil || len(z.File) != 1 || z.File[0].Name != "modrinth.index.json" {
		t.Fatal("unexpected archive")
	}
	r, err := z.File[0].Open()
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	raw, err := io.ReadAll(r)
	if err != nil || bytes.Contains(raw, []byte("local-")) || bytes.Contains(raw, []byte("mod-2.jar")) || !bytes.Contains(raw, []byte("mod-1.jar")) {
		t.Fatal(string(raw))
	}
	for name, change := range map[string]func([]Match){
		"unknown side":       func(m []Match) { m[1].Side = "unknown" },
		"missing dependency": func(m []Match) { m[1].Side = "unsupported" },
		"conflict":           func(m []Match) { m[0].dependencies = []dependency{{Kind: "incompatible", Project: m[1].ProjectID}} },
		"wrong version": func(m []Match) {
			m[0].dependencies = []dependency{{Kind: "required", Project: m[1].ProjectID, Version: "other123"}}
		},
		"wrong URL": func(m []Match) { m[0].URL = m[1].URL },
		"duplicate": func(m []Match) { m[1] = m[0] },
	} {
		t.Run(name, func(t *testing.T) {
			ms := append([]Match(nil), matches...)
			change(ms)
			if result, err := build(ms); err == nil || result.Code != "" || result.Archive != nil {
				t.Fatal("accepted incomplete pack")
			}
		})
	}
}

func TestChangeDuringLookup(t *testing.T) {
	dir := t.TempDir()
	makeJar := func(s string) {
		var b bytes.Buffer
		w := zip.NewWriter(&b)
		f, _ := w.Create("fabric.mod.json")
		io.WriteString(f, s)
		w.Close()
		if err := os.WriteFile(filepath.Join(dir, "test.jar"), b.Bytes(), 0600); err != nil {
			t.Fatal(err)
		}
	}
	makeJar("first")
	ctx := context.Background()
	files, err := Scan(ctx, dir)
	if err != nil {
		t.Fatal(err)
	}
	fake, initial := resolveFixture(t, 1)
	v := fake.versions[initial[0].SHA512]
	item := v["files"].([]map[string]any)[1]
	item["size"] = files[0].Size
	item["hashes"] = map[string]string{"sha512": files[0].SHA512, "sha1": files[0].SHA1}
	fake.versions[files[0].SHA512] = v
	fake.respond = func(r *http.Request) *http.Response {
		if r.Method == "POST" {
			makeJar("second")
		}
		return nil
	}
	if p, err := Prepare(ctx, &http.Client{Transport: fake}, dir, "1.21.1", "0.16.14"); err == nil || !strings.Contains(err.Error(), "changed during") || p.Archive != nil {
		t.Fatalf("expected changed server, got %v", err)
	}
}
