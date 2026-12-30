package packhub

import (
	"archive/zip"
	"bytes"
	"crypto/md5"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
)

type technicFixture map[string][]byte

func (f technicFixture) RoundTrip(r *http.Request) (*http.Response, error) {
	raw, ok := f[r.URL.String()]
	if !ok || r.Method != "GET" || r.Header.Get("x-api-key") != "" {
		return nil, fmt.Errorf("unexpected request")
	}
	return &http.Response{StatusCode: 200, Body: io.NopCloser(bytes.NewReader(raw)), Header: http.Header{}}, nil
}

func technicZip(t *testing.T, entries ...string) []byte {
	t.Helper()
	var b bytes.Buffer
	z := zip.NewWriter(&b)
	for i := 0; i < len(entries); i += 2 {
		f, e := z.Create(entries[i])
		if e != nil {
			t.Fatal(e)
		}
		if _, e = io.WriteString(f, entries[i+1]); e != nil {
			t.Fatal(e)
		}
	}
	if e := z.Close(); e != nil {
		t.Fatal(e)
	}
	return b.Bytes()
}

func TestTechnicSolder(t *testing.T) {
	// Reproduce the API's stale Minecraft field and a recommended build
	// preceding an experimental build in the Solder list.
	const detail = "https://api.technicpack.net/modpack/demo?build=999"
	const build = "https://solder.technicpack.net/api/modpack/demo"
	const mirror = "https://mirror-mods.technicpack.net/mods/test/archive.zip"
	jar := technicZip(t, "version.json", `{"inheritsFrom":"1.7.10","libraries":[{"name":"net.minecraftforge:forge:1.7.10-10.13.4.1492-1.7.10"}],"mainClass":"ignored"}`)
	data := technicZip(t, "bin/modpack.jar", string(jar), "mods/example.jar", "mod", "config/a.cfg", "cfg", "run.cmd", "ignored")
	f := technicFixture{
		"https://solder.technicpack.net/api/modpack":                   []byte(`{"modpacks":{"demo":"Demo","vanilla":"Vanilla"}}`),
		"https://api.technicpack.net/search?build=999&q=demo+%26+more": []byte(`{"modpacks":[{"slug":"demo","name":"Demo"},{"slug":"../bad","name":"bad"}]}`),
		detail: []byte(`{"name":"demo","displayName":"Demo","user":"Test","url":null,"solder":"https://solder.technicpack.net/api/","minecraft":"1.4.7"}`),
		build:  []byte(`{"name":"demo","recommended":"1.1","builds":["1.0","1.1","1.2-rc1","../invalid"]}`),
		mirror: data,
	}
	f[build+"/1.1"], _ = json.Marshal(solderBuild{Minecraft: "1.7.10", Mods: []solderMod{{URL: mirror, MD5: fmt.Sprintf("%x", md5.Sum(data)), Filesize: int64(len(data))}}})
	p := Technic(Client{HTTP: &http.Client{Transport: f}, Key: "secret"})
	for _, query := range []string{"", "demo & more", "@demo", "#demo", "http://api.technicpack.net/modpack/demo", "https://www.technicpack.net/modpack/demo.33"} {
		packs, e := p.Search(t.Context(), query)
		if e != nil || len(packs) != 1 || packs[0].ID != "demo" {
			t.Fatal(query, packs, e)
		}
	}
	versions, e := p.Versions(t.Context(), "demo")
	if e != nil || len(versions) != 3 || versions[0].ID != "1.1" || versions[1].ID != "1.2-rc1" {
		t.Fatal(versions, e)
	}
	result, e := p.Resolve(t.Context(), "demo", "1.1")
	if e != nil || result.Game != "1.7.10" || result.Loader != "forge" || result.LoaderVersion != "10.13.4.1492" || len(result.Files) != 2 || len(result.Warnings) != 2 {
		t.Fatal(result, e)
	}
	if result.Files[0].Path != "mods/example.jar" || string(result.Files[0].Data) != "mod" || result.Files[1].Path != "config/a.cfg" {
		t.Fatal("unexpected files")
	}
	if _, e = p.Resolve(t.Context(), "demo", "1.5"); e == nil {
		t.Fatal("selected an unknown build")
	}
	f[mirror][10] ^= 1
	if _, e = p.Resolve(t.Context(), "demo", "1.1"); e == nil || !strings.Contains(e.Error(), "checksum") {
		t.Fatal("accepted a changed ZIP", e)
	}
	f[detail] = []byte(`{"name":"demo","displayName":"Demo","solder":"https://external.example/api/"}`)
	if _, e = p.Versions(t.Context(), "demo"); e != errTechnicSource {
		t.Fatal("accepted custom Solder host", e)
	}
}

