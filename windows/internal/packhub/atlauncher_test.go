package packhub

import (
	"archive/zip"
	"bytes"
	"context"
	"crypto/md5"
	"crypto/sha1"
	"fmt"
	"io"
	"net/http"
	"strings"
	"testing"
)

// adapterRoutes serves fixed bodies by full URL and 404s everything else.
type adapterRoutes map[string]string

func (r adapterRoutes) RoundTrip(req *http.Request) (*http.Response, error) {
	body, ok := r[req.URL.String()]
	code := http.StatusOK
	if !ok {
		code = http.StatusNotFound
	}
	return &http.Response{
		StatusCode: code, Status: fmt.Sprintf("%d %s", code, http.StatusText(code)),
		Proto: "HTTP/1.1", ProtoMajor: 1, ProtoMinor: 1,
		Header: http.Header{"Content-Type": {"application/json"}},
		Body:   io.NopCloser(strings.NewReader(body)), ContentLength: int64(len(body)), Request: req,
	}, nil
}

func (r adapterRoutes) client() Client { return Client{HTTP: &http.Client{Transport: r}} }

func adapterZip(t *testing.T, entries ...string) string {
	t.Helper()
	var buf bytes.Buffer
	w := zip.NewWriter(&buf)
	for i := 0; i < len(entries); i += 2 {
		f, err := w.Create(entries[i])
		if err != nil {
			t.Fatal(err)
		}
		if _, err := io.WriteString(f, entries[i+1]); err != nil {
			t.Fatal(err)
		}
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.String()
}

func adapterFind(t *testing.T, p Plan, path string) File {
	t.Helper()
	for _, f := range p.Files {
		if f.Path == path {
			return f
		}
	}
	t.Fatalf("plan has no %s: %+v", path, p.Files)
	return File{}
}

const (
	atlTestIndex = `[
	 {"id":1,"name":"Sky Test 2","type":"public","description":"<b>Fly</b> &amp; build","versions":[{"version":"2.0","minecraft":"1.20.1"},{"version":"1.0","minecraft":"1.7.10"}]},
	 {"id":2,"name":"Secret","type":"private","versions":[{"version":"1","minecraft":"1.20.1"}]},
	 {"id":3,"name":"Empty","type":"public","versions":[]}]`
	atlTestIndexURL = atlBase + "launcher/json/packsnew.json"
	atlTestVersion  = atlBase + "packs/SkyTest2/versions/2.0/"
	atlTestMD5      = "0123456789abcdef0123456789abcdef"
)

func TestATLauncherSearchAndVersions(t *testing.T) {
	p := ATLauncher(adapterRoutes{atlTestIndexURL: atlTestIndex}.client())
	for query, want := range map[string]int{"": 1, "test sky": 1, "secret": 0, "nothing": 0} {
		packs, err := p.Search(context.Background(), query)
		if err != nil || len(packs) != want {
			t.Fatalf("search %q: %+v %v", query, packs, err)
		}
		if want == 1 && (packs[0].ID != "SkyTest2" || packs[0].Description != "Fly & build") {
			t.Fatalf("search %q: %+v", query, packs[0])
		}
	}
	versions, err := p.Versions(context.Background(), "SkyTest2")
	if err != nil || len(versions) != 2 || versions[0] != (Version{ID: "2.0", Name: "2.0", Game: "1.20.1"}) {
		t.Fatalf("versions: %+v %v", versions, err)
	}
	if _, err := p.Versions(context.Background(), "Secret"); err == nil {
		t.Fatal("private pack was listed")
	}
}

func TestATLauncherResolve(t *testing.T) {
	configs := adapterZip(t, "config/", "", "config/a.cfg", "a", "options.txt", "", "mods/base.jar", "old")
	extra := adapterZip(t, "data/scripts/x.zs", "x", "readme.txt", "skip")
	manifest := fmt.Sprintf(`{"version":"2.0","minecraft":"1.20.1",
	 "loader":{"type":"forge","metadata":{"version":"47.2.0","rawVersion":"1.20.1-47.2.0"}},
	 "configs":{"filesize":%d,"sha1":"%x"},"messages":{"install":"<p>Hello</p>"},
	 "mods":[
	  {"name":"Base","file":"base.jar","url":"packs/SkyTest2/base mod.jar","md5":"%[3]s","download":"server","type":"mods","client":true},
	  {"name":"Direct","file":"direct.jar","url":"http://example.com/direct.jar","md5":"","download":"direct","type":"mods","optional":true,"group":"maps"},
	  {"name":"Browser","file":"browser.jar","url":"https://example.com/page","md5":"%[3]s","filesize":12,"download":"browser","type":"mods"},
	  {"name":"Server","file":"server.jar","url":"x","download":"server","type":"mods","client":false},
	  {"name":"Scripts","file":"extra.zip","url":"packs/extra.zip","md5":"%[4]x","download":"server","type":"extract","extractTo":"root","extractFolder":"%%s%%data"},
	  {"name":"Jar mod","file":"jar.zip","url":"packs/jar.zip","md5":"%[3]s","download":"server","type":"jar","optional":true}
	 ]}`, len(configs), sha1.Sum([]byte(configs)), atlTestMD5, md5.Sum([]byte(extra)))
	routes := adapterRoutes{
		atlTestIndexURL: atlTestIndex, atlTestVersion + "Configs.json": manifest,
		atlTestVersion + "Configs.zip": configs, atlBase + "packs/extra.zip": extra,
	}
	plan, err := ATLauncher(routes.client()).Resolve(context.Background(), "SkyTest2", "2.0")
	if err != nil {
		t.Fatal(err)
	}
	if plan.Name != "Sky Test 2" || plan.Game != "1.20.1" || plan.Loader != "forge" || plan.LoaderVersion != "47.2.0" || plan.ManagedID != "SkyTest2" {
		t.Fatalf("plan: %+v", plan)
	}
	if len(plan.Files) != 6 {
		t.Fatalf("files: %+v", plan.Files)
	}
	if f := adapterFind(t, plan, "config/a.cfg"); string(f.Data) != "a" || f.URL != "" || f.Hash == "" {
		t.Errorf("config: %+v", f)
	}
	if f := adapterFind(t, plan, "options.txt"); f.Data == nil {
		t.Error("empty inline file looks remote")
	}
	if f := adapterFind(t, plan, "mods/base.jar"); f.URL != atlBase+"packs/SkyTest2/base%20mod.jar" || f.Hash != atlTestMD5 || f.Data != nil {
		t.Errorf("server mod did not replace the config copy: %+v", f)
	}
	if f := adapterFind(t, plan, "mods/direct.jar"); f.URL != "https://example.com/direct.jar" || !f.Optional {
		t.Errorf("direct mod: %+v", f)
	}
	if f := adapterFind(t, plan, "mods/browser.jar"); f.URL != "" || f.Manual != "https://example.com/page" || f.Size != 12 {
		t.Errorf("browser mod: %+v", f)
	}
	if f := adapterFind(t, plan, "scripts/x.zs"); string(f.Data) != "x" {
		t.Errorf("extracted file: %+v", f)
	}
	notes := strings.Join(plan.Warnings, "\n")
	for _, want := range []string{"Jar mod", "alternatives", "Pack note: Hello", "by hand", "checksum"} {
		if !strings.Contains(notes, want) {
			t.Errorf("no %q warning in %q", want, notes)
		}
	}

	routes[atlTestVersion+"Configs.zip"] = adapterZip(t, "config/a.cfg", "changed")
	if _, err := ATLauncher(routes.client()).Resolve(context.Background(), "SkyTest2", "2.0"); err == nil {
		t.Error("changed configuration archive was accepted")
	}
	if _, err := ATLauncher(routes.client()).Resolve(context.Background(), "SkyTest2", "9.9"); err == nil {
		t.Error("unlisted version was accepted")
	}
}

func TestATLauncherLoaders(t *testing.T) {
	for _, tc := range []struct{ name, manifest, loader, version string }{
		{"vanilla", `{"minecraft":"1.20.1","noConfigs":true}`, "vanilla", ""},
		{"legacy startup warning", `{"minecraft":"1.6.4","noConfigs":true,"mods":[{"name":"Forge","type":"forge","version":"9.11.1.965"}]}`, "forge", "9.11.1.965"},
		{"legacy forge", `{"minecraft":"1.7.10","noConfigs":true,"mods":[{"name":"Forge","type":"forge","version":"1.7.10-10.13.4.1614-1.7.10"}]}`, "forge", "10.13.4.1614"},
		{"pinned fabric", `{"minecraft":"1.20.1","noConfigs":true,"loader":{"type":"fabric","metadata":{"minecraft":"1.20.1","loader":"0.15.1"}}}`, "fabric", "0.15.1"},
		{"chosen fabric", `{"minecraft":"1.20.1","noConfigs":true,"loader":{"type":"fabric","choose":true,"metadata":{"minecraft":"1.20.1"}}}`, "fabric", "0.16.0"},
		{"recommended forge", `{"minecraft":"1.20.1","noConfigs":true,"loader":{"type":"forge","metadata":{"recommended":true}}}`, "forge", "47.4.0"},
		{"required jar mod", `{"minecraft":"1.4.7","noConfigs":true,"mods":[{"name":"J","type":"jar","file":"j.zip","url":"j.zip","download":"server"}]}`, "", ""},
		{"unsafe path", `{"minecraft":"1.4.7","noConfigs":true,"mods":[{"name":"J","type":"mods","file":"../../j.jar","url":"j.jar","download":"server"}]}`, "", ""},
		{"unknown loader", `{"minecraft":"1.20.1","noConfigs":true,"loader":{"type":"paper"}}`, "", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			plan, err := ATLauncher(adapterRoutes{
				atlTestIndexURL: atlTestIndex, atlTestVersion + "Configs.json": tc.manifest,
				"https://meta.fabricmc.net/v2/versions/loader/1.20.1":                            `[{"loader":{"version":"0.17.0-beta","stable":false}},{"loader":{"version":"0.16.0","stable":true}}]`,
				"https://files.minecraftforge.net/net/minecraftforge/forge/promotions_slim.json": `{"promos":{"1.20.1-latest":"47.4.9","1.20.1-recommended":"47.4.0"}}`,
			}.client()).Resolve(context.Background(), "SkyTest2", "2.0")
			if strings.Contains(strings.Join(plan.Warnings, " "), "Vanilla Overhaul") != (tc.name == "legacy startup warning") {
				t.Fatal(plan.Warnings)
			}
			if (err != nil) != (tc.loader == "") {
				t.Fatalf("error: %v", err)
			}
			if err == nil && (plan.Loader != tc.loader || plan.LoaderVersion != tc.version) {
				t.Fatalf("got %s %s", plan.Loader, plan.LoaderVersion)
			}
		})
	}
}

