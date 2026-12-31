package social

import (
	"archive/zip"
	"bytes"
	"crypto/sha1"
	"crypto/sha512"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// Real TLS community and dashboard requests. Downloads use a fixture unless
// explicitly supplied a disposable folder of public Modrinth JARs.
func TestCustomInvitationFlow(t *testing.T) {
	instances := comparisonHome(t)
	dir := t.TempDir()
	live := os.Getenv("GH_SYNC_PUBLIC_FIXTURE")
	if live != "" {
		items, err := os.ReadDir(live)
		if err != nil {
			t.Fatal(err)
		}
		for _, item := range items {
			if !item.Type().IsRegular() || !strings.HasSuffix(item.Name(), ".jar") {
				t.Fatal("expected only public test jars")
			}
			data, err := os.ReadFile(filepath.Join(live, item.Name()))
			if err != nil {
				t.Fatal(err)
			}
			compareWrite(t, filepath.Join(dir, item.Name()), data)
		}
	} else {
		var b bytes.Buffer
		z := zip.NewWriter(&b)
		f, _ := z.Create("fabric.mod.json")
		io.WriteString(f, "{}")
		z.Close()
		compareWrite(t, filepath.Join(dir, "host-private-name.jar"), b.Bytes())
		digest := fmt.Sprintf("%x", sha512.Sum512(b.Bytes()))
		old := http.DefaultTransport
		defer func() { http.DefaultTransport = old }()
		http.DefaultTransport = packTestSource(func(r *http.Request) *http.Response {
			var body string
			switch r.URL.Host + r.URL.Path {
			case "api.modrinth.com/v2/version_files":
				body = fmt.Sprintf(`{"%s":{"id":"BBBBBBBB","project_id":"AAAAAAAA","status":"listed","game_versions":["1.21.1"],"loaders":["fabric"],"files":[{"filename":"demo.jar","url":"https://cdn.modrinth.com/data/AAAAAAAA/versions/BBBBBBBB/demo.jar","size":%d,"hashes":{"sha512":"%s","sha1":"%x"}}]}}`, digest, b.Len(), digest, sha1.Sum(b.Bytes()))
			case "api.modrinth.com/v2/projects":
				body = `[{"id":"AAAAAAAA","status":"approved","project_type":"mod","client_side":"required"}]`
			case "cdn.modrinth.com/data/AAAAAAAA/versions/BBBBBBBB/demo.jar":
				body = b.String()
			default:
				t.Errorf("unexpected request %s", r.URL)
				return &http.Response{StatusCode: 403, Body: http.NoBody}
			}
			return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(body)), ContentLength: int64(len(body))}
		})
	}
	svc, err := Start(t.TempDir(), "127.0.0.1:0", "")
	if err != nil {
		t.Fatal(err)
	}
	defer svc.Close()
	users := people(t, svc.Code)
	h, g, other := users[0], users[1], users[2]
	defer h.Close()
	defer g.Close()
	friends(t, h, g, "alex", "sam")
	r := Room{Session: "demo", Game: "Minecraft", Version: "1.21.1", Loader: "fabric", LoaderVersion: "0.16.14", Pack: "Friends pack", Address: "192.168.1.2:25565"}
	r.SetCustomMods(dir)
	poll := Request{Op: "poll"}
	start := must(t, h, Request{Op: "prepareSync", Room: Room{Session: r.Session}}, r)
	until := time.Now().Add(90 * time.Second)
	for start.SyncHost != nil && start.SyncHost.State == "checking" && time.Now().Before(until) {
		time.Sleep(20 * time.Millisecond)
		start = must(t, h, poll, r)
	}
	if start.SyncHost == nil || start.SyncHost.State != "review" {
		t.Fatal(start.SyncHost)
	}
	send := Request{Op: "invite", Target: "sam", Room: Room{Session: r.Session, Relay: true}, SyncApproval: "expired"}
	if _, e := h.Handle(send, []Room{r}); e == nil {
		t.Fatal("stale approval")
	}
	send.SyncApproval = start.SyncHost.Approval
	sent := must(t, h, send, r)
	inv := sent.Invites[0]
	if inv.CustomDigest == "" || inv.CustomManifest != "" || inv.Room.Address != "" {
		t.Fatal("bad sanitized invitation")
	}
	check := Request{Op: "poll", ID: inv.ID}
	fetch := func(c *Client) string {
		v, e := savedLogin(t, c).call(check)
		if e != nil {
			t.Fatal(e)
		}
		return v.CustomManifest
	}
	if fetch(g) != "" || fetch(other) != "" {
		t.Fatal("disclosure before acceptance")
	}
	fail(t, &Client{Companion: true, Home: g.Home}, Request{Op: "join", ID: inv.ID})
	must(t, g, Request{Op: "join", ID: inv.ID})
	manifest := fetch(g)
	if manifest == "" || fetch(other) != "" {
		t.Fatal("recipient scope")
	}
	paused := r
	paused.Address = ""
	compareWrite(t, filepath.Join(dir, "cache.txt"), []byte("metadata"))
	if got := must(t, h, poll, paused); len(got.Invites) != 1 || got.SyncHost.State != "review" {
		t.Fatal("lost review after paused network or cache file")
	}
	h.Close()
	h = &Client{Home: h.Home}
	defer h.Close()
	resumed := must(t, h, poll, r)
	for resumed.SyncHost != nil && resumed.SyncHost.State == "checking" && time.Now().Before(until) {
		time.Sleep(10 * time.Millisecond)
		resumed = must(t, h, poll, r)
	}
	if len(resumed.Invites) != 1 || resumed.SyncHost == nil || resumed.SyncHost.State != "review" || resumed.SyncHost.Approval == send.SyncApproval || fetch(g) != manifest {
		t.Fatal("lost reviewed invite across app restart")
	}
	send.SyncApproval = resumed.SyncHost.Approval
	review := must(t, g, Request{Op: "reviewPack", ID: inv.ID})
	until = time.Now().Add(90 * time.Second)
	for review.PackJob != nil && review.PackJob.State == "checking" && time.Now().Before(until) {
		time.Sleep(20 * time.Millisecond)
		review = must(t, g, poll)
	}
	if review.PackJob == nil || review.PackJob.State != "review" || !review.PackJob.Custom {
		t.Fatal(review.PackJob)
	}
	for _, screen := range []Screen{sent, review} {
		raw, _ := json.Marshal(screen)
		if bytes.Contains(raw, []byte(manifest)) || bytes.Contains(raw, []byte(dir)) || bytes.Contains(raw, []byte("host-private-name")) {
			t.Fatal("private data leaked to page")
		}
	}
	// Exercise the real downloader without invoking a player's Prism process.
	id, e := installClientPackWithRetry(t.Context(), packHTTP(t.Context()), instances, r.Version, g.pack.info, func(int, int) {}, g.Home)
	if e != nil || id == "" {
		t.Fatal(e)
	}
	t.Log("installed", review.PackJob.Total, "verified files")
	compareWrite(t, filepath.Join(dir, "added.jar"), []byte("changed"))
	if s := must(t, h, poll, r); len(s.Invites) != 0 || s.SyncHost.State != "failed" {
		t.Fatal("stale active invite")
	}
	if s := must(t, g, poll); s.PackJob != nil || len(s.Invites) != 0 || fetch(g) != "" {
		t.Fatal("revocation failed")
	}
	if _, e := h.Handle(send, []Room{r}); e == nil {
		t.Fatal("old scan after revocation")
	}
}
