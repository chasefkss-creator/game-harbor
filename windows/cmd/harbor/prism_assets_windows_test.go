package main

import (
	"crypto/sha512"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"testing"
)

func TestPrismAssetDownload(t *testing.T) {
	f := newPrismFixture(t)
	raw := string(modArchive(t, "pack.mcmeta", "{}"))
	digest := fmt.Sprintf("%x", sha512.Sum512([]byte(raw)))
	content := raw
	stubMods(t, func(r *http.Request) (int, string) {
		switch r.URL.Host + r.URL.Path {
		case "api.modrinth.com/v2/project/Proj0001/version":
			return 200, fmt.Sprintf(`[{"id":"Vers0001","project_id":"Proj0001","status":"listed","version_type":"release","loaders":["minecraft"],"game_versions":["1.21"],"files":[{"url":"https://cdn.modrinth.com/data/Proj0001/versions/Vers0001/Pack.zip","hashes":{"sha512":"%s"},"filename":"Pack.zip","primary":true,"size":%d}]}]`, digest, len(raw))
		case "cdn.modrinth.com/data/Proj0001/versions/Vers0001/Pack.zip":
			return 200, content
		}
		t.Error("unexpected request")
		return 404, ""
	})
	q := prismRequest{Project: "Proj0001", Section: "resourcepack", Game: "1.21"}
	if _, err := f.run(t, "assetreview", q); err == nil {
		t.Fatal("consent")
	}
	q.Confirm = true
	meta, err := f.run(t, "assetreview", q)
	if err != nil || meta["sha"] != digest {
		t.Fatal(meta, err)
	}
	q.Plan = digest
	q.Release = "Vers0001"
	content = "PK\x03\x04changed"
	if _, err = f.run(t, "assetsave", q); err == nil {
		t.Fatal("checksum")
	}
	content = raw
	saved, err := f.run(t, "assetsave", q)
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(f.downloads, saved["saved"].(string))
	if data, e := os.ReadFile(path); e != nil || string(data) != raw {
		t.Fatal(e)
	}
	if _, err = f.run(t, "assetsave", q); err == nil {
		t.Fatal("overwrote download")
	}
}
