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

func TestSyncProfileSelection(t *testing.T) {
	dir := comparisonHome(t)
	const fabric = "net.fabricmc.fabric-loader"
	fixture829(t, dir, "Working", "1.21.1", fabric, "0.16.14", "")
	fixture829(t, dir, "Older loader", "1.21.1", fabric, "0.16.10", "")
	fixture829(t, dir, "Other game", "1.20.1", fabric, "0.16.14", "")
	fixture829(t, dir, "Forge", "1.21.1", "net.minecraftforge", "52.0.1", "")
	r := Room{Game: "Minecraft", Version: "1.21.1", Loader: "fabric", LoaderVersion: "0.16.14"}
	list, err := syncProfiles(r)
	if err != nil || len(list) != 1 || list[0].Pack != "Working" {
		t.Fatal(err, list)
	}
	if _, _, err := syncProfileMods(list[0].ID, r); err == nil {
		t.Fatal("accepted a profile without a Minecraft folder")
	}
	compareWrite(t, filepath.Join(dir, "Working", ".minecraft", "mods", "a.jar"), []byte("a"))
	got, label, err := syncProfileMods(list[0].ID, r)
	if err != nil || label != "Working" || got != filepath.Join(dir, "Working", ".minecraft", "mods") {
		t.Fatal(got, label, err)
	}
	all, err := ComparePrism("")
	if err != nil {
		t.Fatal(err)
	}
	for _, p := range all.Profiles {
		if _, _, err := syncProfileMods(p.ID, r); (err == nil) != (p.Pack == "Working") {
			t.Fatal("wrong profile accepted", p.Pack, err)
		}
	}
	for _, id := range []string{"", "Working", filepath.Join(dir, "Working"), "../Working"} {
		if _, _, err := syncProfileMods(id, r); err == nil {
			t.Fatal("accepted", id)
		}
	}
}