func TestAdapterPathAndUnzipLimits(t *testing.T) {
	for in, want := range map[string]string{
		"./config//a.txt": "config/a.txt", `config\a.txt`: "config/a.txt", "/mods/a.jar": "mods/a.jar",
		"../a": "", "a/../../b": "", "C:/a": "", "a/..": "", "": "", ".": "", "a/b.": "", "a\x00b": "",
	} {
		got, err := adapterPath(in)
		if got != want || (err != nil) != (want == "") {
			t.Errorf("%q: %q %v", in, got, err)
		}
	}
	var files adapterFiles
	budget := int64(3)
	if _, err := adapterUnzip([]byte(adapterZip(t, "a", "1234")), "", "", false, &budget, &files); err == nil {
		t.Error("oversized archive was accepted")
	}
	budget = 100
	if _, err := adapterUnzip([]byte(adapterZip(t, "../a", "1")), "", "config", false, &budget, &files); err == nil {
		t.Error("archive traversal was accepted")
	}
	count, err := adapterUnzip([]byte(adapterZip(t, "in/a.jar", "1", "b", "2")), "in/a.jar", "mods", false, &budget, &files)
	if err != nil || count != 1 || files.list[0].Path != "mods/a.jar" {
		t.Errorf("single entry: %d %+v %v", count, files.list, err)
	}
}
