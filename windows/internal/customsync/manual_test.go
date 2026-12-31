package customsync

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"testing"

	"gameharbor.local/pack-helper/packcheck"
)

type manualTransport func(*http.Request) (*http.Response, error)

func (f manualTransport) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func manualPack(t *testing.T) (*inspectFake, string, Export) {
	t.Helper()
	fake, dir := inspectFixture(t, 3)
	for i, f := range fake.files {
		row := fake.modrinth.versions[f.SHA512]["files"].([]map[string]any)[1]
		row["url"] = fmt.Sprintf("https://cdn.modrinth.com/data/P%07d/versions/V%07d/mod-%d.jar", i, i, i)
	}
	fake.miss(2)
	fake.projects[2]["allowModDistribution"] = false
	pack, err := PrepareManualFor(t.Context(), &http.Client{Transport: fake}, dir, "1.21.1", "fabric", "0.16.14", testCurseKey)
	if err != nil {
		t.Fatal(err)
	}
	return fake, dir, pack
}

func TestManualPackRoundTrip(t *testing.T) {
	fake, _, pack := manualPack(t)
	if !ManualDownloads(pack.Manifest) || len(pack.Manual) != 1 || pack.Archive != nil || pack.Code != "" || !pack.Snapshot.Current() || pack.Snapshot.Inventory() != inventory(fake.files) {
		t.Fatalf("unexpected pack %+v", pack)
	}
	digest, err := DigestFor("1.21.1", "fabric", "0.16.14", pack.Manifest)
	if err != nil {
		t.Fatal(err)
	}
	info, err := ReviewFor(t.Context(), &http.Client{Transport: fake}, "1.21.1", "fabric", "0.16.14", pack.Manifest, digest)
	if err != nil {
		t.Fatal(err)
	}
	if len(info.Files) != 2 || len(info.Manual) != 1 {
		t.Fatalf("unexpected review %+v", info)
	}
	m := info.Manual[0]
	if m.Page != "https://www.curseforge.com/minecraft/mc-mods/mod-2/files/5002" || m.Entry.Path != "mods/mod-2-5002.jar" || len(m.Entry.Downloads) != 0 ||
		m.Entry.Hashes.SHA512 != fake.files[2].SHA512 || m.Entry.Hashes.SHA1 != fake.files[2].SHA1 || m.Entry.Size != fake.files[2].Size {
		t.Fatalf("wrong manual file %+v", m)
	}

	// Dropping the manual part must not verify against the approved digest.
	automatic, extra, _ := strings.Cut(pack.Manifest, ".")
	if got, err := DigestFor("1.21.1", "fabric", "0.16.14", automatic); err != nil || got == digest {
		t.Fatal("manual files are not bound to the digest", err)
	}
	if got, err := DigestFor("1.21.1", "fabric", "0.16.14", "."+extra); err != nil || got == digest {
		t.Fatal("Modrinth files are not bound to the digest", err)
	}
	for _, bad := range []string{automatic + ".", ".", ".." + extra, pack.Manifest + ".", pack.Manifest + "A", automatic + "." + extra[:len(extra)-4], automatic + "." + extra + "\n"} {
		if _, err := DigestFor("1.21.1", "fabric", "0.16.14", bad); err == nil {
			t.Fatal("accepted a changed manifest")
		}
	}
}

