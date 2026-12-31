package social

import (
	"archive/zip"
	"bytes"
	"context"
	"crypto/sha1"
	"crypto/sha512"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

// guestMods returns a server mods folder whose one mod Modrinth knows.
func guestMods(t *testing.T) string {
	t.Helper()
	var b bytes.Buffer
	z := zip.NewWriter(&b)
	f, err := z.Create("fabric.mod.json")
	if err != nil {
		t.Fatal(err)
	}
	io.WriteString(f, "{}")
	z.Close()
	dir := t.TempDir()
	compareWrite(t, filepath.Join(dir, "host-private-name.jar"), b.Bytes())
	digest := fmt.Sprintf("%x", sha512.Sum512(b.Bytes()))
	old := http.DefaultTransport
	t.Cleanup(func() { http.DefaultTransport = old })
	http.DefaultTransport = packTestSource(func(r *http.Request) *http.Response {
		var body string
		switch r.URL.Host + r.URL.Path {
		case "api.modrinth.com/v2/version_files":
			body = fmt.Sprintf(`{"%s":{"id":"BBBBBBBB","project_id":"mOgUt4GM","status":"listed","game_versions":["1.21.1"],"loaders":["fabric"],"files":[{"filename":"demo.jar","url":"https://cdn.modrinth.com/data/mOgUt4GM/versions/BBBBBBBB/demo.jar","size":%d,"hashes":{"sha512":"%s","sha1":"%x"}}]}}`, digest, b.Len(), digest, sha1.Sum(b.Bytes()))
		case "api.modrinth.com/v2/projects":
			body = `[{"id":"mOgUt4GM","status":"approved","project_type":"mod","client_side":"required"}]`
		case "cdn.modrinth.com/data/mOgUt4GM/versions/BBBBBBBB/demo.jar":
			body = b.String()
		default:
			t.Errorf("unexpected request %s", r.URL)
			return &http.Response{StatusCode: 403, Body: http.NoBody}
		}
		return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(body)), ContentLength: int64(len(body))}
	})
	return dir
}

