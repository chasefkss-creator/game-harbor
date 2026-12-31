package customsync

import (
	"crypto/sha1"
	"crypto/sha512"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

type profileLab struct {
	t               *testing.T
	fake            *resolveFake
	server, profile string
}

func newProfileLab(t *testing.T) *profileLab {
	base := t.TempDir()
	lab := &profileLab{t, &resolveFake{t: t, versions: map[string]map[string]any{}, projects: map[string]map[string]any{}}, filepath.Join(base, "server"), filepath.Join(base, "client")}
	lab.add("core", "required", lab.server, lab.profile)
	return lab
}

// add publishes a mod and copies its JAR into each folder. Its IDs derive from
// the name so dependencies can refer to them.
func (l *profileLab) add(name, side string, dirs ...string) map[string]any {
	b := scanFixture(l.t, name+".class")
	for _, dir := range dirs {
		scanWrite(l.t, dir, "local-"+name+".jar", b)
	}
	project := fmt.Sprintf("%-8s", name)
	project = strings.ReplaceAll(project[:8], " ", "0")
	hash := fmt.Sprintf("%x", sha512.Sum512(b))
	file := name + ".jar"
	v := map[string]any{"id": project, "project_id": project, "status": "listed", "game_versions": []string{"1.21.1"}, "loaders": []string{"fabric"},
		"files": []map[string]any{{"filename": file, "url": "https://cdn.modrinth.com/data/" + project + "/versions/" + project + "/" + file, "size": len(b),
			"hashes": map[string]string{"sha512": hash, "sha1": fmt.Sprintf("%x", sha1.Sum(b))}}}}
	l.fake.versions[hash] = v
	l.fake.projects[project] = map[string]any{"id": project, "project_type": "mod", "status": "approved", "client_side": side}
	return v
}

func (l *profileLab) prepare() (*ProfileReview, error) {
	return PrepareProfile(l.t.Context(), &http.Client{Transport: l.fake}, l.server, l.profile, "1.21.1", "0.16.14")
}

func (l *profileLab) review() (*ProfileReview, map[string]ProfileMod) {
	l.t.Helper()
	r, err := l.prepare()
	if err != nil {
		l.t.Fatal(err)
	}
	mods := map[string]ProfileMod{}
	for _, m := range r.Mods() {
		mods[m.Name] = m
	}
	return r, mods
}

func TestProfileAdditionsNeedSelection(t *testing.T) {
	lab := newProfileLab(t)
	lab.add("ledger", "unsupported", lab.server)
	lab.add("minimap", "optional", lab.profile)
	lab.add("strange", "unknown", lab.profile)
	scanWrite(t, lab.profile, "homemade.jar", scanFixture(t, "private.class"))
	r, mods := lab.review()
	if len(mods) != 3 || mods["minimap.jar"].ID == "" || mods["minimap.jar"].Needed || mods["strange.jar"].ID != "" || mods["homemade.jar"].ID != "" || mods["homemade.jar"].Note == "" {
		t.Fatalf("%+v", mods)
	}

	plain, stamp, err := r.Select(nil)
	if err != nil || stamp != nil || !stamp.Current() || plain.Required != 1 || plain.Optional != 0 || plain.ServerOnly != 1 {
		t.Fatal(err, plain.Required, plain.Optional)
	}
	same, err := Prepare(t.Context(), &http.Client{Transport: lab.fake}, lab.server, "1.21.1", "0.16.14")
	if err != nil || same.Manifest != plain.Manifest || same.Snapshot.Inventory() != plain.Snapshot.Inventory() {
		t.Fatal("no additions must equal the server-only check", err)
	}

	id := mods["minimap.jar"].ID
	pack, stamp, err := r.Select([]string{id})
	if err != nil || pack.Optional != 1 || len(stamp.Added()) != 1 || pack.Manifest == plain.Manifest || pack.Snapshot.Inventory() != plain.Snapshot.Inventory() {
		t.Fatal(err)
	}
	// Guests resolve the additions with the unchanged review path.
	digest, err := Digest("1.21.1", "0.16.14", pack.Manifest)
	if err != nil {
		t.Fatal(err)
	}
	if info, err := Review(t.Context(), &http.Client{Transport: lab.fake}, "1.21.1", "0.16.14", pack.Manifest, digest); err != nil || len(info.Files) != 2 {
		t.Fatal(err)
	}
	for _, ids := range [][]string{{""}, {"99"}, {id, id}, {"local-homemade.jar"}} {
		if _, _, err := r.Select(ids); err == nil {
			t.Fatal("accepted", ids)
		}
	}
}

func TestProfileSuppliesDependency(t *testing.T) {
	lab := newProfileLab(t)
	core := lab.add("core", "required")
	core["dependencies"] = []map[string]any{{"dependency_type": "required", "project_id": "library0"}}
	lab.add("library", "required", lab.profile)
	if _, err := Prepare(t.Context(), &http.Client{Transport: lab.fake}, lab.server, "1.21.1", "0.16.14"); err == nil {
		t.Fatal("expected missing dependency")
	}
	r, mods := lab.review()
	need := mods["library.jar"]
	if !need.Needed || need.ID == "" {
		t.Fatalf("%+v", mods)
	}
	if _, _, err := r.Select(nil); err == nil || !strings.Contains(err.Error(), "dependency") {
		t.Fatal(err)
	}
	if pack, _, err := r.Select([]string{need.ID}); err != nil || pack.Required != 2 {
		t.Fatal(err)
	}
}

func TestProfileVersionConflict(t *testing.T) {
	lab := newProfileLab(t)
	v := lab.add("newcore", "required", lab.profile)
	v["project_id"] = "core0000"
	_, mods := lab.review()
	if m := mods["newcore.jar"]; m.ID != "" || !strings.Contains(m.Note, "different version") {
		t.Fatalf("%+v", mods)
	}
}

func TestProfileChanges(t *testing.T) {
	lab := newProfileLab(t)
	lab.add("minimap", "optional", lab.profile)
	r, mods := lab.review()
	ids := []string{mods["minimap.jar"].ID}
	pack, stamp, err := r.Select(ids)
	if err != nil {
		t.Fatal(err)
	}
	// An unrelated personal mod needs a new review before selection, but does
	// not invalidate an approved pack.
	scanWrite(t, lab.profile, "extra.jar", scanFixture(t, "extra.class"))
	if r.Current() || !stamp.Current() {
		t.Fatal("wrong scope")
	}
	if _, _, err := r.Select(ids); err == nil {
		t.Fatal("selected from a stale review")
	}
	restore := func() (*ProfileStamp, error) {
		return RestoreProfile(t.Context(), lab.profile, "1.21.1", "0.16.14", pack.Manifest, stamp.Added())
	}
	if again, err := restore(); err != nil || !again.Current() || len(again.Added()) != 1 {
		t.Fatal(err)
	}
	if err := os.Remove(filepath.Join(lab.profile, "local-minimap.jar")); err != nil {
		t.Fatal(err)
	}
	if stamp.Current() {
		t.Fatal("missed removed addition")
	}
	if _, err := restore(); err == nil {
		t.Fatal("restored without the approved file")
	}
}

func TestProfileChangeDuringLookup(t *testing.T) {
	lab := newProfileLab(t)
	lab.add("minimap", "optional", lab.profile)
	lab.fake.respond = func(*http.Request) *http.Response {
		scanWrite(t, lab.profile, "late.jar", scanFixture(t, "late.class"))
		return nil
	}
	if r, err := lab.prepare(); err == nil || r != nil {
		t.Fatal("mixed two profile states")
	}
}

func TestProfileFolderRejected(t *testing.T) {
	lab := newProfileLab(t)
	scanWrite(t, lab.profile, "mod.jar.part", []byte("partial"))
	if _, err := lab.prepare(); err != profileFolder {
		t.Fatal(err)
	}
	if lab.fake.requests != 0 {
		t.Fatal("contacted Modrinth before local checks passed")
	}
}