func TestTechnicVintageFix(t *testing.T) {
	const config = "config/vintagefix.properties"
	const defaults = "mixin.textures=false\nmixin.dynamic_resources=false\n"
	const jar = "mods/vintagefix-0.5.6.jar"
	const mirror = "https://mirror-mods.technicpack.net/mods/test/archive.zip"
	for _, tc := range []struct {
		slug, version, mod, supplied string
		match                        bool
	}{
		{"tekkit-2", "1.2.6", jar, "", true},
		{"hexxit-ii", "1.6.1", jar, "", true},
		{"tekkit-2", "1.2.6", jar, "mixin.textures=true\n", false},
		{"tekkit-2", "1.2.7", jar, "", false},
		{"other", "1.2.6", jar, "", false},
		{"hexxit-ii", "1.6.1", "mods/vintagefix-0.5.7.jar", "", false},
	} {
		t.Run(tc.slug+"-"+tc.version, func(t *testing.T) {
			files := []string{"bin/version.json", `{"libraries":[{"name":"net.minecraftforge:forge:1.12.2-14.23.5.2860"}]}`, tc.mod, "mod"}
			if tc.supplied != "" {
				files = append(files, config, tc.supplied)
			}
			data := technicZip(t, files...)
			base := solderPath(tc.slug)
			f := technicFixture{
				"https://api.technicpack.net/modpack/" + tc.slug + "?build=999": fmt.Appendf(nil, `{"name":%q,"displayName":"Test","solder":"https://solder.technicpack.net/api/"}`, tc.slug),
				base:   fmt.Appendf(nil, `{"name":%q,"builds":[%q]}`, tc.slug, tc.version),
				mirror: data,
			}
			f[base+"/"+tc.version], _ = json.Marshal(solderBuild{Minecraft: "1.12.2", Mods: []solderMod{{URL: mirror, MD5: fmt.Sprintf("%x", md5.Sum(data)), Filesize: int64(len(data))}}})
			client := Client{HTTP: &http.Client{Transport: f}}
			host := Host{Instances: t.TempDir(), Check: func() error { return nil }}
			q := Request{Op: "review", Source: "technic", Project: tc.slug, Version: tc.version, Target: "Test", Confirm: true}
			result, err := client.Do(t.Context(), q, host)
			if err != nil {
				t.Fatal(err)
			}
			review := result.(map[string]any)["review"].(Review)
			apply := tc.match && runtime.GOOS == "linux"
			want := tc.supplied
			if apply {
				want = defaults
			}
			if strings.Contains(strings.Join(review.Warnings, " "), "VintageFix") != apply || slices.Contains(review.Paths, config) != (want != "") {
				t.Fatal(review)
			}
			q.Op, q.Token = "install", review.Token
			result, err = client.Do(t.Context(), q, host)
			if err != nil {
				t.Fatal(err)
			}
			file := filepath.Join(host.Instances, result.(map[string]string)["instance"], "minecraft", config)
			if want != "" {
				if got := installContents(t, file); got != want {
					t.Fatalf("unexpected VintageFix settings %q", got)
				}
			} else if _, err := os.Stat(file); !os.IsNotExist(err) {
				t.Fatal("unexpected VintageFix settings", err)
			}
		})
	}
}