func TestGuestLinkSetup(t *testing.T) {
	instances := comparisonHome(t)
	mods := guestMods(t)
	fixture829(t, instances, "Working", "1.21.1", "net.fabricmc.fabric-loader", "0.16.14", "")
	game := filepath.Join(instances, "Working", "minecraft")
	mod, err := os.ReadFile(filepath.Join(mods, "host-private-name.jar"))
	if err != nil {
		t.Fatal(err)
	}
	compareWrite(t, filepath.Join(game, "mods", "modmenu.jar"), mod)
	configPath := filepath.Join(game, "config", "modmenu.json")
	const settings = `{"compact_list":true}`
	compareWrite(t, configPath, []byte(settings))
	svc, err := StartMinecraftService(t.TempDir(), "127.0.0.1:0", "", "", false, "127.0.0.1:0", "play.boof.life")
	if err != nil {
		t.Fatal(err)
	}
	defer svc.Close()
	r := Room{Session: "host-private-session", Game: "Minecraft", Version: "1.21.1", Loader: "fabric", LoaderVersion: "0.16.14", Pack: "Friends pack", Address: "127.0.0.1:9"}
	r.SetCustomMods(mods)
	var live atomic.Bool
	live.Store(true)
	h := &Client{checks: guestChecks{off: true}, Home: t.TempDir(), guestCommunity: svc.Code,
		MinecraftRunning: func(actual Room, anyone bool) bool { return !anyone && live.Load() && actual == r }}
	defer h.Close()
	must(t, h, Request{Op: "register", Key: svc.Code, Name: "alex"}, r)
	poll := Request{Op: "poll"}
	wait := func(what string, done func() bool) {
		t.Helper()
		for end := time.Now().Add(15 * time.Second); !done(); time.Sleep(20 * time.Millisecond) {
			if time.Now().After(end) {
				t.Fatal("timed out: " + what)
			}
		}
	}
	scan := func() Screen {
		t.Helper()
		s := must(t, h, Request{Op: "prepareSync", Room: Room{Session: r.Session}}, r)
		wait("host scan", func() bool { s = must(t, h, poll, r); return s.SyncHost != nil && s.SyncHost.State != "checking" })
		if s.SyncHost.State != "review" || !s.GuestSync {
			t.Fatal("host review", s.SyncHost, s.GuestSync)
		}
		return s
	}
	room := Room{Session: r.Session}
	profiles := must(t, h, Request{Op: "syncProfiles", Room: room}, r)
	if len(profiles.Profiles) != 1 {
		t.Fatal(profiles.Profiles)
	}
	review := must(t, h, Request{Op: "prepareSync", Name: profiles.Profiles[0].ID, Room: room}, r)
	wait("profile scan", func() bool {
		review = must(t, h, poll, r)
		return review.SyncHost != nil && review.SyncHost.State != "checking"
	})
	if review.SyncHost.State != "additions" || len(review.SyncHost.Configs) != 1 {
		t.Fatal("profile settings", review.SyncHost)
	}
	review = must(t, h, Request{Op: "selectSync", SyncConfigs: []string{"modmenu.json"}, SyncApproval: review.SyncHost.Approval}, r)
	share := Request{Op: "shareMinecraft", Room: room, SyncApproval: review.SyncHost.Approval}
	for _, change := range []func(*Request){
		func(q *Request) { q.SyncApproval = "stale" },
		func(q *Request) { q.Room.Session = "other" },
		func(q *Request) { q.Permanent = true },
	} {
		q := share
		change(&q)
		if _, err := h.Handle(q, []Room{r}); err == nil || h.sharing != nil {
			t.Fatal("shared without a matching approval")
		}
	}
	shared := must(t, h, share, r)
	link, err := parseGuestLink(shared.GuestSetup)
	if err != nil || !strings.HasPrefix(shared.MinecraftAddress, link.host+":") {
		t.Fatal(shared.GuestSetup, err)
	}

	// The service keeps no token, and neither a page nor another account sees it.
	svc.hub.mu.Lock()
	pack := svc.gate.hosts[link.host].pack
	manifest := pack.Manifest
	if pack.token == link.token || pack.token != hash(link.token) {
		t.Error("token stored")
	}
	saved, _ := json.Marshal(svc.hub.db)
	svc.hub.mu.Unlock()
	compareWrite(t, configPath, []byte(`{"compact_list":false}`))
	if current := must(t, h, poll, r); current.GuestSetup != shared.GuestSetup || h.syncHost.manifest != manifest {
		t.Fatal("settings edit changed live guest link")
	}
	page, _ := json.Marshal(shared)
	for _, private := range []string{manifest, "host-private-name", mods} {
		if bytes.Contains(page, []byte(private)) {
			t.Fatal("private data on the page")
		}
	}
	if bytes.Contains(saved, []byte(link.token)) || bytes.Contains(saved, []byte(manifest)) {
		t.Fatal("guest share saved to disk")
	}
	l, err := h.guestService()
	if err != nil || l.Token != "" {
		t.Fatal("guest identity", err)
	}
	raw := func(q Request) (string, error) {
		v, err := l.ask(t.Context(), q)
		b, _ := json.Marshal(v)
		return string(b), err
	}
	full, err := raw(Request{Op: "guestPack", Name: link.host, Key: link.token})
	if err != nil || !strings.Contains(full, manifest) || strings.Contains(full, "alex") || strings.Contains(full, r.Session) || strings.Contains(full, r.Address) {
		t.Fatal("guest answer", full, err)
	}
	if short, err := raw(Request{Op: "guestPack", Name: link.host, Key: link.token, Text: guestCheckOnly}); err != nil || strings.Contains(short, manifest) {
		t.Fatal("check sent the mod list", err)
	}
	for _, q := range []Request{
		{Op: "guestPack", Name: link.host}, {Op: "guestPack", Name: link.host, Key: hash(link.token)},
		{Op: "guestPack", Name: link.host, Key: strings.Repeat("a", 26)}, {Op: "guestPack", Name: strings.Repeat("a", 26) + ".play.boof.life", Key: link.token},
		{Op: "mcShareCustom"}, {Op: "poll", ID: "any"},
	} {
		if _, err := raw(q); err == nil {
			t.Fatal("unauthorized access", q.Op, q.Name)
		}
	}
	for _, op := range []string{"guestPack", "mcShareCustom"} {
		if _, err := h.Handle(Request{Op: op, Name: link.host, Key: link.token}, []Room{r}); err == nil {
			t.Fatal("page reached a service request", op)
		}
	}

	exe := filepath.Join(t.TempDir(), "fake-prism")
	if runtime.GOOS != "windows" {
		if err := os.WriteFile(exe, []byte("#!/bin/sh\necho \"$@\" > \"$0.args\"\n"), 0700); err != nil {
			t.Fatal(err)
		}
	}
	guest := func() *Client {
		c := &Client{Home: t.TempDir(), guestCommunity: svc.Code}
		c.guest.locate = func() (string, string) { return exe, instances }
		t.Cleanup(c.Close)
		return c
	}
	open := Request{Op: "openGuestPack", Text: shared.GuestSetup}
	g, second := guest(), guest()
	fail(t, &Client{Companion: true, Home: g.Home}, open)
	for _, bad := range []string{
		"", "https://boof.life/play/#v2/" + link.host + "/1.21.1/modded", shared.GuestSetup + "?x",
		strings.Replace(shared.GuestSetup, "boof.life/play", "example.org/play", 1),
		strings.Replace(shared.GuestSetup, link.token, strings.Repeat("a", 26), 1),
		strings.Replace(shared.GuestSetup, "1.21.1", "1.21.4", 1),
	} {
		fail(t, g, Request{Op: "openGuestPack", Text: bad})
	}
	if s := must(t, g, open); s.Guest.State != "open" || s.PackJob != nil || s.Guest.Address != shared.MinecraftAddress {
		t.Fatal("open", s.Guest, s.PackJob)
	}
	if s := must(t, second, open); s.Guest.State != "open" {
		t.Fatal("second guest", s.Guest)
	}
	status := Request{Op: "statusGuestPack"}
	s := must(t, g, Request{Op: "reviewGuestPack"})
	wait("guest review", func() bool { s = must(t, g, status); return s.PackJob != nil && s.PackJob.State != "checking" })
	if s.PackJob.State != "review" || !s.PackJob.Custom || s.PackJob.Total != 1 || s.PackJob.Approval == "" {
		t.Fatal("review", s.PackJob)
	}
	if len(s.PackJob.Configs) != 1 || s.PackJob.Configs[0].JSON != settings {
		t.Fatal("guest did not receive approved settings", s.PackJob.Configs)
	}
	fail(t, g, Request{Op: "installGuestPack", Key: "stale"})
	must(t, g, Request{Op: "installGuestPack", Key: s.PackJob.Approval, PrismPlayer: "Sam_01"})
	wait("guest install", func() bool {
		s = must(t, g, status)
		return s.PackJob != nil && s.PackJob.State != "installing" && s.PackJob.State != "ready"
	})
	if s.PackJob.State != "installed" {
		t.Fatal("install", s.PackJob)
	}
	installed := filepath.Join(instances, s.PackJob.Profile)
	if runtime.GOOS != "windows" {
		if s.PrismLaunch == nil {
			t.Fatal("not launched", s.PackJob.Note)
		}
		want := "--launch " + s.PackJob.Profile + " --server " + shared.MinecraftAddress + " --profile Sam_01\n"
		wait("launch arguments", func() bool { b, _ := os.ReadFile(exe + ".args"); return string(b) == want })
	}

	// Changed mods revoke the link without a poll from the host's page. A
	// download in progress stops, and finished files stay on the guest's PC.
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	second.guest.run.pack = &localPack{invite: second.guest.invite, cancel: cancel, status: PackProgress{ID: second.guest.invite.ID, State: "installing", Custom: true}}
	extra := filepath.Join(mods, "added.jar")
	compareWrite(t, extra, []byte("changed"))
	ended := func(link guestLink) func() bool {
		return func() bool {
			time.Sleep(200 * time.Millisecond) // Stay inside the real guest lookup budget.
			_, _, err := g.askGuestPack(link, guestCheckOnly)
			return errors.Is(err, guestEnded)
		}
	}
	wait("revoked by changed mods", ended(link))
	for _, c := range []*Client{g, second} {
		c.guest.tried = time.Time{}
		if s := must(t, c, status); s.Guest.State != "ended" || s.PackJob != nil {
			t.Fatal("revoked link still open", s.Guest, s.PackJob)
		}
		fail(t, c, Request{Op: "reviewGuestPack"})
	}
	if ctx.Err() == nil {
		t.Fatal("download continued after revocation")
	}
	if _, err := os.Stat(installed); err != nil {
		t.Fatal("revocation removed an installed profile", err)
	}
	if s := must(t, h, poll, r); s.MinecraftAddress != "" || s.GuestSetup != "" || s.SyncHost.State != "failed" {
		t.Fatal("host still sharing", s.MinecraftAddress, s.SyncHost)
	}
	if _, err := h.Handle(share, []Room{r}); err == nil {
		t.Fatal("reused an old approval")
	}

	// A new share has a new link and never revives the old one.
	if err := os.Remove(extra); err != nil {
		t.Fatal(err)
	}
	for name, stop := range map[string]func(){
		"stop sharing": func() { must(t, h, Request{Op: "stopSharing"}, r) },
		"server ended": func() { live.Store(false) },
	} {
		if h.syncHost == nil || h.syncHost.status.State != "review" {
			scan()
		}
		share.SyncApproval = h.syncHost.status.Approval
		again := must(t, h, share, r)
		next, err := parseGuestLink(again.GuestSetup)
		if err != nil || next == link || !ended(link)() {
			t.Fatal(name, "old link", err)
		}
		if _, _, err := g.askGuestPack(next, guestCheckOnly); err != nil {
			t.Fatal(name, err)
		}
		stop()
		wait(name, ended(next))
		live.Store(true)
		must(t, h, poll, r)
	}

	// Address-only sharing still works and offers no mod list.
	share.SyncApproval = ""
	if plain := must(t, h, share, r); plain.MinecraftAddress == "" || plain.GuestSetup != "" {
		t.Fatal("address only", plain.GuestSetup)
	}
}