func TestManualOnlyPack(t *testing.T) {
	fake, dir := inspectFixture(t, 3)
	fake.miss(0)
	fake.miss(1)
	fake.modrinth.projects["P0000002"]["client_side"] = "unsupported"
	client := &http.Client{Transport: fake}
	pack, err := PrepareManualFor(t.Context(), client, dir, "1.21.1", "fabric", "0.16.14", testCurseKey)
	if err != nil {
		t.Fatal(err)
	}
	if !ManualOnly(pack.Manifest) || len(pack.Manual) != 2 || pack.ServerOnly != 1 || pack.Archive != nil || pack.Code != "" {
		t.Fatalf("unexpected pack %+v", pack)
	}
	digest, err := DigestFor("1.21.1", "fabric", "0.16.14", pack.Manifest)
	if err != nil {
		t.Fatal(err)
	}
	before := fake.modrinth.requests
	info, err := ReviewFor(t.Context(), client, "1.21.1", "fabric", "0.16.14", pack.Manifest, digest)
	if err != nil || len(info.Files) != 0 || len(info.Manual) != 2 || len(info.Data) == 0 || fake.modrinth.requests != before {
		t.Fatal("review", err)
	}
	// Settings need a mod that the guest can identify on Modrinth.
	bad := pack.Manifest + configPrefix + "010000000000"
	if digest, err = DigestFor("1.21.1", "fabric", "0.16.14", bad); err != nil {
		t.Fatal(err)
	}
	if _, err := ReviewFor(t.Context(), client, "1.21.1", "fabric", "0.16.14", bad, digest); err == nil {
		t.Fatal("accepted settings without their mod")
	}
}

func TestManualManifestRejectsUnsafeRecords(t *testing.T) {
	good := manualFile{File: File{SHA512: strings.Repeat("a", 128), SHA1: strings.Repeat("b", 40), Size: 5}, project: 7, file: 9, slug: "demo"}
	if got, err := decodeManual(encodeManual([]manualFile{good})); err != nil || got[0].page() != good.page() {
		t.Fatal(err)
	}
	for name, change := range map[string]func(*manualFile){
		"slug":    func(m *manualFile) { m.slug = "../evil" },
		"empty":   func(m *manualFile) { m.slug = "" },
		"project": func(m *manualFile) { m.project = 0 },
		"file":    func(m *manualFile) { m.file = 0 },
		"size":    func(m *manualFile) { m.Size = 257 << 20 },
	} {
		bad := good
		change(&bad)
		if _, err := decodeManual(encodeManual([]manualFile{bad})); err == nil {
			t.Fatal("accepted", name)
		}
	}
	if _, err := decodeManual(encodeManual([]manualFile{good, good})); err == nil {
		t.Fatal("accepted a duplicate")
	}
}

func TestManualPackRefusesUnknownFiles(t *testing.T) {
	fake, dir := inspectFixture(t, 3)
	fake.miss(1)
	fake.miss(2)
	fake.releases[1]["hashes"] = nil // the publisher does not confirm these bytes
	client := &http.Client{Transport: fake}
	if _, err := PrepareManualFor(t.Context(), client, dir, "1.21.1", "fabric", "0.16.14", testCurseKey); err == nil || !strings.Contains(err.Error(), "mod-001.jar") {
		t.Fatal("shared an unknown file", err)
	}
	if _, err := PrepareManualFor(t.Context(), client, dir, "1.21.1", "fabric", "0.16.14", ""); err == nil {
		t.Fatal("prepared without a provider check")
	}
	fake.status = 500
	if _, err := PrepareManualFor(t.Context(), client, dir, "1.21.1", "fabric", "0.16.14", testCurseKey); err == nil {
		t.Fatal("treated an outage as a match")
	}
}

