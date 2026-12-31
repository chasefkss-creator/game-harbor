package social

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
	"runtime"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"gameharbor/windows/internal/customsync"
	"gameharbor/windows/internal/launcher"
)

func customGuestInvite() Invite {
	return Invite{
		ID: "invite", From: "host", To: "guest", Accepted: true, Recipient: "here",
		Until: time.Now().Add(time.Hour).Unix(), CustomDigest: strings.Repeat("a", 128),
		Room: Room{Game: "Minecraft", Address: "192.168.1.2:25565", Version: "1.21.1", Loader: "fabric", LoaderVersion: "0.16.14", Session: "first"},
	}
}

func TestCustomGuestReviewAndInstall(t *testing.T) {
	dir := comparisonHome(t)
	home := t.TempDir()
	invite := customGuestInvite()
	r := invite.Room
	var jar bytes.Buffer
	z := zip.NewWriter(&jar)
	f, err := z.Create("fabric.mod.json")
	if err != nil {
		t.Fatal(err)
	}
	if _, err = io.WriteString(f, "{}"); err != nil || z.Close() != nil {
		t.Fatal("creating test mod", err)
	}
	mods := t.TempDir()
	compareWrite(t, filepath.Join(mods, "private-local-name.jar"), jar.Bytes())
	hash := fmt.Sprintf("%x", sha512.Sum512(jar.Bytes()))
	const cdn = "https://cdn.modrinth.com/data/AAAAAAAA/versions/BBBBBBBB/demo.jar"
	version := fmt.Sprintf(`{"%s":{"id":"BBBBBBBB","project_id":"AAAAAAAA","status":"listed","game_versions":["1.21.1"],"loaders":["fabric"],"files":[{"filename":"demo.jar","url":"%s","size":%d,"hashes":{"sha512":"%s","sha1":"%x"}}]}}`, hash, cdn, jar.Len(), hash, sha1.Sum(jar.Bytes()))
	var downloads, reviews atomic.Int32
	source := packTestSource(func(req *http.Request) *http.Response {
		var body string
		switch {
		case req.Method == "POST" && req.URL.String() == "https://api.modrinth.com/v2/version_files":
			reviews.Add(1)
			body = version
		case req.Method == "GET" && req.URL.Host == "api.modrinth.com" && req.URL.Path == "/v2/projects":
			body = `[{"id":"AAAAAAAA","status":"approved","project_type":"mod","client_side":"required"}]`
		case req.Method == "GET" && req.URL.String() == cdn:
			downloads.Add(1)
			body = jar.String()
		default:
			t.Errorf("unexpected request %s", req.URL)
			return &http.Response{StatusCode: 403, Body: http.NoBody}
		}
		return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(body)), ContentLength: int64(len(body))}
	})
	export, err := customsync.Prepare(t.Context(), &http.Client{Transport: source}, mods, r.Version, r.LoaderVersion)
	if err != nil {
		t.Fatal(err)
	}
	invite.CustomDigest, err = customsync.Digest(r.Version, r.LoaderVersion, export.Manifest)
	if err != nil {
		t.Fatal(err)
	}
	old := http.DefaultTransport
	http.DefaultTransport = source
	defer func() { http.DefaultTransport = old }()
	c := Client{Home: home}
	defer c.Close()
	invite.Room.Relay, invite.Room.Address = true, ""
	s := Screen{View: View{Me: Person{Name: invite.To}, Invites: []Invite{invite}}}
	c.syncBridges(login{}, &s, time.Now())
	exe := filepath.Join(home, "fake-prism")
	locate := func() (string, string) { return exe, dir }
	run := func(q Request) error {
		s.PackJob = nil
		return c.syncPackWithPrism(q, &s, time.Time{}, locate)
	}
	review := func() *PackProgress {
		t.Helper()
		s.CustomManifest = export.Manifest
		if err := run(Request{Op: "reviewPack", ID: invite.ID}); err != nil {
			t.Fatal(err)
		}
		s.CustomManifest = ""
		deadline := time.Now().Add(5 * time.Second)
		for s.PackJob.State == "checking" && time.Now().Before(deadline) {
			time.Sleep(time.Millisecond)
			if err := run(Request{Op: "poll"}); err != nil {
				t.Fatal(err)
			}
		}
		job := s.PackJob
		if job.State != "review" || !job.Custom || job.Approval == "" || job.receipt != invite.CustomDigest || job.DirectDigest != "" || job.ManualURL != "" || job.Total != 1 || job.Bytes != int64(jar.Len()) || !slices.Equal(job.Paths, []string{"mods/demo.jar"}) {
			t.Fatal("unexpected review", job)
		}
		return job
	}
	job := review()
	if reviews.Load() != 2 || downloads.Load() != 0 {
		t.Fatal("guest must independently review metadata before any download")
	}
	// A prior interrupted install left a complete download. Never trust a
	// cache hit that changed between review and installation.
	cache := filepath.Join(home, retryDirectory, retryBlob(&c.pack.info.Files[0]))
	compareWrite(t, cache, jar.Bytes())
	job = review()
	if job.Saved != 1 || downloads.Load() != 0 {
		t.Fatal("verified saved download missing", job)
	}
	compareWrite(t, cache, bytes.Repeat([]byte{'x'}, jar.Len()))
	install := Request{Op: "installPack", ID: invite.ID, Key: "stale"}
	if run(install) == nil || downloads.Load() != 0 {
		t.Fatal("stale approval allowed")
	}
	approved := func(job *PackProgress) {
		t.Helper()
		install.Key, install.PrismPlayer = job.Approval, "Alex"
		if err := run(install); err != nil {
			t.Fatal(err)
		}
		select {
		case <-c.pack.done:
		case <-time.After(5 * time.Second):
			t.Fatal("install hung")
		}
	}
	approved(job)
	if err := run(Request{Op: "poll"}); err != nil || s.PackJob.State != "ready" || c.launch != nil || downloads.Load() != 1 {
		t.Fatal("stale poll should leave checked profile pending", s.PackJob, err)
	}
	p := c.pack
	id := p.status.Profile
	if !p.customProfileReady(dir, id) {
		t.Fatal("new profile failed integrity check")
	}
	// Only a fresh poll after the host reconfirms may pass the local
	// relay address to Prism. The stub only records the arguments.
	if runtime.GOOS != "windows" {
		if err := os.WriteFile(exe, []byte("#!/bin/sh\necho \"$@\" > \"$0.args\"\n"), 0700); err != nil {
			t.Fatal(err)
		}
	}
	poll := func() {
		t.Helper()
		if err := c.syncPackWithPrism(Request{Op: "poll"}, &s, c.pack.finished.Add(time.Millisecond), locate); err != nil {
			t.Fatal(err)
		}
	}
	s.Links[invite.ID] = linkOffline
	poll()
	if s.PackJob.State != "ready" || c.launch != nil {
		t.Fatal("opened Prism before host reconfirmed pack", s.PackJob)
	}
	s.Links[invite.ID] = linkWaiting
	poll()
	if s.PackJob.State != "installed" {
		t.Fatal("fresh poll failed", s.PackJob)
	}
	if runtime.GOOS != "windows" {
		if c.launch == nil || c.launch.status.Instance != id {
			t.Fatal("did not launch approved profile", s.PackJob)
		}
		if done := c.launch.done; done != nil {
			if err := <-done; err != nil {
				t.Fatal(err)
			}
		}
		want := "--launch " + id + " --server " + c.streams[invite.ID].listener.Addr().String() + " --profile Alex\n"
		if got, err := os.ReadFile(exe + ".args"); err != nil || string(got) != want {
			t.Fatal("wrong Prism launch arguments", string(got), err)
		}
	}
	q := Request{ID: invite.ID, Name: singleComparisonID(t)}
	if out, err := c.CompareInvite(q, &s); err != nil || out.State != "match" || out.Checked != 1 {
		t.Fatal("reviewed mod comparison", out, err)
	}
	if again := review(); again.Check == nil || !again.Check.Matches || again.Previous != id || again.Approval == job.Approval {
		t.Fatal("matching profile not offered for reuse", again)
	}
	path := filepath.Join(dir, id, "minecraft", "mods", "demo.jar")
	compareWrite(t, path, bytes.Repeat([]byte{'x'}, jar.Len()))
	if p.customProfileReady(dir, id) {
		t.Fatal("changed file passed launch verification")
	}
	if out, err := c.CompareInvite(q, &s); err != nil || out.State != "mismatch" {
		t.Fatal("changed file not reported", out, err)
	}
	compareWrite(t, cache, jar.Bytes())
	damaged := review()
	if damaged.Check == nil || damaged.Check.Matches || damaged.Check.Differences != 1 || damaged.Saved != 1 {
		t.Fatal("damaged profile not reported", damaged)
	}
	approved(damaged)
	if c.pack.status.State != "ready" || c.pack.status.Profile == id || downloads.Load() != 1 {
		t.Fatal("repair did not stage a fresh profile from verified downloads", c.pack.status)
	}
	if got, err := os.ReadFile(path); err != nil || got[0] != 'x' {
		t.Fatal("repair changed original profile", err)
	}

	// The worker finished hashing, but the newly installed profile changed
	// before the service answered. A receipt and matching size aren't enough.
	c.launch, s.PrismLaunch = nil, nil
	repaired := c.pack.status.Profile
	path = filepath.Join(dir, repaired, "minecraft", "mods", "demo.jar")
	compareWrite(t, path, bytes.Repeat([]byte{'y'}, jar.Len()))
	changed := time.Now().Add(-time.Hour)
	if err := os.Chtimes(path, changed, changed); err != nil {
		t.Fatal(err)
	}
	poll()
	if c.launch != nil || !strings.Contains(s.PackJob.Note, "could not be verified") {
		t.Fatal("post-install modification passed the launch gate", s.PackJob)
	}
	if stamp, err := c.pack.verifyCustomProfile(t.Context(), dir, repaired); err == nil || stamp != nil {
		t.Fatal("worker accepted modified bytes")
	}
}

