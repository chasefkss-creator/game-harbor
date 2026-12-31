package social

import (
	"crypto/sha1"
	"crypto/sha512"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"gameharbor.local/pack-helper/packcheck"
	"gameharbor/windows/internal/customsync"
)

func manualEntry(name, body string) packcheck.Entry {
	e := packcheck.Entry{Path: "mods/" + name, Size: int64(len(body)), Env: map[string]string{"client": "required"}}
	e.Hashes.SHA1, e.Hashes.SHA512 = fmt.Sprintf("%x", sha1.Sum([]byte(body))), fmt.Sprintf("%x", sha512.Sum512([]byte(body)))
	return e
}

func demoPack(t *testing.T, loader, version string) *packcheck.ReviewInfo {
	t.Helper()
	e := manualEntry("demo.jar", "demo")
	e.Downloads = []string{"https://cdn.modrinth.com/data/AAAAAAAA/versions/BBBBBBBB/demo.jar"}
	files := []packcheck.Entry{e}
	data, _, err := packcheck.CustomArchiveFor("1.21.1", loader, version, files)
	if err != nil {
		t.Fatal(err)
	}
	return &packcheck.ReviewInfo{Title: "Custom", Version: "1.21.1", Loader: loader, LoaderVersion: version, Digest: strings.Repeat("a", 128), Data: data, Files: files}
}

func demoSource(t *testing.T) packTestSource {
	return func(r *http.Request) *http.Response {
		if r.URL.Host != "cdn.modrinth.com" {
			t.Errorf("unexpected request %s", r.URL)
			return &http.Response{StatusCode: 403, Body: http.NoBody}
		}
		return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader("demo")), ContentLength: 4}
	}
}

func TestManualDownloadsResumeAndInstall(t *testing.T) {
	old := http.DefaultTransport
	http.DefaultTransport = demoSource(t)
	defer func() { http.DefaultTransport = old }()

	dir, home, downloads := comparisonHome(t), t.TempDir(), t.TempDir()
	const body = "restricted"
	info := demoPack(t, "fabric", "0.16.14")
	info.Manual = []packcheck.ManualFile{{Entry: manualEntry("demo-mod-5002.jar", body), Project: 7, File: 5002, Page: "https://www.curseforge.com/minecraft/mc-mods/demo-mod/files/5002"}}
	id := info.Manual[0].Entry.Hashes.SHA512
	i := customGuestInvite()
	p := &localPack{invite: i, info: info, cancel: func() {}, status: PackProgress{ID: i.ID, Custom: true, State: "review", Loader: "fabric", LoaderVersion: "0.16.14", receipt: info.Digest}}
	p.status.Manual = manualReady(t.Context(), home, dir, info)
	p.offerManual()
	c := Client{Home: home, downloads: downloads, pack: p}
	defer c.dropPack()
	s := Screen{View: View{Me: Person{Name: i.To}, Invites: []Invite{i}}}
	run := func(q Request) error {
		q.ID = i.ID
		return c.syncPackWithPrism(q, &s, time.Time{}, func() (string, string) { return filepath.Join(home, "fake-prism"), dir })
	}
	wait := func() {
		t.Helper()
		select {
		case <-p.done:
		case <-time.After(10 * time.Second):
			t.Fatal("work hung")
		}
	}
	supply := func(text string) {
		t.Helper()
		if err := run(Request{Op: "supplyPack", Name: id, Key: p.status.ManualKey, Text: text}); err != nil {
			t.Fatal(err)
		}
		wait()
	}

	if p.status.Approval != "" || p.status.ManualKey == "" || p.status.Manual[0].Ready {
		t.Fatal("offered an install before the file was chosen", p.status)
	}
	if err := run(Request{Op: "installPack", ManualOK: true}); err != denied {
		t.Fatal("installed without the manual file", err)
	}
	for _, bad := range []Request{{Name: id, Key: "stale"}, {Name: strings.Repeat("0", 128), Key: p.status.ManualKey}, {Name: id, Key: p.status.ManualKey, Text: "relative.jar"}, {Name: id, Key: p.status.ManualKey, UseCurse: true}} {
		bad.Op = "supplyPack"
		if run(bad) == nil {
			t.Fatal("accepted", bad)
		}
	}

	// The right name and size are not enough.
	compareWrite(t, filepath.Join(downloads, "demo-mod.jar"), []byte("RESTRICTED"))
	supply("")
	if p.status.State != "review" || p.status.Manual[0].Ready || p.status.Approval != "" || p.status.ManualNote != manualNoMatch.Error() {
		t.Fatal("accepted different bytes", p.status)
	}
	if store := openManualStore(home, false); store != nil {
		names, _ := os.ReadDir(filepath.Join(home, manualDirectory))
		store.Close()
		if len(names) != 0 {
			t.Fatal("kept an unverified file", names)
		}
	}
	elsewhere := filepath.Join(t.TempDir(), "saved (1).jar")
	compareWrite(t, elsewhere, []byte(body))
	supply(elsewhere)
	if !p.status.Manual[0].Ready || p.status.Manual[0].Publisher || p.status.Approval == "" || p.status.ManualNote != "" {
		t.Fatal("rejected the approved bytes", p.status)
	}

	// Closing the app and the original download being removed lose nothing.
	if err := os.Remove(elsewhere); err != nil {
		t.Fatal(err)
	}
	if again := manualReady(t.Context(), home, dir, info); !again[0].Ready {
		t.Fatal("did not resume")
	}
	if err := run(Request{Op: "installPack", Key: p.status.Approval}); err != manualConsent {
		t.Fatal("installed without consent", err)
	}
	if err := run(Request{Op: "installPack", Key: p.status.Approval, ManualOK: true}); err != nil {
		t.Fatal(err)
	}
	wait()
	if p.status.State != "ready" {
		t.Fatal(p.status)
	}
	name := filepath.Join(dir, p.status.Profile, "minecraft", "mods", "demo-mod-5002.jar")
	if got, err := os.ReadFile(name); err != nil || string(got) != body {
		t.Fatal("manual file not installed", err)
	}
	if left, err := os.ReadDir(filepath.Join(home, manualDirectory)); err != nil || len(left) != 1 || left[0].Name() != retryBlob(&info.Manual[0].Entry) {
		t.Fatal("verified copy needed by other jobs was lost", left, err)
	}
	// A later review can reuse the verified copy in that profile.
	if again := manualReady(t.Context(), home, dir, info); !again[0].Ready {
		t.Fatal("did not find the installed copy")
	}
	compareWrite(t, name, []byte("RESTRICTED"))
	if err := os.Remove(filepath.Join(home, manualDirectory, retryBlob(&info.Manual[0].Entry))); err != nil {
		t.Fatal(err)
	}
	if again := manualReady(t.Context(), home, dir, info); again[0].Ready {
		t.Fatal("trusted a changed copy")
	}
}

