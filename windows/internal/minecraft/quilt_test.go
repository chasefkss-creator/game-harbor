package minecraft

import (
	"archive/zip"
	"bytes"
	"context"
	"crypto/sha256"
	"crypto/sha512"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

type quiltFiles map[string][]byte

func (files quiltFiles) RoundTrip(r *http.Request) (*http.Response, error) {
	b, ok := files[r.URL.String()]
	if !ok {
		return nil, fmt.Errorf("unexpected URL %s", r.URL)
	}
	return &http.Response{StatusCode: 200, ContentLength: int64(len(b)), Body: io.NopCloser(bytes.NewReader(b))}, nil
}

func TestQuiltServer(t *testing.T) {
	if len(quiltLibraries) != 11 {
		t.Fatal("wrong Quilt library count")
	}
	args := quiltArgs()
	if len(args) != 4 || args[0] != "-cp" || strings.Contains(args[1], "*") || len(filepath.SplitList(args[1])) != 12 || args[2] != quiltMain || args[3] != "nogui" {
		t.Fatal(args)
	}
	for _, lib := range quiltLibraries {
		if len(lib.digest) != 64 || lib.size <= 0 || !strings.HasPrefix(lib.url, "https://maven.fabricmc.net/") && !strings.HasPrefix(lib.url, "https://maven.quiltmc.org/repository/release/") {
			t.Fatal(lib)
		}
	}
	oldLibraries, oldReleases, oldClient := quiltLibraries, Releases, downloader
	defer func() { quiltLibraries, Releases, downloader = oldLibraries, oldReleases, oldClient }()
	release, _ := FindRelease("1.21.1")
	vanilla, lib := []byte("vanilla"), []byte("loader")
	release.Size, release.SHA256 = int64(len(vanilla)), fmt.Sprintf("%x", sha256.Sum256(vanilla))
	Releases = []Release{release}
	quiltLibraries = []artifact{{"https://maven.quiltmc.org/test.jar", fmt.Sprintf("%x", sha256.Sum256(lib)), int64(len(lib))}}
	files := quiltFiles{release.server().url: vanilla, quiltLibraries[0].url: lib}
	downloader = &http.Client{Transport: files}
	zipBytes := func(member, contents string) []byte {
		var data bytes.Buffer
		archive := zip.NewWriter(&data)
		out, err := archive.Create(member)
		if err != nil {
			t.Fatal(err)
		}
		if _, err = io.WriteString(out, contents); err != nil || archive.Close() != nil {
			t.Fatal("fixture failed")
		}
		return data.Bytes()
	}
	deps := map[string]string{"minecraft": "1.21.1", "quilt-loader": "0.27.1"}
	var entries []any
	for i, side := range []string{"dedicated_server", "client"} {
		data := zipBytes("quilt.mod.json", fmt.Sprintf(`{"schema_version":1,"quilt_loader":{"id":"demo%d"},"minecraft":{"environment":%q}}`, i, side))
		url := fmt.Sprintf("https://cdn.modrinth.com/data/Pack0123/versions/Ver12345/test%d.jar", i)
		files[url] = data
		entries = append(entries, map[string]any{"path": fmt.Sprintf("mods/demo%d.jar", i), "fileSize": len(data), "hashes": map[string]string{"sha512": fmt.Sprintf("%x", sha512.Sum512(data))}, "downloads": []string{url}})
	}
	inspect := func() (Pack, error) {
		index, _ := json.Marshal(map[string]any{"formatVersion": 1, "game": "minecraft", "name": "Test Quilt", "dependencies": deps, "files": entries})
		file := filepath.Join(t.TempDir(), "test.mrpack")
		if err := os.WriteFile(file, zipBytes("modrinth.index.json", string(index)), 0600); err != nil {
			t.Fatal(err)
		}
		return Import(file)
	}
	p, err := inspect()
	if err != nil || !p.quilt() || p.Family() != "quilt" || p.ClientCode() != "" || len(p.Mods) != 2 {
		t.Fatal(p, err)
	}
	dir := t.TempDir()
	if err = preparePack(context.Background(), dir, p); err != nil {
		t.Fatal(err)
	}
	mods, err := os.ReadDir(filepath.Join(dir, "mods"))
	if err != nil || len(mods) != 1 || mods[0].Name() != p.Mods[0].SHA512[:32]+".jar" {
		t.Fatal(mods, err)
	}
	downloader = &http.Client{Transport: offlineTransport{}}
	if err = preparePack(context.Background(), dir, p); err != nil {
		t.Fatal("offline", err)
	}
	if err = os.WriteFile(filepath.Join(dir, "test.jar"), []byte("broken"), 0600); err != nil {
		t.Fatal(err)
	}
	if preparePack(context.Background(), dir, p) == nil {
		t.Fatal("accepted damaged library")
	}
	for _, bad := range []string{`{"quilt_loader":{"id":"test"}}`, `{"schema_version":1,"quilt_loader":{"id":"a","id":"b"}}`, `{"schema_version":1,"quilt_loader":{"id":"test"},"minecraft":{"environment":"other"}}`} {
		if _, err = quiltSide([]byte(bad)); err == nil {
			t.Fatal("bad descriptor", bad)
		}
	}
	deps["quilt-loader"] = "0.27.2"
	if _, err = inspect(); err == nil {
		t.Fatal("accepted unpinned version")
	}
	deps["quilt-loader"] = "0.27.1"
	deps["fabric-loader"] = "0.16.14"
	if _, err = inspect(); err == nil {
		t.Fatal("accepted mixed loaders")
	}
}
