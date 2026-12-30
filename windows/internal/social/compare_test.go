package social

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/hex"
	"encoding/json"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"gameharbor.local/pack-helper/packcheck"
)

func comparisonHome(t *testing.T) string {
	t.Helper()
	tmp := t.TempDir()
	t.Setenv("HOME", tmp)
	t.Setenv("XDG_DATA_HOME", tmp)
	t.Setenv("APPDATA", tmp)
	dir := filepath.Join(tmp, "PrismLauncher", "instances")
	if e := os.MkdirAll(dir, 0700); e != nil {
		t.Fatal(e)
	}
	return dir
}
func compareWrite(t *testing.T, name string, b []byte) {
	t.Helper()
	if e := os.MkdirAll(filepath.Dir(name), 0700); e != nil {
		t.Fatal(e)
	}
	if e := os.WriteFile(name, b, 0600); e != nil {
		t.Fatal(e)
	}
}
func comparisonJob(t *testing.T, p *packcheck.ReviewInfo, game, code string) (*Client, *Screen) {
	t.Helper()
	session := PackSession("run", game, code)
	if !sessionPin.MatchString(session) {
		t.Fatal("invalid test code")
	}
	i := Invite{ID: "qa", Accepted: true, To: "guest", Recipient: "local", Room: Room{Game: "Minecraft", Session: session, Address: "192.168.1.15:25565", Version: game, Loader: "vanilla"}}
	c := &Client{pack: &localPack{invite: i, info: p, status: PackProgress{ID: i.ID, State: "review", receipt: p.Digest, Loader: p.Loader, LoaderVersion: p.LoaderVersion}}}
	return c, &Screen{View: View{Me: Person{Name: "guest"}, Invites: []Invite{i}}}
}
func singleComparisonID(t *testing.T) string {
	t.Helper()
	out, e := ComparePrism("")
	if e != nil || len(out.Profiles) != 1 {
		t.Fatal(out, e)
	}
	return out.Profiles[0].ID
}

func TestComparePrismLive(t *testing.T) {
	if os.Getenv("GH_COMPARE_LIVE") != "1" {
		t.Skip("Opt-in real pack checks. Downloads only, no game launch.")
	}
	dir := comparisonHome(t)
	client := &http.Client{Timeout: time.Minute}
	prefix, _ := hex.DecodeString("d239f59b18c2a5957dd09a0988dc9aba5326")
	info, err := packcheck.Review(client, "1KVo5zza", "TB8JallB", "26.3", prefix)
	if err != nil {
		t.Fatal(err)
	}
	name, err := installClientPack(t.Context(), client, dir, "26.3", info, nil)
	if err != nil {
		t.Fatal(err)
	}
	c, s := comparisonJob(t, info, "26.3", "GH1.1KVo5zza.TB8JallB.26.3."+info.LoaderVersion+"."+info.Digest)
	q := Request{Name: singleComparisonID(t), ID: "qa"}
	out, e := c.CompareInvite(q, s)
	if e != nil || out.State != "match" || out.Checked != 50 {
		t.Fatal(e, out.State, out.Checked, out.Issues)
	}
	t.Log("Real published Fabulously Optimized profile matched", out.Checked, "files")
	for _, entry := range info.Files {
		if !strings.HasSuffix(entry.Path, ".jar") || entry.Env["client"] == "optional" {
			continue
		}
		file := filepath.Join(dir, name, "minecraft", entry.Path)
		b, err := os.ReadFile(file)
		if err != nil {
			t.Fatal(err)
		}
		b[0] ^= 1
		compareWrite(t, file, b)
		out, e = c.CompareInvite(q, s)
		if e != nil || out.State != "mismatch" || !out.Selected.VerifiedRelease {
			t.Fatal("changed JAR with intact receipt missed", e, out.State)
		}
		t.Log("Same-size single-byte mod edit detected with original receipt intact")
		return
	}
	t.Fatal("No active published JAR")
}

