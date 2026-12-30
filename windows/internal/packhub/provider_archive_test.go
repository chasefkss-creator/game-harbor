package packhub

import (
	"archive/zip"
	"bytes"
	"context"
	"crypto/sha1"
	"crypto/sha512"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func clientArchiveFixture(t *testing.T, files map[string]string) []byte {
	t.Helper()
	var buf bytes.Buffer
	out := zip.NewWriter(&buf)
	for name, content := range files {
		f, err := out.Create(name)
		if err != nil {
			t.Fatal(err)
		}
		if _, err = io.WriteString(f, content); err != nil {
			t.Fatal(err)
		}
	}
	if err := out.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

type packHTTPFixture struct {
	t         *testing.T
	responses map[string]string
}

func (f packHTTPFixture) RoundTrip(req *http.Request) (*http.Response, error) {
	key := req.Header.Get("x-api-key")
	if req.Method != "GET" || req.URL.Scheme != "https" || req.URL.Host == "api.curseforge.com" && key != "testkey" || req.URL.Host != "api.curseforge.com" && key != "" {
		f.t.Errorf("Bad request or credentials to %s", req.URL.Host)
	}
	value, ok := f.responses[req.URL.Host+req.URL.Path]
	if !ok {
		f.t.Errorf("Unexpected request to %s", req.URL)
	}
	return &http.Response{Request: req, StatusCode: 200, Body: io.NopCloser(strings.NewReader(value))}, nil
}
func clientFixture(t *testing.T, rows map[string]string) Client {
	return Client{HTTP: &http.Client{Transport: packHTTPFixture{t, rows}}, Key: "testkey", Downloads: t.TempDir()}
}
func localFixture(t *testing.T, p Provider) (string, string) {
	t.Helper()
	rows, err := p.Search(t.Context(), "")
	if err != nil || len(rows) != 1 || !localArchiveID.MatchString(rows[0].ID) {
		t.Fatal(rows, err)
	}
	versions, err := p.Versions(t.Context(), rows[0].ID)
	if err != nil || len(versions) != 1 {
		t.Fatal(versions, err)
	}
	return rows[0].ID, versions[0].ID
}

func TestLocalPrismArchive(t *testing.T) {
	c := clientFixture(t, nil)
	files := map[string]string{
		"My World/mmc-pack.json":                       "{\"formatVersion\":1,\"components\":[{\"uid\":\"net.minecraft\",\"version\":\"1.21.1\"},{\"uid\":\"org.quiltmc.quilt-loader\",\"version\":\"0.23\"}]}",
		"My World/instance.cfg":                        "[General]\nJavaPath=private\nPreLaunchCommand=secret\n",
		"My World/.minecraft/mods/Example.jar":         "binary",
		"My World/.minecraft/resourcepacks/Art.zip":    "art",
		"My World/.minecraft/options.txt":              "gfx",
		"My World/.minecraft/config/accounts.json":     "secret",
		"My World/.minecraft/scripts/test.js":          "secret",
		"My World/.minecraft/saves/Favorite/level.dat": "private",
	}
	raw := clientArchiveFixture(t, files)
	filename := filepath.Join(c.Downloads, "My World.zip")
	if err := os.WriteFile(filename, raw, 0600); err != nil {
		t.Fatal(err)
	}
	_ = os.Symlink(filename, filepath.Join(c.Downloads, "link.zip"))
	p := Local(c)
	id, version := localFixture(t, p)
	if _, err := p.Resolve(t.Context(), filename, version); err == nil {
		t.Fatal("accepted a path")
	}
	plan, err := p.Resolve(t.Context(), id, version)
	if err != nil || plan.Loader != "quilt" || plan.Game != "1.21.1" || len(plan.Files) != 3 {
		t.Fatal(plan, err)
	}
	for _, f := range plan.Files {
		if string(f.Data) == "private" || string(f.Data) == "secret" {
			t.Fatal(f.Path)
		}
	}
	st, _ := os.Stat(filename)
	raw[0] ^= 1
	if err := os.WriteFile(filename, raw, 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes(filename, st.ModTime(), st.ModTime()); err != nil {
		t.Fatal(err)
	}
	if _, err := p.Resolve(t.Context(), id, version); err == nil {
		t.Fatal("accepted replaced archive")
	}
}

func TestClientArchivePaths(t *testing.T) {
	for _, name := range []string{"../secret", "overrides/a/../../evil", "/tmp/a", "C:/test", "overrides\\config\\game", "manifest.json", "OVERRIDES/CONFIG/ONE.TXT"} {
		raw := clientArchiveFixture(t, map[string]string{"modrinth.index.json": "{}", "overrides/config/one.txt": "one", name: "bad"})
		if _, err := openClientArchive(raw); err == nil {
			t.Error("accepted", name)
		}
	}
}

func TestModrinthPackClient(t *testing.T) {
	ctx := t.Context()
	mods := "https://cdn.modrinth.com/data/Mod00001/versions/Rel00001/client.jar"
	index := fmt.Sprintf("{\"formatVersion\":1,\"game\":\"minecraft\",\"name\":\"Test\",\"dependencies\":{\"minecraft\":\"1.20.1\",\"fabric-loader\":\"0.16.0\"},\"files\":[{\"path\":\"mods/client.jar\",\"fileSize\":100,\"hashes\":{\"sha512\":\"%s\"},\"downloads\":[\"%s\"],\"env\":{\"client\":\"optional\"}},{\"path\":\"mods/server.jar\",\"env\":{\"client\":\"unsupported\"}}]}", strings.Repeat("b", 128), mods)
	files := map[string]string{"modrinth.index.json": index, "overrides/config/game.toml": "base", "client-overrides/config/game.toml": "setting", "overrides/accounts.json": "private"}
	raw := clientArchiveFixture(t, files)
	row := fmt.Sprintf("{\"id\":\"Vers0001\",\"project_id\":\"Pack0001\",\"name\":\"Release\",\"status\":\"listed\",\"game_versions\":[\"1.20.1\"],\"loaders\":[\"fabric\"],\"files\":[{\"url\":\"https://cdn.modrinth.com/data/Pack0001/versions/Vers0001/release.mrpack\",\"filename\":\"release.mrpack\",\"primary\":true,\"size\":%d,\"hashes\":{\"sha512\":\"%x\"}}]}", len(raw), sha512.Sum512(raw))
	replies := map[string]string{
		"api.modrinth.com/v2/search":                                      "{\"hits\":[{\"project_id\":\"Pack0001\",\"title\":\"Pack\",\"project_type\":\"modpack\"}]}",
		"api.modrinth.com/v2/project/Pack0001":                            "{\"id\":\"Pack0001\",\"title\":\"Pack\",\"project_type\":\"modpack\",\"status\":\"approved\"}",
		"api.modrinth.com/v2/project/Pack0001/version":                    "[" + row + "]",
		"api.modrinth.com/v2/version/Vers0001":                            row,
		"cdn.modrinth.com/data/Pack0001/versions/Vers0001/release.mrpack": string(raw),
	}
	c := clientFixture(t, replies)
	p := Modrinth(c)
	rows, err := p.Search(ctx, "&search")
	if err != nil || len(rows) != 1 || rows[0].ID != "Pack0001" {
		t.Fatal(rows, err)
	}
	versions, err := p.Versions(ctx, rows[0].ID)
	if err != nil || len(versions) != 1 || versions[0].ID != "Vers0001" {
		t.Fatal(versions, err)
	}
	plan, err := p.Resolve(ctx, "Pack0001", "Vers0001")
	if err != nil || plan.ManagedID != "Pack0001" || len(plan.Files) != 2 || !plan.Files[0].Optional || plan.Files[0].URL != mods || string(plan.Files[1].Data) != "setting" {
		t.Fatal(plan, err)
	}
	host := Host{Instances: t.TempDir(), Check: func() error { return nil }}
	q := Request{Source: "modrinth", Op: "review", Project: "Pack0001", Version: "Vers0001", Confirm: true, Target: "Invite"}
	preview, err := c.Do(ctx, q, host)
	if err != nil {
		t.Fatal(err)
	}
	q.Token = preview.(map[string]any)["review"].(Review).Token
	q.Op = "install"
	q.SkipIntro = true
	res, err := c.Do(ctx, q, host)
	if err != nil {
		t.Fatal(err)
	}
	if installContents(t, filepath.Join(host.Instances, res.(map[string]string)["instance"], "minecraft", "options.txt")) != "onboardAccessibility:false\n" {
		t.Fatal("intro preference missing")
	}
	if installContents(t, filepath.Join(host.Instances, res.(map[string]string)["instance"], "harbor.sha512")) != fmt.Sprintf("%x", sha512.Sum512(raw)) {
		t.Fatal("wrong release receipt")
	}
	if err = os.WriteFile(filepath.Join(c.Downloads, "Pack.mrpack"), raw, 0600); err != nil {
		t.Fatal(err)
	}
	id, version := localFixture(t, Local(c))
	got, err := Local(c).Resolve(ctx, id, version)
	if err != nil || len(got.Files) != 2 || got.ManagedID != "" {
		t.Fatal(got, err)
	}
	for _, bad := range []string{strings.ReplaceAll(row, "Pack0001", "pack0001"), strings.ReplaceAll(row, "cdn.modrinth.com", "bad.example"), strings.ReplaceAll(row, "Vers0001", "vers0001"), strings.ReplaceAll(row, fmt.Sprintf("%x", sha512.Sum512(raw)), strings.Repeat("0", 128))} {
		replies["api.modrinth.com/v2/version/Vers0001"] = bad
		if _, err = p.Resolve(ctx, "Pack0001", "Vers0001"); err == nil {
			t.Fatal("bad release")
		}
	}
	files["modrinth.index.json"] = strings.ReplaceAll(index, "cdn.modrinth.com", "bad.example")
	arc, err := openClientArchive(clientArchiveFixture(t, files))
	if err != nil {
		t.Fatal(err)
	}
	if _, err = arc.parse(ctx, c, false); err == nil {
		t.Fatal("accepted unknown mod host")
	}
}

func TestCursePackClient(t *testing.T) {
	ctx := context.Background()
	raw := clientArchiveFixture(t, map[string]string{
		"manifest.json":              "{\"manifestType\":\"minecraftModpack\",\"manifestVersion\":1,\"minecraft\":{\"version\":\"1.20.1\",\"modLoaders\":[{\"id\":\"forge-47.2.0\",\"primary\":true}]},\"files\":[{\"projectID\":20,\"fileID\":21004,\"required\":true},{\"projectID\":30,\"fileID\":31005,\"required\":false}]}",
		"overrides/config/game.toml": "config",
	})
	project := func(id, class int, allow bool) string {
		return fmt.Sprintf("{\"id\":%d,\"name\":\"Pack\",\"gameId\":432,\"status\":4,\"classId\":%d,\"slug\":\"pack%d\",\"isAvailable\":true,\"allowModDistribution\":%t}", id, class, id, allow)
	}
	file := func(id, project int, name string, data []byte) string {
		return fmt.Sprintf("{\"id\":%d,\"gameId\":432,\"modId\":%d,\"fileName\":\"%s\",\"fileLength\":%d,\"fileStatus\":4,\"isAvailable\":true,\"downloadUrl\":\"https://edge.forgecdn.net/files/%d/%03d/%s\",\"hashes\":[{\"algo\":1,\"value\":\"%x\"}]}", id, project, name, len(data), id/1000, id%1000, name, sha1.Sum(data))
	}
	wrap := func(s string) string { return "{\"data\":" + s + "}" }
	archive := file(11003, 10, "Pack.zip", raw)
	replies := map[string]string{
		"api.curseforge.com/v1/mods/search":         wrap("[" + project(10, 4471, true) + "]"),
		"api.curseforge.com/v1/mods/10":             wrap(project(10, 4471, true)),
		"api.curseforge.com/v1/mods/10/files":       wrap("[" + archive + "]"),
		"api.curseforge.com/v1/mods/10/files/11003": wrap(archive),
		"edge.forgecdn.net/files/11/003/Pack.zip":   string(raw),
		"api.curseforge.com/v1/mods/20":             wrap(project(20, 6, false)),
		"api.curseforge.com/v1/mods/20/files/21004": wrap(file(21004, 20, "Manual.jar", []byte("jar"))),
		"api.curseforge.com/v1/mods/30":             wrap(project(30, 12, true)),
		"api.curseforge.com/v1/mods/30/files/31005": wrap(file(31005, 30, "Resources.zip", []byte("zip"))),
	}
	c := clientFixture(t, replies)
	p := CurseForge(c)
	if rows, err := p.Search(ctx, "pack"); err != nil || len(rows) != 1 || rows[0].ID != "10" {
		t.Fatal(rows, err)
	}
	if rows, err := p.Versions(ctx, "10"); err != nil || len(rows) != 1 || rows[0].ID != "11003" {
		t.Fatal(rows, err)
	}
	plan, err := p.Resolve(ctx, "10", "11003")
	if err != nil || plan.Loader != "forge" || plan.LoaderVersion != "47.2.0" || len(plan.Files) != 3 || plan.Files[0].Manual == "" || plan.Files[0].URL != "" || !plan.Files[1].Optional || plan.Files[1].URL == "" {
		t.Fatal(plan, err)
	}
	replies["api.curseforge.com/v1/mods/10"] = wrap(project(10, 4471, false))
	if _, err = p.Resolve(ctx, "10", "11003"); err == nil {
		t.Fatal("distributed without permission")
	}
	if err = os.WriteFile(filepath.Join(c.Downloads, "Pack.zip"), raw, 0600); err != nil {
		t.Fatal(err)
	}
	if _, err = p.Resolve(ctx, "10", "11003"); err != nil {
		t.Fatal(err)
	}
	id, version := localFixture(t, Local(c))
	if _, err = Local(c).Resolve(ctx, id, version); err != nil {
		t.Fatal(err)
	}
	c.Key = ""
	if _, err = Local(c).Resolve(ctx, id, version); err != cfKeyErr {
		t.Fatal(err)
	}
}

func TestPublishedModrinthClient(t *testing.T) {
	if os.Getenv("HARBOR_PACKCHECK_LIVE") != "1" {
		t.Skip("Opt-in published metadata and pack only")
	}
	p := Modrinth(Client{})
	for _, pair := range [][2]string{{"1KVo5zza", "TB8JallB"}, {"BYN9yKrV", "piNn0bLC"}, {"kUSmramu", "6aL9CY00"}} {
		plan, err := p.Resolve(t.Context(), pair[0], pair[1])
		if err != nil || len(plan.Files) == 0 {
			t.Error(pair, err)
			continue
		}
		t.Log(pair, plan.Loader, plan.Game, len(plan.Files))
	}
}

func TestManagedPrismArchiveKeepsRootManifest(t *testing.T) {
	raw := clientArchiveFixture(t, map[string]string{
		"mmc-pack.json":              "{\"formatVersion\":1,\"components\":[{\"uid\":\"net.minecraft\",\"version\":\"1.21.1\"}]}",
		"mrpack/modrinth.index.json": "ignored",
		"minecraft/mods/a.jar":       "one",
	})
	arc, err := openClientArchive(raw)
	if err != nil {
		t.Fatal(err)
	}
	plan, err := arc.parse(t.Context(), Client{}, false)
	if err != nil || plan.Loader != "vanilla" || len(plan.Files) != 1 || plan.Files[0].Path != "mods/a.jar" {
		t.Fatal(plan, err)
	}
}

func TestClientDownloadBoundaries(t *testing.T) {
	c := clientFixture(t, nil)
	for _, p := range []Provider{CurseForge(c), Modrinth(c), Local(c)} {
		if _, err := p.Versions(t.Context(), "../../private"); err == nil {
			t.Fatal("unexpected path accepted")
		}
		if _, err := p.Resolve(t.Context(), "https://example.org", "bad"); err == nil {
			t.Fatal("unexpected URL accepted")
		}
	}
	f := cfRelease{ID: 23001, FileName: "a.jar"}
	for _, bad := range []string{
		"http://edge.forgecdn.net/files/23/1/a.jar",
		"https://mediafilez.forgecdn.net/files/23/2/a.jar",
		"https://edge.forgecdn.net/files/23/001/different.jar",
		"https://edge.forgecdn.net.bad.example/files/23/001/a.jar",
		"https://edge.forgecdn.net/files/23/001/a.jar?other=1",
	} {
		f.DownloadURL = bad
		if f.link(cfProject{AllowModDistribution: true}) != "" {
			t.Fatal("unexpected CDN", bad)
		}
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := (cursePacks{c}).resolveFiles(ctx, []cfReference{{ProjectID: 8, FileID: 9}}); err != context.Canceled {
		t.Fatal(err)
	}
}