func TestManualFilesNeverDownload(t *testing.T) {
	info := demoPack(t, "fabric", "0.16.14")
	info.Manual = []packcheck.ManualFile{{Entry: manualEntry("demo-mod-5002.jar", "restricted")}}
	client := &http.Client{Transport: demoSource(t)}
	dir := t.TempDir()
	if id, err := installClientPackWithRetry(t.Context(), client, dir, "1.21.1", info, nil, t.TempDir()); err == nil || !strings.Contains(err.Error(), "manual download") {
		t.Fatal("installed an incomplete pack", id, err)
	}
	if left, err := os.ReadDir(dir); err != nil || len(left) != 0 {
		t.Fatal("left a partial profile", left, err)
	}
	info.Manual[0].Entry.Downloads = []string{"https://edge.forgecdn.net/files/5/2/demo.jar"}
	if _, err := planClientPack("1.21.1", info); err == nil {
		t.Fatal("accepted a download for a manual file")
	}
	info.Manual[0].Entry = manualEntry("demo.jar", "restricted")
	if _, err := planClientPack("1.21.1", info); err == nil {
		t.Fatal("a manual file replaced a Modrinth mod")
	}
}

func TestManualStoreRejectsLinks(t *testing.T) {
	home := t.TempDir()
	if err := os.Symlink(t.TempDir(), filepath.Join(home, manualDirectory)); err != nil {
		t.Skip("cannot create a directory link", err)
	}
	if store := openManualStore(home, true); store != nil {
		store.Close()
		t.Fatal("followed a linked store")
	}
}

func TestQuiltProfileReuse(t *testing.T) {
	info := demoPack(t, "quilt", "0.27.1")
	plan, err := planClientPack("1.21.1", info)
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	install := func() string {
		t.Helper()
		id, err := installClientPack(t.Context(), &http.Client{Transport: demoSource(t)}, dir, "1.21.1", info, nil)
		if err != nil {
			t.Fatal(err)
		}
		return id
	}
	id := install()
	// Prism resolves these components, and Quilt writes a cache on launch.
	compareWrite(t, filepath.Join(dir, id, "mmc-pack.json"), []byte(`{"formatVersion":1,"components":[
		{"uid":"org.lwjgl3","version":"3.3.3","dependencyOnly":true,"cachedVersion":"3.3.3"},
		{"uid":"net.minecraft","version":"1.21.1","cachedRequires":[{"uid":"org.lwjgl3","suggests":"3.3.3"}]},
		{"uid":"net.fabricmc.intermediary","version":"1.21.1","dependencyOnly":true,"cachedRequires":[{"uid":"net.minecraft","equals":"1.21.1"}]},
		{"uid":"org.quiltmc.quilt-loader","version":"0.27.1","cachedRequires":[{"uid":"net.fabricmc.intermediary"}]}]}`))
	cache := filepath.Join(dir, id, "minecraft", ".cache", "quilt_loader")
	compareWrite(t, filepath.Join(cache, "transform.zip"), []byte("generated"))
	if report := checkPrismPack(t.Context(), dir, id, plan); !report.Matches {
		t.Fatal("a launched profile does not match", report)
	}
	root, err := os.OpenRoot(filepath.Join(dir, id))
	if err != nil {
		t.Fatal(err)
	}
	strict := checkPack(t.Context(), root, plan, false)
	root.Close()
	if strict {
		t.Fatal("launched with an unverified cache")
	}
	compareWrite(t, filepath.Join(dir, id, "minecraft", ".quilt", "user-state.json"), []byte("keep me"))
	if again := install(); again == id {
		t.Fatal("reused a profile with live cache state")
	}
	retired, _ := filepath.Glob(filepath.Join(dir, id, "minecraft", ".quilt", "user-state.json"))
	if len(retired) != 1 {
		t.Fatal("lost existing Quilt data", retired)
	}
	if b, e := os.ReadFile(retired[0]); e != nil || string(b) != "keep me" {
		t.Fatal("changed existing Quilt data", e)
	}
	if _, err := os.Lstat(cache); err != nil {
		t.Fatal("changed possibly running profile", err)
	}
	compareWrite(t, filepath.Join(dir, id, "minecraft", "mods", "demo.jar"), []byte("evil"))
	if again := install(); again == id {
		t.Fatal("reused a changed profile")
	}
}