func TestTechnicExtraction(t *testing.T) {
	s := technicState{large: true, seen: map[string]bool{}}
	b := technicZip(t, "mods/demo.jar", "demo")
	mod := solderMod{URL: "https://mirror-mods.technicpack.net/mods/demo.zip", Filesize: int64(len(b)), MD5: fmt.Sprintf("%x", md5.Sum(b))}
	if e := s.addArchive(b, mod); e != nil {
		t.Fatal(e)
	}
	f := s.plan.Files[0]
	if f.Data != nil || f.TechnicEntry != "mods/demo.jar" || f.Hash != mod.MD5 || f.Size != mod.Filesize {
		t.Fatal(f)
	}
	raw, e := technicEntry(b, f.TechnicEntry)
	if e != nil || string(raw) != "demo" {
		t.Fatal(raw, e)
	}
	for _, path := range []string{"mods/../instance.cfg", "mods/DEMO.jar", "/mods/bad.jar", "mods/x:stream"} {
		if s.addArchive(technicZip(t, path, "bad"), mod) == nil {
			t.Fatal("accepted unsafe or duplicate file", path)
		}
	}
	if _, e = technicEntry(technicZip(t, "mods/a.jar", "a", "mods/a.jar", "b"), "mods/a.jar"); e == nil {
		t.Fatal("accepted ambiguous entry")
	}
}

func TestTechnicLoaderEvidence(t *testing.T) {
	for _, c := range []struct{ raw, loader, version string }{
		{`{"libraries":[{"name":"net.minecraftforge:minecraftforge:9.11.1.965"}]}`, "forge", "9.11.1.965"},
		{`{"libraries":[{"name":"net.fabricmc:fabric-loader:0.16.0"}]}`, "fabric", "0.16.0"},
		{`{"libraries":[{"name":"org.quiltmc:quilt-loader:0.28.0"}]}`, "quilt", "0.28.0"},
		{`{"libraries":[{"name":"net.neoforged.fancymodloader:loader:4.0"}],"arguments":{"game":["--fml.neoForgeVersion","21.1.1"]}}`, "neoforge", "21.1.1"},
	} {
		loader, version, e := technicLoader([]byte(c.raw), false, "1.6.4")
		if e != nil || loader != c.loader || version != c.version {
			t.Fatal(loader, version, e)
		}
	}
	for _, bad := range []string{
		`{"mainClass":"dangerous"}`,
		`{"inheritsFrom":"1.12.2","libraries":[{"name":"net.fabricmc:fabric-loader:0.15.3"}]}`,
		`{"libraries":[{"name":"net.fabricmc:fabric-loader:0.15.3"},{"name":"org.quiltmc:quilt-loader:0.27"}]}`,
	} {
		if _, _, e := technicLoader([]byte(bad), false, "1.6.4"); e == nil {
			t.Fatal("ambiguous loader", bad)
		}
	}
}

func TestTechnicLive(t *testing.T) {
	id := os.Getenv("HARBOR_TECHNIC_LIVE")
	if id == "" {
		t.Skip("Opt-in live Technic download")
	}
	p := Technic(Client{})
	packs, e := p.Search(t.Context(), id)
	if e != nil {
		t.Fatal(e)
	}
	t.Log(len(packs), "catalogue results")
	versions, e := p.Versions(t.Context(), id)
	if e != nil {
		t.Fatal(e)
	}
	t.Log(versions[0], len(versions), "versions")
	plan, e := p.Resolve(t.Context(), id, versions[0].ID)
	if e != nil {
		t.Fatal(e)
	}
	t.Log(plan.Name, plan.Game, plan.Loader, plan.LoaderVersion, len(plan.Files), "files", plan.Warnings)
}
