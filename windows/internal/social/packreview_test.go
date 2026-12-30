package social

import (
	"context"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func TestInvitePackReviewRepairAndRejoin(t *testing.T) {
	instances, home := t.TempDir(), t.TempDir()
	info := installFixture(t, "")
	var downloads atomic.Int32
	client := &http.Client{Transport: packTestSource(func(*http.Request) *http.Response {
		downloads.Add(1)
		return &http.Response{StatusCode: 200, ContentLength: 4, Body: io.NopCloser(strings.NewReader("demo"))}
	})}
	install := func() string {
		t.Helper()
		id, err := installClientPackWithRetry(t.Context(), client, instances, "26.3", info, nil, home)
		if err != nil {
			t.Fatal(err)
		}
		return id
	}
	review := func() PackProgress {
		t.Helper()
		status := PackProgress{ID: "invite", State: "review", Loader: info.Loader, LoaderVersion: info.LoaderVersion, receipt: info.Digest}
		if err := reviewLocalPack(t.Context(), home, instances, "26.3", info, &status); err != nil || status.Approval == "" {
			t.Fatal(err, status)
		}
		return status
	}
	if before := review(); before.Check != nil || before.Saved != 0 {
		t.Fatal("unexpected prior install", before)
	}
	id := install()
	// Both files have the same contents, so parallel downloads may share one.
	installed := downloads.Load()
	initial := review()
	if initial.Previous != id || initial.Check == nil || !initial.Check.Matches {
		t.Fatal("installed profile did not match", initial)
	}
	invite := Invite{ID: initial.ID, Accepted: true, To: "sam", Recipient: "here", Room: Room{Game: "Minecraft", Version: "26.3", Address: "192.168.0.3:25565", Session: PackSession("test", "26.3", foCode)}}
	_, cancel := context.WithCancel(t.Context())
	defer cancel()
	p := &localPack{invite: invite, status: initial, info: info, cancel: cancel}
	clientState := Client{pack: p}
	selectProfile := func(id string) {
		t.Helper()
		status := p.status
		screen := Screen{View: View{Me: Person{Name: "sam"}, Invites: []Invite{invite}}, PackJob: &status}
		q := Request{Op: "play", ID: invite.ID, Name: id, PrismPlayer: "Alex"}
		if err := clientState.playPrism(q, &screen, filepath.Join(home, "absent-prism"), instances); err != nil || screen.PackJob.State != "checking" || clientState.launch != nil {
			t.Fatal("did not begin verification", err, screen.PackJob)
		}
		select {
		case <-p.done:
		case <-time.After(5 * time.Second):
			t.Fatal("profile check hung")
		}
	}
	// Same length, different bytes, with an unchanged release receipt.
	mods := filepath.Join(instances, id, "minecraft", "mods")
	changed := filepath.Join(mods, "demo.jar")
	if err := os.WriteFile(changed, []byte("oops"), 0600); err != nil {
		t.Fatal(err)
	}
	selectProfile(id)
	if p.status.State != "review" || p.status.Profile != "" || p.status.Check.Matches || p.status.Check.Differences != 1 || p.status.Approval == initial.Approval || !p.finished.IsZero() {
		t.Fatal("stale approval allowed launch", p.status)
	}
	if err := os.WriteFile(filepath.Join(mods, "other.jar"), []byte("extra"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(filepath.Join(mods, "quiet.jar.disabled")); err != nil {
		t.Fatal(err)
	}
	receipt := filepath.Join(instances, id, "harbor.sha512")
	if err := os.Remove(receipt); err != nil {
		t.Fatal(err)
	}
	if damaged := review(); damaged.Check == nil || damaged.Check.Matches || damaged.Check.Differences != 4 {
		t.Fatal("missed damaged receipt", damaged.Check)
	}
	if err := os.WriteFile(receipt, []byte(info.Digest), 0600); err != nil {
		t.Fatal(err)
	}
	mismatch := review()
	if mismatch.Check == nil || mismatch.Check.Matches || mismatch.Check.Differences != 3 || downloads.Load() != installed {
		t.Fatal("review changed the profile or missed changes", mismatch.Check)
	}
	details := strings.Join(mismatch.Check.Details, "\n")
	for _, want := range []string{"Changed or unreadable · demo.jar", "Extra · other.jar", "Missing · quiet.jar.disabled"} {
		if !strings.Contains(details, want) {
			t.Fatalf("expected %s in %s", want, details)
		}
	}
	// Restore one valid payload. The repair can copy it, leaving the old
	// profile (including the changed and extra jars) strictly alone.
	if err := os.WriteFile(filepath.Join(mods, "quiet.jar.disabled"), []byte("demo"), 0600); err != nil {
		t.Fatal(err)
	}
	fresh := install()
	if fresh == id || downloads.Load() != installed+1 {
		t.Fatal("expected a separate repair with one download", fresh, downloads.Load())
	}
	for name, want := range map[string]string{"demo.jar": "oops", "other.jar": "extra", "quiet.jar.disabled": "demo"} {
		if b, err := os.ReadFile(filepath.Join(mods, name)); err != nil || string(b) != want {
			t.Fatal("original profile modified", name, err)
		}
	}
	selectProfile(fresh)
	if p.status.State != "ready" || p.status.Profile != fresh || p.player != "Alex" || p.finished.IsZero() {
		t.Fatal("clean rejoin did not reach fresh-poll gate", p.status)
	}
}

func TestInviteReviewReportsOnlyVerifiedCache(t *testing.T) {
	home, instances := t.TempDir(), t.TempDir()
	info := installFixture(t, "retry")
	cache := filepath.Join(home, retryDirectory)
	if err := os.Mkdir(cache, 0700); err != nil {
		t.Fatal(err)
	}
	for n, data := range []string{"demo", "evil", "demo"} {
		if err := os.WriteFile(filepath.Join(cache, retryBlob(&info.Files[n])), []byte(data), 0600); err != nil {
			t.Fatal(err)
		}
	}
	var status PackProgress
	if err := reviewLocalPack(t.Context(), home, instances, "26.3", info, &status); err != nil || status.Saved != 1 {
		t.Fatal("reported unverified downloads", err, status)
	}
	if b, err := os.ReadFile(filepath.Join(cache, retryBlob(&info.Files[1]))); err != nil || string(b) != "evil" {
		t.Fatal("review should not mutate cache", err)
	}
}
