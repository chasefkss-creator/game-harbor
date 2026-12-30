package launcher

import (
	"crypto/sha1"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

type catalogFixture struct {
	t                                 *testing.T
	index, metaURL, meta, jarURL, jar string
	requests                          []string
	redirect                          bool
}

func fixtureCatalog(t *testing.T, host string, size int) *catalogFixture {
	f := &catalogFixture{t: t, jar: "test jar"}
	jarID := fmt.Sprintf("%x", sha1.Sum([]byte(f.jar)))
	f.jarURL = "https://" + host + "/v1/objects/" + jarID + "/client.jar"
	f.meta = fmt.Sprintf(`{"id":"1.21.4","type":"release","javaVersion":{"majorVersion":21},"downloads":{"client":{"url":%q,"sha1":%q,"size":%d}}}`, f.jarURL, jarID, size)
	metaID := fmt.Sprintf("%x", sha1.Sum([]byte(f.meta)))
	f.metaURL = metadataBase + "/v1/packages/" + metaID + "/1.21.4.json"
	f.index = fmt.Sprintf(`{"latest":{"release":"1.21.4"},"versions":[{"id":"1.21.4","type":"release","url":%q,"sha1":%q}]}`, f.metaURL, metaID)
	return f
}

func (f *catalogFixture) RoundTrip(req *http.Request) (*http.Response, error) {
	url := req.URL.String()
	f.requests = append(f.requests, url)
	var raw string
	switch url {
	case manifestURL:
		raw = f.index
	case f.metaURL:
		raw = f.meta
	case f.jarURL:
		raw = f.jar
	default:
		f.t.Fatalf("unexpected URL %q", url)
	}
	r := &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(strings.NewReader(raw)), ContentLength: -1}
	if f.redirect {
		r.StatusCode = http.StatusFound
		r.Header = http.Header{"Location": {"https://example.invalid/other"}}
	}
	return r, nil
}

func TestPrepareClientReusesOnlyVerifiedFiles(t *testing.T) {
	for _, host := range []string{"piston-data.mojang.com", "launcher.mojang.com"} {
		t.Run(host, func(t *testing.T) {
			dir := t.TempDir()
			f := fixtureCatalog(t, host, 8)
			for n, expected := range []int{3, 1, 3} {
				id := "1.21.4"
				if n == 0 {
					id = "latest-release"
				}
				f.requests = nil
				c, err := prepareClient(t.Context(), dir, id, f)
				if err != nil {
					t.Fatal(err)
				}
				if c.VersionID != "1.21.4" || c.JavaMajor != 21 || string(c.metadata) != f.meta || len(f.requests) != expected {
					t.Fatalf("incorrect result %+v, requests %v", c, f.requests)
				}
				for path, want := range map[string]string{c.MetadataPath: f.meta, c.ClientPath: f.jar} {
					got, err := os.ReadFile(path)
					if err != nil || filepath.Dir(path) != dir || string(got) != want {
						t.Fatalf("unexpected cache file %s: %v", path, err)
					}
					if n == 1 {
						if err := os.WriteFile(path, []byte(strings.Repeat("x", len(want))), 0600); err != nil {
							t.Fatal(err)
						}
					}
				}
			}
		})
	}
}

func TestPrepareClientRefusesBadResponses(t *testing.T) {
	for _, tc := range []struct {
		name, version, host string
		size, requests      int
		change              func(*catalogFixture)
	}{
		{"unsafe ID", "../1.21.4", "", 8, 0, nil},
		{"unknown release", "1.21.5", "", 8, 1, nil},
		{"wrong metadata host", "1.21.4", "", 8, 1, func(f *catalogFixture) {
			f.index = strings.Replace(f.index, metadataBase, "https://example.invalid", 1)
		}},
		{"redirect", "1.21.4", "", 8, 1, func(f *catalogFixture) { f.redirect = true }},
		{"oversize manifest", "1.21.4", "", 8, 1, func(f *catalogFixture) { f.index += strings.Repeat(" ", maxJSON) }},
		{"bad metadata checksum", "1.21.4", "", 8, 2, func(f *catalogFixture) { f.meta += " " }},
		{"wrong client host", "1.21.4", "piston-data.mojang.com.example.invalid", 8, 2, nil},
		{"oversize client", "1.21.4", "", maxClient + 1, 2, nil},
		{"truncated client", "1.21.4", "", 8, 3, func(f *catalogFixture) { f.jar = "short" }},
		{"extra client bytes", "1.21.4", "", 8, 3, func(f *catalogFixture) { f.jar += "!" }},
		{"bad client checksum", "1.21.4", "", 8, 3, func(f *catalogFixture) { f.jar = "bad file" }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			host := tc.host
			if host == "" {
				host = "piston-data.mojang.com"
			}
			f := fixtureCatalog(t, host, tc.size)
			if tc.change != nil {
				tc.change(f)
			}
			if _, err := prepareClient(t.Context(), dir, tc.version, f); err == nil || len(f.requests) != tc.requests {
				t.Fatalf("err=%v requests=%v", err, f.requests)
			}
			files, err := os.ReadDir(dir)
			if err != nil {
				t.Fatal(err)
			}
			for _, file := range files {
				if file.Name() != fmt.Sprintf("%x.json", sha1.Sum([]byte(f.meta))) {
					t.Fatalf("unexpected file %q", file.Name())
				}
			}
		})
	}
}

func TestClientCacheRejectsSymlink(t *testing.T) {
	dir := t.TempDir()
	f := fixtureCatalog(t, "piston-data.mojang.com", 8)
	target := filepath.Join(t.TempDir(), "outside")
	if err := os.WriteFile(target, []byte("original"), 0600); err != nil {
		t.Fatal(err)
	}
	name := fmt.Sprintf("%x.jar", sha1.Sum([]byte(f.jar)))
	if err := os.Symlink(target, filepath.Join(dir, name)); err != nil {
		t.Skip(err)
	}
	if _, err := prepareClient(t.Context(), dir, "latest-release", f); err == nil {
		t.Fatal("accepted symlink")
	}
	if got, err := os.ReadFile(target); err != nil || string(got) != "original" {
		t.Fatal("outside file modified")
	}
}

func TestAssetIndexValidatesURLBeforeCacheHit(t *testing.T) {
	dir := t.TempDir()
	raw := []byte(`{"objects":{}}`)
	id := fmt.Sprintf("%x", sha1.Sum(raw))
	if err := os.WriteFile(filepath.Join(dir, id+".json"), raw, 0600); err != nil {
		t.Fatal(err)
	}
	url := metadataBase + "/v1/packages/" + id + "/17.json"
	for _, ref := range []string{url, strings.Replace(url, "piston-meta", "launchermeta", 1)} {
		got, err := fetchAssetIndex(t.Context(), dir, ref, id, int64(len(raw)))
		if err != nil || string(got) != string(raw) {
			t.Fatalf("index cache read failed: %v", err)
		}
	}
	for _, bad := range []string{strings.Replace(url, "https", "http", 1), strings.Replace(url, id, strings.Repeat("a", 40), 1), url + "?extra", strings.Replace(url, metadataBase, "https://example.invalid", 1)} {
		if _, err := fetchAssetIndex(t.Context(), dir, bad, id, int64(len(raw))); err == nil {
			t.Fatalf("accepted %q", bad)
		}
	}
}