func TestManualProfileWithModrinthServer(t *testing.T) {
	fake, profile := inspectFixture(t, 7)
	server := t.TempDir()
	scanWrite(t, server, "core.jar", scanFixture(t, "Class0.class"))
	client := &http.Client{Transport: fake}
	for i, f := range fake.files {
		row := fake.modrinth.versions[f.SHA512]["files"].([]map[string]any)[1]
		row["url"] = fmt.Sprintf("https://cdn.modrinth.com/data/P%07d/versions/V%07d/mod-%d.jar", i, i, i)
		if i > 1 {
			fake.miss(i)
		}
	}
	// Only the last miss is an exact, usable release.
	fake.releases[2]["hashes"] = nil
	fake.releases[3]["gameVersions"] = []string{"1.21.1", "Forge"}
	fake.projects[4]["isAvailable"] = false
	fake.releases = append(fake.releases, fake.releases[5])
	if _, err := PrepareManualFor(t.Context(), client, server, "1.21.1", "fabric", "0.16.14", testCurseKey); err == nil || fake.calls != 0 {
		t.Fatal("server alone did not require manual downloads", err, fake.calls)
	}
	prepare := func() (*ProfileReview, error) {
		return PrepareManualProfileFor(t.Context(), client, server, profile, "1.21.1", "fabric", "0.16.14", testCurseKey)
	}
	r, err := prepare()
	if err != nil {
		t.Fatal(err)
	}
	mods := r.Mods()
	if len(fake.asked) != 1 || fake.asked[0] != 5 || len(mods) != 6 || !mods[5].Manual || mods[5].Needed || mods[5].ID == "" {
		t.Fatal(fake.asked, mods)
	}
	for i, m := range mods[1:5] {
		if m.ID != "" || m.Note == "" {
			t.Fatal("offered an unverified file", m)
		}
		if _, _, err := r.Select([]string{fmt.Sprint(i + 1)}); err == nil {
			t.Fatal("accepted a forged choice", m)
		}
	}
	plain, stamp, err := r.Select(nil)
	if err != nil || stamp != nil || ManualDownloads(plain.Manifest) || len(plain.Archive) == 0 {
		t.Fatal("manual lookup changed the default selection", err)
	}
	pack, stamp, err := r.Select([]string{mods[5].ID})
	if err != nil || len(stamp.Added()) != 1 || len(pack.Manual) != 1 || pack.Manual[0].File != 5006 ||
		pack.Manual[0].Entry.Hashes.SHA512 != fake.files[6].SHA512 || !strings.HasPrefix(pack.Manifest, plain.Manifest+".") {
		t.Fatal("wrong selected manual download", pack.Manual, err)
	}
	fake.status = 500
	if r, err := prepare(); err == nil || r != nil {
		t.Fatal("offered additions after an incomplete provider check")
	}
}

func TestVerifyManual(t *testing.T) {
	fake, _, pack := manualPack(t)
	source := manualTransport(func(r *http.Request) (*http.Response, error) {
		if r.URL.Path != "/v1/mods/files" {
			return fake.RoundTrip(r)
		}
		if r.Header.Get("x-api-key") != testCurseKey {
			t.Error("missing key")
		}
		var in struct{ FileIds []int64 }
		raw, _ := io.ReadAll(r.Body)
		if json.Unmarshal(raw, &in) != nil || len(in.FileIds) != 1 || in.FileIds[0] != 5002 {
			t.Error("unexpected lookup", string(raw))
		}
		raw, _ = json.Marshal(map[string]any{"data": []any{fake.releases[2]}})
		return resolveReply(200, string(raw)), nil
	})
	check := func(manual []packcheck.ManualFile) error {
		return VerifyManual(t.Context(), &http.Client{Transport: source}, testCurseKey, "1.21.1", "fabric", manual)
	}
	if err := check(pack.Manual); err != nil {
		t.Fatal(err)
	}
	for name, change := range map[string]func(*packcheck.ManualFile){
		"SHA-1":   func(m *packcheck.ManualFile) { m.Entry.Hashes.SHA1 = strings.Repeat("0", 40) },
		"size":    func(m *packcheck.ManualFile) { m.Entry.Size++ },
		"project": func(m *packcheck.ManualFile) { m.Project = 101 },
		"page":    func(m *packcheck.ManualFile) { m.Page = strings.Replace(m.Page, "mod-2", "other", 1) },
	} {
		bad := pack.Manual[0]
		change(&bad)
		if check([]packcheck.ManualFile{bad}) == nil {
			t.Fatal("accepted a different", name)
		}
	}
	fake.releases[2]["gameVersions"] = []string{"1.20.1", "Fabric"}
	if check(pack.Manual) == nil {
		t.Fatal("accepted another game version")
	}
}
