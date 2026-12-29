package packcheck_test

import (
	"archive/zip"
	"bytes"
	"crypto/sha512"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"reflect"
	"strings"
	"testing"
	"time"

	"gameharbor.local/pack-helper/packcheck"
)

// Only publisher metadata and the three pinned archives. Never fetch their mods.
func TestPublishedPacks(t *testing.T) {
	if os.Getenv("HARBOR_PACKCHECK_LIVE") != "1" {
		t.Skip("set HARBOR_PACKCHECK_LIVE=1 to fetch public releases")
	}
	for _, v := range []struct {
		project, release, game, number, digest, omission string
		count                                            int
	}{
		{"BYN9yKrV", "piNn0bLC", "26.4.1", "26.7.0+mc26.4.1.fabric", "5922e3d9278c5045360573a7cbc7931d8e481c38925a0c6c8abe099b97e49025a16de3d7275553d78d6ab6eeda9dff6c5573f6506efbf17ebd6f32bee0b744a9", "server only (2)", 26},
		{"1KVo5zza", "TB8JallB", "26.3", "15.0.0", "d239f59b18c2a5957dd09a0988dc9aba53260fd4f062374dfb686fb85d38849073a7075ebb1deb721a3208b8a388b3e06e1adc4613cc58ef77f845662407c069", "ModMenuHelper.zip", 50},
		{"kUSmramu", "6aL9CY00", "26.4.1", "26.4.1.2", "bd26a4cfbf352346c991b6b624e41e488924f545ad114cf0e0abf5de93281777dddb387ddbe5caa77e916c1b08858566f199b40976addf974f97dc5a4bd128f4", "", 170},
	} {
		t.Run(v.release, func(t *testing.T) {
			digest, e := hex.DecodeString(v.digest)
			if e != nil {
				t.Fatal(e)
			}
			p, e := packcheck.Review(&http.Client{Timeout: 30 * time.Second}, v.project, v.release, v.game, digest[:18])
			if e != nil {
				t.Fatal(e)
			}
			if p.Title == "" || p.Version != v.number || p.Fabric != "0.20.1" || p.Digest != v.digest || len(p.Files) != v.count || !strings.Contains(p.Omissions, v.omission) || v.omission == "" && p.Omissions != "" {
				t.Fatal("incorrect metadata", p.Title, p.Version, p.Fabric, len(p.Files), p.Omissions)
			}
			for _, f := range p.Files {
				if f.Env["client"] == "unsupported" {
					t.Fatal("server-only file", f.Path)
				}
			}
			z, e := zip.NewReader(bytes.NewReader(p.Data), int64(len(p.Data)))
			if e != nil {
				t.Fatal(e)
			}
			m, e := z.Open("modrinth.index.json")
			if e != nil {
				t.Fatal(e)
			}
			defer m.Close()
			var idx struct{ Files []packcheck.Entry }
			if json.NewDecoder(m).Decode(&idx) != nil || !reflect.DeepEqual(idx.Files, p.Files) {
				t.Fatal("normalized manifest mismatch")
			}
			t.Log(p.Title, p.Version, len(p.Files), "client entries")
		})
	}
}

type responder func(*http.Request) *http.Response

func (r responder) RoundTrip(req *http.Request) (*http.Response, error) { return r(req), nil }

func TestReviewInput(t *testing.T) {
	client := &http.Client{Transport: responder(func(*http.Request) *http.Response {
		t.Fatal("invalid input reached network")
		return nil
	})}
	for _, x := range []struct {
		p, r, g string
		n       int
	}{
		{"a", "ABCDEFGH", "26.3", 18}, {"AAAAAAAA", "../defgh", "26.3", 18}, {"AAAAAAAA", "ABCDEFGH", "26.3/../", 18},
		{"AAAAAAAA", "ABCDEFGH", "latest", 18}, {"AAAAAAAA", "ABCDEFGH", "26.3", 0}, {"AAAAAAAA", "ABCDEFGH", "26.3", 17}, {"AAAAAAAA", "ABCDEFGH", "26.3", 19}, {"AAAAAAAA", "ABCDEFGH", "26.3", 64},
	} {
		if p, e := packcheck.Review(client, x.p, x.r, x.g, make([]byte, x.n)); e == nil || p != nil {
			t.Errorf("accepted %+v", x)
		}
	}
}