func TestGuestLinksCanBePaused(t *testing.T) {
	t.Setenv("GAME_HARBOR_GUEST_MODS", "off")
	svc, err := StartMinecraftService(t.TempDir(), "127.0.0.1:0", "", "", false, "127.0.0.1:0", "play.boof.life")
	if err != nil {
		t.Fatal(err)
	}
	defer svc.Close()
	c := &Client{Home: t.TempDir(), guestCommunity: svc.Code}
	defer c.Close()
	if s := must(t, c, Request{Op: "register", Key: svc.Code, Name: "alex"}); s.GuestSync || !s.MinecraftSharing {
		t.Fatal("paused capability", s.GuestSync, s.MinecraftSharing)
	}
	if _, err := savedLogin(t, c).call(Request{Op: "mcShareCustom", syncManifest: "x"}); err == nil {
		t.Fatal("created while paused")
	}
}

func TestGuestLookupLimits(t *testing.T) {
	var l guestLookups
	for range guestLookupMinute {
		if !l.allow("a", 1, 60) {
			t.Fatal("too strict")
		}
	}
	if l.allow("a", 1, 119) || !l.allow("b", 1, 119) || !l.allow("a", 1, 120) {
		t.Fatal("source window")
	}
	for n := 0; l.allow(fmt.Sprint(n), guestLookupMinute, 180); n++ {
		if n > guestLookupTotal {
			t.Fatal("no total limit")
		}
	}
	l = guestLookups{}
	for n := range guestLookupSource {
		l.allow(fmt.Sprint(n), 1, 60)
	}
	if l.allow("new", 1, 60) || len(l.sources) > guestLookupSource {
		t.Fatal("unbounded sources")
	}
}