func TestCompareFilesAndInvite(t *testing.T) {
	dir := comparisonHome(t)
	p := installFixture(t, "")
	p.Files[0].Env = map[string]string{"server": "unsupported"}
	fixture829(t, dir, "My profile", "26.3", "net.fabricmc.fabric-loader", "0.20.1", p.Digest)
	mods := filepath.Join(dir, "My profile", ".minecraft", "mods")
	for _, n := range []string{"demo.jar", "quiet.jar.disabled"} {
		compareWrite(t, filepath.Join(mods, n), []byte("demo"))
	}
	c, s := comparisonJob(t, p, "26.3", "GH1.1KVo5zza.TB8JallB.26.3.0.20.1."+p.Digest)
	q := Request{Name: singleComparisonID(t), ID: "qa"}
	run := func(want string) ModComparison {
		t.Helper()
		out, e := c.CompareInvite(q, s)
		if e != nil || out.State != want {
			t.Fatal(out, e)
		}
		return out
	}
	compareWrite(t, filepath.Join(mods, ".index", "metadata.toml"), []byte("demo"))
	good := run("match")
	if runtime.GOOS != "windows" {
		index := filepath.Join(mods, ".index")
		if e := os.Rename(index, filepath.Join(dir, "meta")); e != nil {
			t.Fatal(e)
		}
		if e := os.Symlink(filepath.Join(dir, "meta"), index); e != nil {
			t.Fatal(e)
		}
		run("unknown")
		if e := os.Remove(index); e != nil {
			t.Fatal(e)
		}
		run("match")
	}
	if good.Checked != 2 || !good.Selected.VerifiedRelease || good.Files[2].Status != "optional" || good.Files[0].Side != "client-only" {
		t.Fatal(good)
	}
	raw, _ := json.Marshal(good)
	if bytes.Contains(raw, []byte(dir)) || bytes.Contains(raw, []byte(p.Digest)) {
		t.Fatal("leaked private path or digest")
	}
	compareWrite(t, filepath.Join(mods, "x.jar"), []byte("other"))
	run("unknown")
	compareWrite(t, filepath.Join(mods, "demo.jar"), []byte("edom"))
	if run("mismatch").Files[0].Status != "changed" {
		t.Fatal("edit not identified")
	}
	if e := os.Remove(filepath.Join(mods, "demo.jar")); e != nil {
		t.Fatal(e)
	}
	if run("mismatch").Files[0].Status != "missing" {
		t.Fatal("missing not identified")
	}
	fixture829(t, dir, "My profile", "1.20.1", "net.minecraftforge", "47.2.17", strings.Repeat("d", 128))
	if len(run("mismatch").Issues) < 3 {
		t.Fatal("missing loader, game or receipt reason")
	}
	c.pack = nil
	if out := run("mismatch"); out.Required.Loader != "" {
		t.Fatal("guessed a loader without review")
	}
	s.Invites[0].Room.Session = "old"
	s.Invites[0].Room.Loader = ""
	s.Invites[0].Room.Version = "1.20.1"
	run("unknown")
	s.Invites[0].Accepted = false
	if _, e := c.CompareInvite(q, s); e == nil {
		t.Fatal("accepted stale invitation")
	}
	if _, e := ComparePrism("../private"); e == nil {
		t.Fatal("accepted path as profile key")
	}
}

func compareArchiveFixture(t *testing.T, files []packcheck.Entry) []byte {
	t.Helper()
	var buf bytes.Buffer
	w := zip.NewWriter(&buf)
	f, e := w.Create("modrinth.index.json")
	if e != nil {
		t.Fatal(e)
	}
	if e = json.NewEncoder(f).Encode(map[string]any{"game": "minecraft", "formatVersion": 1, "name": "Local", "versionId": "1", "files": files, "dependencies": map[string]string{"minecraft": "26.3", "fabric-loader": "0.20.1"}}); e != nil {
		t.Fatal(e)
	}
	if e = w.Close(); e != nil {
		t.Fatal(e)
	}
	return buf.Bytes()
}
func TestCompareIndexBoundaries(t *testing.T) {
	dir := comparisonHome(t)
	p := installFixture(t, "")
	p.Files[1].Env = map[string]string{"client": "unsupported"}
	fixture829(t, dir, "Local", "26.3", "net.fabricmc.fabric-loader", "0.20.1", "")
	file := filepath.Join(dir, "Local", "minecraft", "mods", "demo.jar")
	compareWrite(t, file, []byte("demo"))
	id := singleComparisonID(t)
	data := compareArchiveFixture(t, p.Files)
	out, e := CompareArchive(id, data)
	if e != nil || out.State != "match" || out.Checked != 1 || len(out.Files) != 2 || out.Selected.VerifiedRelease || !strings.Contains(out.Note, "publisher") {
		t.Fatal(out, e)
	}
	for _, bad := range []string{"../secrets.jar", "mods/../../secret.jar", "mods/c:stream.jar", "mods/c\\file.jar", "mods/a.json", "mods/folder/a.jar", "config/password.jar"} {
		p.Files[2].Path = bad // unsafe optional paths must also fail
		if _, e := CompareArchive(id, compareArchiveFixture(t, p.Files)); e == nil {
			t.Fatal(bad)
		}
	}
	if _, e := CompareArchive(id, make([]byte, 4<<20+1)); e == nil {
		t.Fatal("oversized archive")
	}
	if e := os.Remove(file); e != nil {
		t.Fatal(e)
	}
	if e := os.Symlink(filepath.Join(dir, "outside.jar"), file); e == nil {
		out, e = CompareArchive(id, data)
		if e != nil || out.State != "unknown" {
			t.Fatal("link", out, e)
		}
	}
}