// Real TLS community. The host shares one chosen client mod and restarts.
func TestProfileInvitationFlow(t *testing.T) {
	dir := comparisonHome(t)
	versions, projects := map[string]string{}, []string{}
	publish := func(name, side string) []byte {
		var b bytes.Buffer
		z := zip.NewWriter(&b)
		f, _ := z.Create(name + ".class")
		io.WriteString(f, name)
		z.Close()
		id := strings.Repeat(strings.ToUpper(name[:1]), 8)
		if name == "sodium" {
			id = "AANobbMI"
		}
		hash := fmt.Sprintf("%x", sha512.Sum512(b.Bytes()))
		versions[hash] = fmt.Sprintf(`{"id":"%s","project_id":"%s","status":"listed","game_versions":["1.21.1"],"loaders":["fabric"],"files":[{"filename":"%s.jar","url":"https://cdn.modrinth.com/data/%s/versions/%s/%s.jar","size":%d,"hashes":{"sha512":"%s","sha1":"%x"}}]}`, id, id, name, id, id, name, b.Len(), hash, sha1.Sum(b.Bytes()))
		projects = append(projects, fmt.Sprintf(`{"id":"%s","status":"approved","project_type":"mod","client_side":"%s"}`, id, side))
		return b.Bytes()
	}
	core, sodium := publish("core", "required"), publish("sodium", "optional")
	old := http.DefaultTransport
	defer func() { http.DefaultTransport = old }()
	http.DefaultTransport = packTestSource(func(r *http.Request) *http.Response {
		var body string
		switch r.URL.Host + r.URL.Path {
		case "api.modrinth.com/v2/version_files":
			raw, _ := io.ReadAll(r.Body)
			if bytes.Contains(raw, []byte("secret")) || bytes.Contains(raw, []byte(".jar")) {
				t.Error("sent a local name")
			}
			var found []string
			for hash, v := range versions {
				if bytes.Contains(raw, []byte(hash)) {
					found = append(found, `"`+hash+`":`+v)
				}
			}
			body = "{" + strings.Join(found, ",") + "}"
		case "api.modrinth.com/v2/projects":
			var found []string
			for _, p := range projects {
				if strings.Contains(r.URL.Query().Get("ids"), p[7:15]) {
					found = append(found, p)
				}
			}
			body = "[" + strings.Join(found, ",") + "]"
		default:
			t.Errorf("unexpected request %s", r.URL)
			return &http.Response{StatusCode: 403, Body: http.NoBody}
		}
		return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(body)), ContentLength: int64(len(body))}
	})

	server := t.TempDir()
	compareWrite(t, filepath.Join(server, "core.jar"), core)
	fixture829(t, dir, "Working", "1.21.1", "net.fabricmc.fabric-loader", "0.16.14", "")
	game := filepath.Join(dir, "Working", "minecraft")
	compareWrite(t, filepath.Join(game, "mods", "core.jar"), core)
	compareWrite(t, filepath.Join(game, "mods", "secret-map.jar"), sodium)
	compareWrite(t, filepath.Join(game, "config", "private.txt"), []byte("secret"))
	configPath := filepath.Join(game, "config", "sodium-options.json")
	const settings = `{"performance":{"use_entity_culling":true}}`
	compareWrite(t, configPath, []byte(`{"performance":{"use_entity_culling":true,"key":"secret"},"token":"secret"}`))

	svc, err := Start(t.TempDir(), "127.0.0.1:0", "")
	if err != nil {
		t.Fatal(err)
	}
	defer svc.Close()
	users := people(t, svc.Code)
	h, g := users[0], users[1]
	friends(t, h, g, "alex", "sam")
	r := Room{Session: "demo", Game: "Minecraft", Version: "1.21.1", Loader: "fabric", LoaderVersion: "0.16.14", Pack: "Friends pack", Address: "192.168.1.2:25565"}
	r.SetCustomMods(server)
	room, poll := Room{Session: r.Session}, Request{Op: "poll"}
	wait := func(s Screen) Screen {
		t.Helper()
		for until := time.Now().Add(20 * time.Second); s.SyncHost != nil && s.SyncHost.State == "checking" && time.Now().Before(until); {
			time.Sleep(10 * time.Millisecond)
			s = must(t, h, poll, r)
		}
		if s.SyncHost == nil {
			t.Fatal("no check")
		}
		return s
	}

	list := must(t, h, Request{Op: "syncProfiles", Room: room}, r)
	if len(list.Profiles) != 1 {
		t.Fatal(list.Profiles)
	}
	prepare := Request{Op: "prepareSync", Name: list.Profiles[0].ID, Room: room}
	s := wait(must(t, h, prepare, r))
	if s.SyncHost.State != "additions" || len(s.SyncHost.Additions) != 1 || s.SyncHost.Additions[0].Name != "sodium.jar" {
		t.Fatalf("%+v", s.SyncHost)
	}
	if s.SyncPolicyVersion != 2 || !s.SupportsConfigs || len(s.SyncHost.Configs) != 1 || s.SyncHost.Configs[0].JSON != settings {
		t.Fatal("config preview", s.SyncHost)
	}
	invite := Request{Op: "invite", Target: "sam", Room: Room{Session: r.Session, Relay: true}, SyncApproval: s.SyncHost.Approval}
	if _, err := h.Handle(invite, []Room{r}); err == nil {
		t.Fatal("invited before the additions were reviewed")
	}
	pick := Request{Op: "selectSync", SyncConfigs: []string{"sodium-options.json"}, SyncApproval: "expired", SyncAdditions: []string{s.SyncHost.Additions[0].ID}}
	if _, err := h.Handle(pick, []Room{r}); err == nil {
		t.Fatal("accepted a stale review")
	}
	pick.SyncApproval = s.SyncHost.Approval
	s = must(t, h, pick, r)
	if s.SyncHost.State != "review" || s.SyncHost.Added != 1 || len(s.SyncHost.Configs) != 1 || s.SyncHost.Required != 1 || s.SyncHost.Optional != 1 || s.SyncHost.Approval == pick.SyncApproval {
		t.Fatalf("%+v", s.SyncHost)
	}
	// Before sharing, the host can go back and choose again.
	if back := must(t, h, Request{Op: "cancelSync"}, r); !s.SyncHost.Editable || back.SyncHost != nil {
		t.Fatal("could not start over")
	}
	s = wait(must(t, h, prepare, r))
	pick.SyncApproval = s.SyncHost.Approval
	s = must(t, h, pick, r)
	invite.SyncApproval = s.SyncHost.Approval
	s = must(t, h, invite, r)
	if len(s.Invites) != 1 || s.Invites[0].CustomDigest == "" || s.SyncHost.Editable {
		t.Fatal("no custom invitation")
	}
	manifest := h.syncHost.manifest
	compareWrite(t, configPath, []byte(`{"performance":{"use_entity_culling":false}}`))
	s = must(t, h, poll, r)
	if len(s.Invites) != 1 || s.SyncHost == nil || s.SyncHost.State != "review" || len(s.SyncHost.Configs) != 1 || s.SyncHost.Configs[0].JSON != settings || h.syncHost.manifest != manifest {
		t.Fatal("settings edit changed live friend invite", s.SyncHost)
	}
	must(t, g, Request{Op: "join", ID: s.Invites[0].ID})
	raw, _ := json.Marshal(must(t, g, poll))
	if bytes.Contains(raw, []byte("secret")) || bytes.Contains(raw, []byte("Working")) || bytes.Contains(raw, []byte(dir)) {
		t.Fatal("host profile details reached the guest")
	}

	guest := must(t, g, Request{Op: "reviewPack", ID: s.Invites[0].ID})
	for until := time.Now().Add(10 * time.Second); guest.PackJob != nil && guest.PackJob.State == "checking" && time.Now().Before(until); {
		time.Sleep(10 * time.Millisecond)
		guest = must(t, g, poll)
	}
	if guest.PackJob == nil || guest.PackJob.State != "review" || len(guest.PackJob.Configs) != 1 || guest.PackJob.Configs[0].JSON != settings {
		t.Fatal("guest preview", guest.PackJob)
	}
	plan, err := planClientPack(r.Version, g.pack.info)
	if err != nil || string(plan["minecraft/config/sodium-options.json"].data) != settings {
		t.Fatal("unexpected config", err)
	}
	h.Close()
	h = &Client{Home: h.Home}
	defer h.Close()
	s = wait(must(t, h, poll, r))
	if s.SyncHost.State != "review" || s.SyncHost.Added != 1 || len(s.SyncHost.Configs) != 1 || s.SyncHost.Configs[0].JSON != settings || len(s.Invites) != 1 {
		t.Fatalf("lost the reviewed additions: %+v", s.SyncHost)
	}
	if err := os.Remove(filepath.Join(game, "mods", "secret-map.jar")); err != nil {
		t.Fatal(err)
	}
	if s = must(t, h, poll, r); s.SyncHost.State != "failed" || len(s.Invites) != 0 {
		t.Fatalf("kept a stale invitation: %+v", s.SyncHost)
	}
}