func TestCustomGuestRejectsLinkedPrism(t *testing.T) {
	base := t.TempDir()
	target := t.TempDir()
	link := filepath.Join(base, "PrismLauncher")
	if err := os.Symlink(target, link); err != nil {
		t.Skip("cannot create a directory link", err)
	}
	missing := filepath.Join(link, "instances")
	if customPrismFolder(link) || customPrismFolder(missing) || !customPrismFolder(filepath.Join(base, "new", "instances")) {
		t.Fatal("unexpected Prism folder preflight")
	}
	i := customGuestInvite()
	p := &localPack{invite: i, cancel: func() {}, status: PackProgress{Custom: true, ID: i.ID, State: "checking"}}
	p.review(t.Context(), nil, "invalid", base, missing)
	if p.status.State != "failed" || p.status.Note != customPrismFolderError.Error() {
		t.Fatal("missing linked folder explanation", p.status)
	}
	// Recheck at approval in case the user changed Prism location after review.
	p.status.State, p.status.Approval, p.info = "review", "approved", installFixture(t, "")
	c := Client{pack: p}
	defer c.dropPack()
	s := Screen{View: View{Me: Person{Name: i.To}, Invites: []Invite{i}}}
	q := Request{Op: "installPack", ID: i.ID, Key: p.status.Approval}
	err := c.syncPackWithPrism(q, &s, time.Now(), func() (string, string) { return "fake", missing })
	if err != customPrismFolderError || p.done != nil || p.status.State != "review" {
		t.Fatal("started an install through a link", err)
	}
	if _, err := os.Stat(missing); !os.IsNotExist(err) {
		t.Fatal("wrote to linked destination")
	}
}