func TestReview(t *testing.T) {
	for _, kind := range []string{"ok", "badPrefix", "badFullDigest", "changedArchive", "badLoader", "wrongVersion", "redirect", "unapproved", "invalidHash", "extraScript"} {
		t.Run(kind, func(t *testing.T) {
			var archive bytes.Buffer
			w := zip.NewWriter(&archive)
			f, e := w.Create("modrinth.index.json")
			if e != nil {
				t.Fatal(e)
			}
			loader, game := "0.20.1", "26.3"
			if kind == "badLoader" {
				loader = "latest"
			}
			if kind == "wrongVersion" {
				game = "26.4.1"
			}
			item := func(name, rule string) packcheck.Entry {
				file := packcheck.Entry{Path: "mods/" + name + ".jar", Env: map[string]string{"client": rule}, Downloads: []string{"https://cdn.modrinth.com/data/AAAAAAAA/versions/BBBBBBBB/" + name + ".jar"}, Size: 5}
				file.Hashes.SHA1 = strings.Repeat("a", 40)
				file.Hashes.SHA512 = strings.Repeat("b", 128)
				return file
			}
			manifest := map[string]any{"formatVersion": 1, "game": "minecraft", "dependencies": map[string]string{"minecraft": game, "fabric-loader": loader}, "files": []packcheck.Entry{item("maybe", "optional"), item("server", "unsupported")}}
			if e = json.NewEncoder(f).Encode(manifest); e != nil {
				t.Fatal(e)
			}
			if kind == "extraScript" {
				if _, e = w.Create("overrides/start.bat"); e != nil {
					t.Fatal(e)
				}
			}
			if e = w.Close(); e != nil {
				t.Fatal(e)
			}
			raw := archive.Bytes()
			hash := sha512.Sum512(raw)
			prefix := bytes.Clone(hash[:18])
			if kind == "badPrefix" {
				prefix[17] ^= 1
			}
			if kind == "changedArchive" {
				raw[len(raw)-1] ^= 1
			}
			if kind == "badFullDigest" {
				hash[63] ^= 1
			}
			digest := hex.EncodeToString(hash[:])
			if kind == "invalidHash" {
				digest = digest[:36]
			}
			const url = "https://cdn.modrinth.com/data/AAAAAAAA/versions/BBBBBBBB/demo.mrpack"
			fetched := false
			client := &http.Client{Transport: responder(func(r *http.Request) *http.Response {
				var data []byte
				switch r.URL.String() {
				case "https://api.modrinth.com/v2/project/AAAAAAAA":
					if kind == "redirect" {
						return &http.Response{StatusCode: 302, Header: http.Header{"Location": []string{"https://example.invalid"}}, Body: http.NoBody}
					}
					status := "approved"
					if kind == "unapproved" {
						status = "private"
					}
					data = []byte(fmt.Sprintf(`{"id":"AAAAAAAA","project_type":"modpack","status":"%s","title":"Demo"}`, status))
				case "https://api.modrinth.com/v2/version/BBBBBBBB":
					data = []byte(fmt.Sprintf(`{"id":"BBBBBBBB","project_id":"AAAAAAAA","version_number":"demo-version","game_versions":["26.3"],"loaders":["fabric"],"status":"listed","files":[{"primary":true,"filename":"demo.mrpack","url":"%s","size":%d,"hashes":{"sha512":"%s"}}]}`, url, len(raw), digest))
				case url:
					fetched = true
					data = raw
				default:
					t.Fatalf("unexpected request %s", r.URL)
				}
				return &http.Response{StatusCode: 200, ContentLength: int64(len(data)), Body: io.NopCloser(bytes.NewReader(data))}
			})}
			p, e := packcheck.Review(client, "AAAAAAAA", "BBBBBBBB", "26.3", prefix)
			if kind != "ok" {
				if e == nil || p != nil {
					t.Fatal("invalid review succeeded")
				}
				if fetched && (kind == "badPrefix" || kind == "unapproved" || kind == "invalidHash") {
					t.Fatal("downloaded before checking publisher")
				}
				return
			}
			if e != nil {
				t.Fatal(e)
			}
			if p.Title != "Demo" || p.Version != "demo-version" || p.Digest != digest || p.Fabric != "0.20.1" || len(p.Files) != 1 || p.Files[0].Env["client"] != "optional" || p.Files[0].Path != "mods/maybe.jar" || !strings.Contains(p.Omissions, "server only (1)") {
				t.Fatal("wrong review metadata")
			}
		})
	}
}