func TestCompareDiscovery(t *testing.T) {
	dir := comparisonHome(t)
	empty, e := ComparePrism("")
	if e != nil || len(empty.Profiles) != 0 || empty.Note == "" {
		t.Fatal(empty, e)
	}
	cfg := filepath.Join(filepath.Dir(dir), "prismlauncher.cfg")
	compareWrite(t, cfg, []byte("InstanceDir=custom"))
	fixture829(t, filepath.Join(filepath.Dir(dir), "custom"), "game", "26.3", "", "", "")
	id := singleComparisonID(t)
	if singleComparisonID(t) != id {
		t.Fatal("unstable key")
	}
	if runtime.GOOS == "linux" {
		flat := filepath.Join(os.Getenv("HOME"), ".var/app/org.prismlauncher.PrismLauncher/data/PrismLauncher/instances")
		fixture829(t, flat, "game", "26.3", "", "", "")
		got, e := ComparePrism("")
		if e != nil || len(got.Profiles) != 2 || got.Profiles[0].ID == got.Profiles[1].ID {
			t.Fatal(got, e)
		}
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	p := installFixture(t, "")
	if state, _ := compareOne(ctx, nil, &p.Files[0]); state != "unknown" {
		t.Fatal("cancelled checks cannot match")
	}
}

func TestCompareLocalMagicLive(t *testing.T) {
	if os.Getenv("GH_COMPARE_LIVE") != "1" {
		t.Skip("Opt-in raw archive check")
	}
	var raw []byte
	prefix, _ := hex.DecodeString("ea44acff66e5d113c014ab02f0dcdb9154fa")
	capture := packTestSource(func(req *http.Request) *http.Response {
		res, e := http.DefaultTransport.RoundTrip(req)
		if e != nil {
			t.Error("download failed", e)
			return nil
		}
		if req.URL.Host == "cdn.modrinth.com" {
			raw, e = io.ReadAll(io.LimitReader(res.Body, 4<<20))
			res.Body.Close()
			if e != nil {
				t.Error("archive unreadable", e)
			}
			res.Body = io.NopCloser(bytes.NewReader(raw))
		}
		return res
	})
	p, e := packcheck.Review(&http.Client{Transport: capture, Timeout: time.Minute}, "DrK7FwQ7", "rQYtNAVI", "1.20.1", prefix)
	if e != nil {
		t.Fatal(e)
	}
	target, e := comparisonIndex(raw)
	if e != nil || target.notice == "" || !strings.Contains(target.notice, "CTOV") || len(target.files) != len(p.Files) {
		t.Fatal(e, target.notice, len(target.files), len(p.Files))
	}
	if files, _ := packcheck.LocalMagicFiles(append(raw, 0)); files != nil {
		t.Fatal("modified archive received pinned exception")
	}
	t.Log("Local and invited Magic and rituals check the same files", len(p.Files))
}

func TestPrismAdditionalLibraries(t *testing.T) {
	dir := comparisonHome(t)
	base := filepath.Dir(dir)
	compareWrite(t, filepath.Join(base, "prismlauncher.cfg"), []byte(`AdditionalInstanceDirs="[\"extra\",\"extra\",\"missing\"]"`))
	fixture829(t, dir, "game", "26.3", "", "", "")
	fixture829(t, filepath.Join(base, "extra"), "game", "26.3", "", "", "")
	dirs := PrismLibraries(base)
	if len(dirs) != 3 || dirs[0] != dir || dirs[1] != filepath.Join(base, "extra") {
		t.Fatal(dirs)
	}
	result, err := ComparePrism("")
	if err != nil || len(result.Profiles) != 2 || result.Profiles[0].ID == result.Profiles[1].ID {
		t.Fatal(result, err)
	}
	if !strings.Contains(result.Profiles[0].Pack+result.Profiles[1].Pack, "shadowed") {
		t.Fatal(result.Profiles)
	}
}
