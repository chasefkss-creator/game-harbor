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

const runtimeRequirements = `{"javaVersion":{"component":"java-runtime-delta","majorVersion":21}}`

type runtimeTransport map[string]string

func (responses runtimeTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	raw, ok := responses[req.URL.String()]
	if !ok {
		return nil, fmt.Errorf("unexpected download %s", req.URL)
	}
	return &http.Response{StatusCode: 200, ContentLength: -1, Body: io.NopCloser(strings.NewReader(raw))}, nil
}

func runtimeFixture(system, exe string) (runtimeTransport, string, string) {
	data := "fixture"
	hash := fmt.Sprintf("%x", sha1.Sum([]byte(data)))
	url := "https://piston-data.mojang.com/v1/objects/" + hash + "/java"
	files := fmt.Sprintf(`{"files":{"bin":{"type":"directory"},"bin/%s":{"type":"file","executable":true,"downloads":{"raw":{"url":%q,"size":%d,"sha1":%q}}},"alias":{"type":"link","target":"bin/%s"},"copy":{"type":"link","target":"bin"}}}`, exe, url, len(data), hash, exe)
	digest := fmt.Sprintf("%x", sha1.Sum([]byte(files)))
	manifest := metadataBase + "/v1/packages/" + digest + "/manifest.json"
	index := fmt.Sprintf(`{%q:{"java-runtime-delta":[{"availability":{"progress":100},"version":{"name":"21.0.13.1-1"},"manifest":{"sha1":%q,"size":%d,"url":%q}}]}}`, system, digest, len(files), manifest)
	return runtimeTransport{runtimeCatalog: index, manifest: files, url: data}, manifest, url
}

func TestProvisionRuntime(t *testing.T) {
	for _, tc := range []struct{ goos, system, exe string }{
		{"linux", "linux", "java"}, {"windows", "windows-x64", "java.exe"},
	} {
		t.Run(tc.goos, func(t *testing.T) {
			files, manifest, url := runtimeFixture(tc.system, tc.exe)
			dir := t.TempDir()
			install := func() (string, error) {
				return provisionRuntime(t.Context(), dir, []byte(runtimeRequirements), tc.goos, "amd64", files)
			}
			exe, err := install()
			if err != nil {
				t.Fatal(err)
			}
			base := filepath.Dir(filepath.Dir(exe))
			for _, name := range []string{exe, filepath.Join(base, "alias"), filepath.Join(base, "copy", tc.exe)} {
				info, err := os.Lstat(name)
				if err != nil || !info.Mode().IsRegular() {
					t.Fatalf("missing regular file: %s", name)
				}
				data, err := os.ReadFile(name)
				if err != nil || string(data) != files[url] {
					t.Fatalf("wrong content: %s", name)
				}
			}
			delete(files, url)
			delete(files, manifest)
			if again, err := install(); err != nil || again != exe {
				t.Fatalf("verified reuse failed: %v", err)
			}
			if err := os.WriteFile(exe, []byte("altered"), 0600); err != nil {
				t.Fatal(err)
			}
			if _, err := install(); err == nil {
				t.Fatal("used altered executable")
			}
			if err := os.WriteFile(exe, []byte("fixture"), 0600); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(base, "extra.dll"), []byte("extra"), 0600); err != nil {
				t.Fatal(err)
			}
			if _, err := install(); err == nil {
				t.Fatal("used unexpected extra file")
			}
		})
	}
}

func TestRuntimeRejectsIncompletePackages(t *testing.T) {
	for _, tc := range []string{"platform", "major", "availability", "metadata", "hash", "oversize"} {
		t.Run(tc, func(t *testing.T) {
			files, manifest, url := runtimeFixture("linux", "java")
			switch tc {
			case "platform":
				files[runtimeCatalog] = strings.Replace(files[runtimeCatalog], "linux", "windows-x64", 1)
			case "major":
				files[runtimeCatalog] = strings.Replace(files[runtimeCatalog], "21.", "17.", 1)
			case "availability":
				files[runtimeCatalog] = strings.Replace(files[runtimeCatalog], "100", "50", 1)
			case "metadata":
				files[manifest] += " "
			case "hash":
				files[url] = "altered"
			case "oversize":
				files[url] += "x"
			}
			dir := t.TempDir()
			if _, err := provisionRuntime(t.Context(), dir, []byte(runtimeRequirements), "linux", "amd64", files); err == nil {
				t.Fatal("accepted invalid package")
			}
			entries, err := os.ReadDir(dir)
			if err != nil {
				t.Fatal(err)
			}
			for _, entry := range entries {
				if filepath.Ext(entry.Name()) != ".json" {
					t.Fatalf("partial runtime left behind: %s", entry.Name())
				}
			}
		})
	}
}