func TestCustomGuestRejectsUnverifiedManifest(t *testing.T) {
	i := customGuestInvite()
	c := Client{}
	s := Screen{View: View{Me: Person{Name: i.To}, Invites: []Invite{i}}}
	q := Request{Op: "reviewPack", ID: i.ID, Key: "https://example.org/untrusted"}
	if c.syncPack(q, &s, time.Now()) == nil || c.pack != nil {
		t.Fatal("accepted a missing manifest")
	}
	p := localPack{invite: i, status: PackProgress{ID: i.ID, State: "checking", Custom: true}}
	p.review(t.Context(), nil, q.Key, t.TempDir(), t.TempDir())
	if p.status.State != "failed" || p.info != nil || p.status.Approval != "" || p.status.ManualURL != "" || strings.Contains(p.status.Note, q.Key) {
		t.Fatal("invalid manifest produced a link or approval", p.status)
	}
}

func TestCustomGuestLaunchRestrictions(t *testing.T) {
	i := customGuestInvite()
	home := t.TempDir()
	fixture829(t, home, "manual", i.Room.Version, "net.fabricmc.fabric-loader", i.Room.LoaderVersion, i.CustomDigest)
	c := Client{pack: &localPack{invite: i, status: PackProgress{ID: i.ID, State: "review", Custom: true, Loader: "fabric", LoaderVersion: i.Room.LoaderVersion, receipt: i.CustomDigest}}}
	s := Screen{View: View{Me: Person{Name: i.To}, Invites: []Invite{i}}, PackJob: &c.pack.status}
	if _, err := profileRequirement(i, nil); err == nil {
		t.Fatal("custom pack accepted without review")
	}
	if _, err := profileRequirement(i, s.PackJob); err != nil {
		t.Fatal(err)
	}
	for _, op := range []string{"matches", "play", "launchPack"} {
		if err := c.playPrism(Request{Op: op, ID: i.ID, Name: "manual"}, &s, filepath.Join(home, "missing-exe"), home); err == nil || len(s.Profiles) != 0 && op != "launchPack" {
			t.Fatal("manual selection allowed", op, err)
		}
	}
	for _, change := range []func(*Invite){
		func(j *Invite) { j.CustomDigest = strings.Repeat("b", 128) },
		func(j *Invite) { j.Room.LoaderVersion = "0.16.15" },
		func(j *Invite) { j.Room.Loader = "quilt" },
		func(j *Invite) { j.Room.Session = "GT1.mixed" },
		func(j *Invite) { j.Room.Session = PackSession("mixed", "26.3", foCode) },
	} {
		j := i
		change(&j)
		if _, err := profileRequirement(j, s.PackJob); err == nil {
			t.Fatal("accepted conflicting pack details")
		}
	}
	old := launcher.DirectPlay
	defer func() { launcher.DirectPlay = old }()
	launcher.DirectPlay = "test"
	if err := c.directAction(Request{Op: "startDirect", ID: i.ID, Key: i.CustomDigest}, &s); err == nil || c.direct != nil || launcher.Enabled() && !strings.Contains(err.Error(), "Prism") {
		t.Fatal("direct play did not reject custom pack", err)
	}
}