func TestManualSharingNeedsExactReleases(t *testing.T) {
	known := customsync.Outcome{State: customsync.StateVerified, Source: "modrinth"}
	curse := customsync.Outcome{State: customsync.StateManual, Source: "curseforge"}
	for _, v := range []struct {
		want     bool
		outcomes []customsync.Outcome
	}{
		{true, []customsync.Outcome{known, curse}},
		{false, []customsync.Outcome{known}},
		{true, []customsync.Outcome{curse}},
		{false, []customsync.Outcome{known, curse, {State: customsync.StateUnknown}}},
		{false, []customsync.Outcome{known, {State: customsync.StateManual, Source: "modrinth"}}},
	} {
		if got := summarizeMods(customsync.Report{Outcomes: v.outcomes}); got.manual != v.want {
			t.Fatal("unexpected offer", v)
		}
	}
	if summarizeMods(customsync.Report{Incomplete: true, Outcomes: []customsync.Outcome{known, curse}}).manual {
		t.Fatal("offered after an incomplete check")
	}

	r := Room{Game: "Minecraft", Version: "1.21.1", Loader: "fabric", LoaderVersion: "0.16.14", Session: "demo", Address: "192.168.1.2:25565"}
	r.SetCustomMods(t.TempDir())
	job := &hostScan{room: r, cancel: func() {}, status: SyncStatus{Session: "demo", State: "failed"}}
	c := Client{syncHost: job}
	defer c.clearScan()
	if err := c.prepareManual([]Room{r}, "demo", "", true); err != denied {
		t.Fatal("shared without a completed check", err)
	}
	job.status.CanManual = true
	if err := c.prepareManual([]Room{r}, "demo", "", false); err == nil || !strings.Contains(err.Error(), "Update the community") {
		t.Fatal("ignored an older service", err)
	}
	if err := c.prepareManual([]Room{r}, "demo", "", true); err == nil || !strings.Contains(err.Error(), "API key") || c.syncHost != job {
		t.Fatal("shared without a provider key", err)
	}

	// An older service must never show an approval that it would reject.
	me := View{Me: Person{Name: "alex"}, SyncManual: true}
	for _, v := range []struct {
		manifest string
		only     bool
		want     string
	}{{"AAAA.BBBB", false, "review"}, {".BBBB", true, "review"}, {".BBBB", false, "failed"}} {
		me.SyncManualOnly = v.only
		j := &hostScan{room: r, manifest: v.manifest, status: SyncStatus{State: "review", Approval: "ok"}}
		j.requireManualOnly(me)
		if j.status.State != v.want || (j.status.Approval == "") != (v.want == "failed") {
			t.Fatal("wrong service gate", v, j.status)
		}
	}
}

func TestManualCleanupPreservesOtherJobs(t *testing.T) {
	home := t.TempDir()
	store := openManualStore(home, true)
	if store == nil {
		t.Fatal("store")
	}
	defer store.Close()
	for _, name := range []string{"recent.blob", "active.part", "expired.blob", "expired.part"} {
		if err := store.WriteFile(name, []byte("payload"), 0600); err != nil {
			t.Fatal(err)
		}
	}
	for _, name := range []string{"expired.blob", "expired.part"} {
		old := time.Now().Add(-25 * time.Hour)
		if err := os.Chtimes(filepath.Join(home, manualDirectory, name), old, old); err != nil {
			t.Fatal(err)
		}
	}
	pruneManual(store, nil)
	for _, name := range []string{"recent.blob", "active.part"} {
		if _, err := store.Stat(name); err != nil {
			t.Fatal("other job was disrupted", name, err)
		}
	}
	for _, name := range []string{"expired.blob", "expired.part"} {
		if _, err := store.Stat(name); !os.IsNotExist(err) {
			t.Fatal("abandoned file retained", name, err)
		}
	}
}