func TestRuntimePlanRejectsUnsafeFiles(t *testing.T) {
	files, manifest, _ := runtimeFixture("linux", "java")
	for _, swap := range [][2]string{
		{"piston-data.mojang.com", "example.invalid"},
		{"\"size\":7", "\"size\":999999999"},
		{"\"alias\"", "\"../outside\""},
		{"\"alias\"", "\"CON\""},
		{"\"alias\"", "\"BIN\""},
		{"\"target\":\"bin/java\"", "\"target\":\"../../outside\""},
		{"\"target\":\"bin/java\"", "\"target\":\"/bin/java\""},
		{"\"target\":\"bin/java\"", "\"target\":\"alias\""},
	} {
		bad := strings.Replace(files[manifest], swap[0], swap[1], 1)
		if _, err := runtimePlan([]byte(bad), "bin/java"); err == nil {
			t.Errorf("accepted %v", swap)
		}
	}
}

func TestRuntimeRejectsReplacedDirectory(t *testing.T) {
	files, _, _ := runtimeFixture("linux", "java")
	dir := t.TempDir()
	install := func() (string, error) {
		return provisionRuntime(t.Context(), dir, []byte(runtimeRequirements), "linux", "amd64", files)
	}
	exe, err := install()
	if err != nil {
		t.Fatal(err)
	}
	outside := filepath.Join(t.TempDir(), "bin")
	if err := os.Rename(filepath.Dir(exe), outside); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, filepath.Dir(exe)); err != nil {
		t.Skip(err)
	}
	if _, err := install(); err == nil {
		t.Fatal("accepted runtime containing a directory symlink")
	}
}

func TestRepairRuntime(t *testing.T) {
	files, _, url := runtimeFixture("linux", "java")
	dir := t.TempDir()
	run := func() (string, error) {
		return provisionRuntime(t.Context(), dir, []byte(runtimeRequirements), "linux", "amd64", files)
	}
	exe, e := run()
	if e != nil {
		t.Fatal(e)
	}
	if e = os.WriteFile(exe, []byte("changed"), 0700); e != nil {
		t.Fatal(e)
	}
	files[url] = "invalid"
	if _, e = run(); e == nil {
		t.Fatal("trusted broken download")
	}
	if b, _ := os.ReadFile(exe); string(b) != "changed" {
		t.Fatal("damaged tree removed before replacement ready")
	}
	files[url] = "fixture"
	if got, e := run(); e != nil || got != exe {
		t.Fatal(e)
	}
	if b, _ := os.ReadFile(exe); string(b) != "fixture" {
		t.Fatal("repair failed")
	}
	if e = os.Remove(exe); e != nil {
		t.Fatal(e)
	}
	if _, e = run(); e != nil {
		t.Fatal(e)
	}
}

func TestRuntimeResumesVerifiedFile(t *testing.T) {
	files, _, url := runtimeFixture("linux", "java")
	dir := t.TempDir()
	data := files[url]
	delete(files, url)
	cached := filepath.Join(dir, fmt.Sprintf(".runtime-%x", sha1.Sum([]byte(data))))
	if e := os.WriteFile(cached, []byte("altered"), 0600); e != nil {
		t.Fatal(e)
	}
	run := func() (string, error) {
		return provisionRuntime(t.Context(), dir, []byte(runtimeRequirements), "linux", "amd64", files)
	}
	if _, e := run(); e == nil {
		t.Fatal("accepted corrupt retry file")
	}
	if e := os.WriteFile(cached, []byte(data), 0600); e != nil {
		t.Fatal(e)
	}
	if _, e := run(); e != nil {
		t.Fatal(e)
	}
	if _, e := os.Stat(cached); !os.IsNotExist(e) {
		t.Fatal("retry data not released")
	}
}
