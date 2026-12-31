package social

import (
	"archive/zip"
	"bytes"
	"crypto/sha1"
	"crypto/sha512"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

const flowCurseKey = "synthetic-key-for-tests"

func TestManualProfileConsent(t *testing.T) {
	r := Room{Game: "Minecraft", Version: "1.21.1", Loader: "fabric", LoaderVersion: "0.16.14", Session: "demo", Address: "192.168.1.2:25565"}
	r.SetCustomMods(t.TempDir())
	job := &hostScan{room: r, cancel: func() { t.Error("discarded existing scan") }, status: SyncStatus{Session: "demo", State: "failed"}}
	c := Client{syncHost: job, CurseKey: func() string { t.Error("unexpected credential read"); return flowCurseKey }}
	reject := func(profile string) {
		t.Helper()
		if err := c.beginScan([]Room{r}, r.Session, profile, true); err == nil || c.syncHost != job {
			t.Fatal("accepted invalid provider request")
		}
	}
	reject("")
	c.Companion = true
	reject("prism")
	c.Companion = false
	job.shared = true
	reject("prism")
	job.shared = false
	job.status.State = "additions"
	reject("prism")
	job.status.State = "failed"
	c.CurseKey = func() string { return "" }
	reject("prism")
}

// cursePrint is CurseForge's published fingerprint, written independently of
// the scanner.
func cursePrint(b []byte) uint32 {
	const m = 0x5bd1e995
	var p []byte
	for _, c := range b {
		if c != 9 && c != 10 && c != 13 && c != 32 {
			p = append(p, c)
		}
	}
	h := uint32(len(p)) ^ 1
	for ; len(p) >= 4; p = p[4:] {
		k := binary.LittleEndian.Uint32(p) * m
		h = h*m ^ (k^k>>24)*m
	}
	if len(p) > 0 {
		var k uint32
		for i, c := range p {
			k |= uint32(c) << (8 * i)
		}
		h = (h ^ k) * m
	}
	h = (h ^ h>>13) * m
	return h ^ h>>15
}

// manualWeb answers as Modrinth and CurseForge. It has no route for a
// CurseForge file, so any attempt to download one fails the test.
type manualWeb struct {
	t        *testing.T
	versions map[string]string
	projects map[string]string
	files    map[string][]byte
	releases []map[string]any
	owners   []map[string]any
}

func (w *manualWeb) jar(name string) []byte {
	var b bytes.Buffer
	z := zip.NewWriter(&b)
	f, _ := z.Create(name + ".class")
	io.WriteString(f, name)
	z.Close()
	return b.Bytes()
}

func (w *manualWeb) modrinth(id, name, side string) []byte {
	b := w.jar(name)
	hash, link := fmt.Sprintf("%x", sha512.Sum512(b)), "/data/"+id+"/versions/"+id+"/"+name+".jar"
	w.versions[hash] = fmt.Sprintf(`{"id":"%s","project_id":"%s","status":"listed","game_versions":["1.21.1"],"loaders":["fabric"],"files":[{"filename":"%s.jar","url":"https://cdn.modrinth.com%s","size":%d,"hashes":{"sha512":"%s","sha1":"%x"}}]}`, id, id, name, link, len(b), hash, sha1.Sum(b))
	w.projects[id] = fmt.Sprintf(`{"id":"%s","status":"approved","project_type":"mod","client_side":"%s"}`, id, side)
	w.files[link] = b
	return b
}

func (w *manualWeb) curse(project, file int, slug string) []byte {
	b := w.jar(slug)
	w.releases = append(w.releases, map[string]any{"id": file, "modId": project, "gameId": 432, "fileLength": len(b), "fileStatus": 4, "fileFingerprint": cursePrint(b),
		"fileName": slug + ".jar", "isAvailable": true, "gameVersions": []string{"1.21.1", "Fabric"}, "hashes": []map[string]any{{"algo": 1, "value": fmt.Sprintf("%x", sha1.Sum(b))}}})
	w.owners = append(w.owners, map[string]any{"id": project, "gameId": 432, "classId": 6, "status": 4, "slug": slug, "isAvailable": true, "allowModDistribution": false})
	return b
}

func (w *manualWeb) answer(r *http.Request) *http.Response {
	var raw []byte
	if r.Body != nil {
		raw, _ = io.ReadAll(r.Body)
	}
	if bytes.Contains(raw, []byte("secret")) || bytes.Contains(raw, []byte(".jar")) {
		w.t.Error("sent a local name")
	}
	if key := r.Header.Get("x-api-key"); (r.URL.Host == "api.curseforge.com") != (key == flowCurseKey) || r.URL.Host != "api.curseforge.com" && key != "" {
		w.t.Error("wrong key for", r.URL.Host)
	}
	var asked struct {
		Fingerprints []uint32
		ModIds       []int
	}
	json.Unmarshal(raw, &asked)
	var body []byte
	switch r.URL.Host + r.URL.Path {
	case "api.modrinth.com/v2/version_files":
		found := map[string]json.RawMessage{}
		for hash, v := range w.versions {
			if bytes.Contains(raw, []byte(hash)) {
				found[hash] = json.RawMessage(v)
			}
		}
		body, _ = json.Marshal(found)
	case "api.modrinth.com/v2/projects":
		found := []json.RawMessage{}
		for id, p := range w.projects {
			if strings.Contains(r.URL.Query().Get("ids"), id) {
				found = append(found, json.RawMessage(p))
			}
		}
		body, _ = json.Marshal(found)
	case "api.curseforge.com/v1/fingerprints/432":
		rows := []map[string]any{}
		for _, f := range w.releases {
			if slices.Contains(asked.Fingerprints, f["fileFingerprint"].(uint32)) {
				rows = append(rows, map[string]any{"id": f["modId"], "file": f})
			}
		}
		body, _ = json.Marshal(map[string]any{"data": map[string]any{"exactMatches": rows}})
	case "api.curseforge.com/v1/mods":
		rows := []map[string]any{}
		for _, p := range w.owners {
			if slices.Contains(asked.ModIds, p["id"].(int)) {
				rows = append(rows, p)
			}
		}
		body, _ = json.Marshal(map[string]any{"data": rows})
	default:
		if body = w.files[r.URL.Path]; r.URL.Host != "cdn.modrinth.com" || body == nil {
			w.t.Errorf("unexpected request %s", r.URL)
			return &http.Response{StatusCode: 403, Body: http.NoBody}
		}
	}
	return &http.Response{StatusCode: 200, Body: io.NopCloser(bytes.NewReader(body)), ContentLength: int64(len(body))}
}

// Real TLS community. The host reaches manual sharing the way the page does,
// and the guest installs the bytes they saved by hand.
func TestManualInvitationFlow(t *testing.T) {
	for _, setup := range []string{"mixed", "missing-client-dependency", "manual-only", "manual-client-only"} {
		t.Run(setup, func(t *testing.T) {
			only, needed := setup == "manual-only", setup == "missing-client-dependency"
			clientOnly := setup == "manual-client-only"
			dir := comparisonHome(t)
			web := &manualWeb{t: t, versions: map[string]string{}, projects: map[string]string{}, files: map[string][]byte{}}
			old := http.DefaultTransport
			http.DefaultTransport = packTestSource(web.answer)
			defer func() { http.DefaultTransport = old }()

			server, downloads := t.TempDir(), t.TempDir()
			want := map[string][]byte{}
			var byHand [][]byte
			if !clientOnly {
				restricted := web.curse(7, 5002, "restricted-mod")
				compareWrite(t, filepath.Join(server, "restricted.jar"), restricted)
				want["mods/restricted-mod-5002.jar"] = restricted
				byHand = append(byHand, restricted)
			}
			game := filepath.Join(dir, "Working", "minecraft")
			const settings = `{"performance":{"use_entity_culling":true}}`
			if !only {
				core, sodium, zoom := web.modrinth("CCCCCCCC", "core", "required"), web.modrinth("AANobbMI", "sodium", "optional"), web.curse(8, 6001, "zoom")
				if needed {
					hash := fmt.Sprintf("%x", sha512.Sum512(core))
					web.versions[hash] = strings.Replace(web.versions[hash], `"files":`, `"dependencies":[{"dependency_type":"required","project_id":"AANobbMI"}],"files":`, 1)
				}
				compareWrite(t, filepath.Join(server, "core.jar"), core)
				fixture829(t, dir, "Working", "1.21.1", "net.fabricmc.fabric-loader", "0.16.14", "")
				if !clientOnly {
					compareWrite(t, filepath.Join(game, "mods", "restricted.jar"), byHand[0])
				}
				for name, b := range map[string][]byte{"core.jar": core, "secret-map.jar": sodium, "secret-zoom.jar": zoom, "secret-own.jar": web.jar("own")} {
					compareWrite(t, filepath.Join(game, "mods", name), b)
				}
				compareWrite(t, filepath.Join(game, "config", "sodium-options.json"), []byte(`{"performance":{"use_entity_culling":true,"key":"secret"},"token":"secret"}`))
				want["mods/core.jar"], want["mods/sodium.jar"], want["mods/zoom-6001.jar"], want["config/sodium-options.json"] = core, sodium, zoom, []byte(settings)
				byHand = append(byHand, zoom)
			}

			svc, err := Start(t.TempDir(), "127.0.0.1:0", "")
			if err != nil {
				t.Fatal(err)
			}
			defer svc.Close()
			users := people(t, svc.Code)
			h, g := users[0], users[1]
			friends(t, h, g, "alex", "sam")
			h.CurseKey, g.downloads = func() string { return flowCurseKey }, downloads
			r := Room{Session: "demo", Game: "Minecraft", Version: "1.21.1", Loader: "fabric", LoaderVersion: "0.16.14", Pack: "Friends pack", Address: "192.168.1.2:25565"}
			r.SetCustomMods(server)
			room, poll := Room{Session: r.Session}, Request{Op: "poll"}
			host := func(q Request, state string) *SyncStatus {
				t.Helper()
				s := must(t, h, q, r)
				for until := time.Now().Add(20 * time.Second); s.SyncHost != nil && s.SyncHost.State == "checking" && time.Now().Before(until); {
					time.Sleep(10 * time.Millisecond)
					s = must(t, h, poll, r)
				}
				if s.SyncHost == nil || s.SyncHost.State != state {
					t.Fatalf("%s: %+v, want %s", q.Op, s.SyncHost, state)
				}
				return s.SyncHost
			}
			guest := func(q Request) *PackProgress {
				t.Helper()
				s := must(t, g, q)
				for until := time.Now().Add(20 * time.Second); s.PackJob != nil && s.PackJob.State == "checking" && time.Now().Before(until); {
					time.Sleep(10 * time.Millisecond)
					s = must(t, g, poll)
				}
				if s.PackJob == nil || s.PackJob.State != "review" {
					t.Fatalf("%s: %+v", q.Op, s.PackJob)
				}
				return s.PackJob
			}

			if !clientOnly {
				if s := host(Request{Op: "prepareSync", Room: room}, "failed"); s.CanManual {
					t.Fatal("offered manual sharing before a CurseForge check")
				}
				if s := host(Request{Op: "inspectCurse", Room: room}, "failed"); !s.CanManual || !s.CurseAvailable || s.ManualNeedsProfile != needed {
					t.Fatalf("no manual offer: %+v", s)
				}
				if needed {
					if _, err := h.Handle(Request{Op: "prepareManual", Room: room}, []Room{r}); err == nil {
						t.Fatal("offered incomplete setup without a profile")
					}
				}
			}
			var ready *SyncStatus
			if only {
				ready = host(Request{Op: "prepareManual", Room: room}, "review")
			} else {
				list := must(t, h, Request{Op: "syncProfiles", Room: room}, r)
				if len(list.Profiles) != 1 || !list.CurseAvailable {
					t.Fatal(list.Profiles, list.CurseAvailable)
				}
				prepare := Request{Op: "prepareManual", Name: list.Profiles[0].ID, Room: room}
				if clientOnly {
					prepare.Op = "prepareSync"
					h.CurseKey = func() string { t.Error("read key without consent"); return flowCurseKey }
					plain := host(prepare, "additions")
					for _, m := range plain.Additions {
						if m.Manual || m.Name == "secret-zoom.jar" && m.ID != "" {
							t.Fatal("offered manual file before consent", m)
						}
					}
					must(t, h, Request{Op: "cancelSync"}, r)
					prepare.UseCurse = true
					h.CurseKey = func() string { return "" }
					if _, err := h.Handle(prepare, []Room{r}); err == nil || !strings.Contains(err.Error(), "API key") || h.syncHost != nil {
						t.Fatal("started a CurseForge check without a saved key", err)
					}
					h.CurseKey = func() string { return flowCurseKey }
				}
				s := host(prepare, "additions")
				pick := Request{Op: "selectSync", SyncApproval: s.Approval, SyncConfigs: []string{"sodium-options.json"}}
				for _, m := range s.Additions {
					if m.ID != "" {
						pick.SyncAdditions = append(pick.SyncAdditions, m.ID)
					}
					if m.Needed != (needed && m.Name == "sodium.jar") || m.Manual != (m.Name == "zoom-6001.jar") || (m.ID == "") != (m.Name == "secret-own.jar") {
						t.Fatalf("wrong addition %+v", m)
					}
				}
				if len(s.Additions) != 3 || len(s.Configs) != 1 {
					t.Fatalf("%+v", s)
				}
				if needed {
					if _, err := h.Handle(Request{Op: "selectSync", SyncApproval: s.Approval}, []Room{r}); err == nil || !strings.Contains(err.Error(), "dependency") {
						t.Fatal("omitted required client addition", err)
					}
				}
				ready = host(pick, "review")
				if ready.Added != 2 || ready.Required != 1 || ready.Optional != 1 || len(ready.Configs) != 1 {
					t.Fatalf("%+v", ready)
				}
			}
			if len(ready.Manual) != len(byHand) {
				t.Fatalf("host summary %+v", ready.Manual)
			}
			s := must(t, h, Request{Op: "invite", Target: "sam", Room: Room{Session: r.Session, Relay: true}, SyncApproval: ready.Approval}, r)
			if len(s.Invites) != 1 || s.Invites[0].CustomDigest == "" {
				t.Fatal("no custom invitation")
			}
			id := s.Invites[0].ID
			if !only {
				compareWrite(t, filepath.Join(game, "config", "sodium-options.json"), []byte(`{"performance":{"use_entity_culling":false}}`))
				if live := must(t, h, poll, r); len(live.Invites) != 1 || live.Invites[0].ID != id {
					t.Fatal("editing the host's settings revoked the reviewed manual pack")
				}
			}
			must(t, g, Request{Op: "join", ID: id})

			job := guest(Request{Op: "reviewPack", ID: id})
			raw, _ := json.Marshal(job)
			if bytes.Contains(raw, []byte("secret")) || bytes.Contains(raw, []byte("Working")) || bytes.Contains(raw, []byte(flowCurseKey)) {
				t.Fatal("host details reached the guest")
			}
			if job.Approval != "" || len(job.Manual) != len(byHand) || job.CurseAvailable {
				t.Fatalf("%+v", job)
			}
			for i, b := range byHand {
				compareWrite(t, filepath.Join(downloads, fmt.Sprintf("saved (%d).jar", i)), b)
			}
			for _, m := range job.Manual {
				if job.Approval != "" {
					t.Fatal("approved before every file was checked")
				}
				job = guest(Request{Op: "supplyPack", ID: id, Name: m.ID, Key: job.ManualKey})
				if job.ManualNote != "" {
					t.Fatal(job.ManualNote)
				}
			}
			if job.Approval == "" {
				t.Fatal("no approval with every file ready")
			}
			if _, err := g.Handle(Request{Op: "installPack", ID: id, Key: job.Approval}, nil); err == nil || err.Error() != manualConsent.Error() {
				t.Fatal("installed without consent", err)
			}
			// Install without starting a player's Prism process.
			profile, err := installClientPackWithRetry(t.Context(), packHTTP(t.Context()), dir, r.Version, g.pack.info, nil, g.Home)
			if err != nil {
				t.Fatal(err)
			}
			for name, b := range want {
				if got, err := os.ReadFile(filepath.Join(dir, profile, "minecraft", filepath.FromSlash(name))); err != nil || !bytes.Equal(got, b) {
					t.Fatal("wrong installed file", name, err)
				}
			}
			if mods, err := os.ReadDir(filepath.Join(dir, profile, "minecraft", "mods")); err != nil || len(mods) != len(want)-len(ready.Configs) {
				t.Fatal("unexpected mods", mods, err)
			}

			// A restart needs neither the key nor a provider.
			h.Close()
			h = &Client{Home: h.Home}
			defer h.Close()
			again := host(poll, "review")
			if again.Added != ready.Added || len(again.Manual) != len(ready.Manual) || len(again.Configs) != len(ready.Configs) || len(must(t, h, poll, r).Invites) != 1 {
				t.Fatalf("lost the reviewed pack: %+v", again)
			}
			if only {
				err = os.Remove(filepath.Join(server, "restricted.jar"))
			} else {
				err = os.Remove(filepath.Join(game, "mods", "secret-zoom.jar"))
			}
			if err != nil {
				t.Fatal(err)
			}
			if s := must(t, h, poll, r); s.SyncHost.State != "failed" || len(s.Invites) != 0 {
				t.Fatalf("kept a stale invitation: %+v", s.SyncHost)
			}
		})
	}
}