// A Linux protocol launch can open a second tab while the first is installing.
// Old controls, invalid invitations and replacement offers must leave it alone.
func TestDesktopInviteActiveReview(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	c := &Client{}
	g := &c.guest
	g.link = guestLink{host: "first"}
	g.status = GuestStatus{State: "open", ReviewID: "current"}
	p := &localPack{cancel: cancel}
	g.run = &Client{pack: p}
	const uri = "gameharbor://boof.life/play/#v3/abcdefghijklmnopqrstuvwxyz.play.boof.life/1.21.1/234567abcdefghijklmnopqrst"
	for _, state := range []string{"checking", "installing", "ready"} {
		p.status.State = state
		if _, err := c.DesktopGuest(Request{Op: "openGuestPack", Text: DesktopInvite(uri)}); err == nil || !strings.Contains(err.Error(), "in progress") {
			t.Fatalf("interrupted %s: %v", state, err)
		}
	}
	for _, op := range []string{"reviewGuestPack", "statusGuestPack", "installGuestPack", "supplyGuestPack", "cancelGuestPack", "closeGuestPack"} {
		if _, err := c.DesktopGuest(Request{Op: op}); err == nil {
			t.Fatal("missing binding", op)
		}
		out, err := c.DesktopGuest(Request{Op: op, ID: "old"})
		if err != nil || out.Guest.State != "ended" || out.Guest.ReviewID != "" || out.PackJob != nil {
			t.Fatal("stale action", op)
		}
	}
	p.status.State = "review"
	c.guestCommunity = "invalid community"
	if _, err := c.DesktopGuest(Request{Op: "openGuestPack", Text: DesktopInvite(uri)}); err == nil {
		t.Fatal("invalid community")
	}
	if ctx.Err() != nil || g.run == nil || g.run.pack != p || g.status.ReviewID != "current" {
		t.Fatal("lost prior review")
	}
	if _, err := c.DesktopGuest(Request{Op: "closeGuestPack", ID: "current"}); err != nil || ctx.Err() == nil {
		t.Fatal("local close failed", err)
	}
}