func TestCustomGuestRevocation(t *testing.T) {
	for mode, change := range map[string]func(*Screen){
		"revoked": func(s *Screen) { s.Invites = nil },
		"device":  func(s *Screen) { s.Invites[0].Recipient = "other" },
		"expired": func(s *Screen) { s.Invites[0].Until = time.Now().Unix() - 1 },
		"digest":  func(s *Screen) { s.Invites[0].CustomDigest = strings.Repeat("b", 128) },
		"session": func(s *Screen) { s.Invites[0].Room.Session = "second" },
		"loader":  func(s *Screen) { s.Invites[0].Room.LoaderVersion = "0.17.1" },
	} {
		t.Run(mode, func(t *testing.T) {
			i := customGuestInvite()
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			c := Client{pack: &localPack{invite: i, cancel: cancel, finished: time.Now(), status: PackProgress{ID: i.ID, State: "ready", Custom: true}}}
			s := Screen{View: View{Me: Person{Name: i.To}, Invites: []Invite{i}}}
			change(&s)
			if err := c.syncPack(Request{Op: "poll"}, &s, time.Now()); err != nil || c.pack != nil || ctx.Err() == nil || s.PackJob != nil || c.launch != nil {
				t.Fatal("stale invitation left launch pending", err)
			}
		})
	}
}
