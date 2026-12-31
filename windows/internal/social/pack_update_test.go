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
	"path"
	"path/filepath"
	"reflect"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"gameharbor.local/pack-helper/packcheck"
)

type updateMod struct{ project, name, data string }

func updateInfo(t *testing.T, digest string, mods ...updateMod) *packcheck.ReviewInfo {
	t.Helper()
	r := customGuestInvite().Room
	p := &packcheck.ReviewInfo{Title: "Custom Fabric pack", Version: r.Version, Loader: r.Loader, LoaderVersion: r.LoaderVersion, Fabric: r.LoaderVersion, Digest: strings.Repeat(digest, 128)}
	for _, m := range mods {
		e := packcheck.Entry{Size: int64(len(m.data)), Path: "mods/" + m.name, Downloads: []string{"https://cdn.modrinth.com/data/" + m.project + "/versions/BBBBBBBB/" + m.name}}
		e.Hashes.SHA1 = fmt.Sprintf("%x", sha1.Sum([]byte(m.data)))
		e.Hashes.SHA512 = fmt.Sprintf("%x", sha512.Sum512([]byte(m.data)))
		p.Files = append(p.Files, e)
	}
	var b bytes.Buffer
	z := zip.NewWriter(&b)
	f, err := z.Create("modrinth.index.json")
	if err != nil {
		t.Fatal(err)
	}
	index := map[string]any{"game": "minecraft", "formatVersion": 1, "dependencies": map[string]string{"minecraft": r.Version, "fabric-loader": r.LoaderVersion}, "files": p.Files}
	if err := json.NewEncoder(f).Encode(index); err != nil {
		t.Fatal(err)
	}
	if err := z.Close(); err != nil {
		t.Fatal(err)
	}
	p.Data = b.Bytes()
	return p
}

type updateLab struct {
	home, instances string
	downloads       atomic.Int32
	first, second   *packcheck.ReviewInfo
}

func newUpdateLab(t *testing.T) *updateLab {
	t.Helper()
	l := &updateLab{instances: comparisonHome(t), home: t.TempDir()}
	before := []updateMod{{"SODIUM00", "sodium-1.jar", "sodium one"}, {"LITHIUM0", "lithium.jar", "lithium"}, {"OLDMOD00", "old.jar", "old"}}
	after := []updateMod{{"SODIUM00", "sodium-2.jar", "sodium two"}, {"LITHIUM0", "lithium.jar", "lithium"}, {"NEWMOD00", "new.jar", "new"}}
	l.first, l.second = updateInfo(t, "a", before...), updateInfo(t, "b", after...)
	files := map[string]string{}
	for _, m := range append(before, after...) {
		files[m.name] = m.data
	}
	old := http.DefaultTransport
	t.Cleanup(func() { http.DefaultTransport = old })
	http.DefaultTransport = packTestSource(func(r *http.Request) *http.Response {
		body, ok := files[path.Base(r.URL.Path)]
		if !ok || r.URL.Host != "cdn.modrinth.com" {
			t.Errorf("unexpected request %s", r.URL)
			return &http.Response{StatusCode: 403, Body: http.NoBody}
		}
		l.downloads.Add(1)
		return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(body)), ContentLength: int64(len(body))}
	})
	return l
}

func (l *updateLab) install(t *testing.T, scope string, info *packcheck.ReviewInfo) (string, int32) {
	t.Helper()
	i := customGuestInvite()
	i.CustomDigest = info.Digest
	p := &localPack{invite: i, scope: scope, info: info, status: PackProgress{ID: i.ID, State: "installing", Custom: true}}
	start := l.downloads.Load()
	p.install(t.Context(), l.instances, l.home)
	if p.status.State != "ready" {
		t.Fatal("install", p.status.State, p.status.Note)
	}
	return p.status.Profile, l.downloads.Load() - start
}

func (l *updateLab) review(t *testing.T, scope string, info *packcheck.ReviewInfo) PackProgress {
	t.Helper()
	var status PackProgress
	reviewUpdates(t.Context(), l.home, l.instances, scope, customGuestInvite().Room.Version, info, &status)
	return status
}

func TestCustomUpdateReviewAndReuse(t *testing.T) {
	l := newUpdateLab(t)
	const scope = "alex"
	if s := l.review(t, scope, l.first); s.Updates != nil || s.Reuse != 0 {
		t.Fatal("history without an install", s)
	}
	id, fetched := l.install(t, scope, l.first)
	if fetched != 3 {
		t.Fatal("first install", fetched)
	}
	s := l.review(t, scope, l.second)
	if len(s.Updates) != 1 || s.Reuse != 1 || s.ReuseBytes != int64(len("lithium")) {
		t.Fatal("update review", s.Updates, s.Reuse)
	}
	got := s.Updates[0]
	want := packUpdate{Profile: id, Runtime: "Minecraft 1.21.1 · fabric 0.16.14", At: got.At, Added: []string{"mods/new.jar"}, Removed: []string{"mods/old.jar"},
		Updated: []packChange{{"mods/sodium-1.jar", "mods/sodium-2.jar"}}, Same: 1}
	if got.At == 0 || !reflect.DeepEqual(got, want) {
		t.Fatalf("got %+v, want %+v", got, want)
	}
	// Other hosts, guests and signed-out reviews see no history. They still
	// reuse bytes, which names nobody.
	for _, other := range []string{"robin", guestScope, ""} {
		if s := l.review(t, other, l.second); s.Updates != nil || s.Reuse != 1 {
			t.Fatal("history crossed scopes", other, s)
		}
	}
	next, fetched := l.install(t, scope, l.second)
	if next == id || fetched != 2 {
		t.Fatal("unchanged mod downloaded again", next, fetched)
	}
	for name, data := range map[string]string{"sodium-1.jar": "sodium one", "lithium.jar": "lithium", "old.jar": "old"} {
		if b, err := os.ReadFile(filepath.Join(l.instances, id, "minecraft", "mods", name)); err != nil || string(b) != data {
			t.Fatal("earlier profile changed", name, err)
		}
	}
	for name, exists := range map[string]bool{"sodium-1.jar": false, "old.jar": false, "sodium-2.jar": true, "lithium.jar": true, "new.jar": true} {
		if _, err := os.Stat(filepath.Join(l.instances, next, "minecraft", "mods", name)); (err == nil) != exists {
			t.Fatal("wrong mods in the new profile", name, err)
		}
	}
	// Returning to the first list uses its own profile without a download.
	if again, fetched := l.install(t, scope, l.first); again != id || fetched != 0 {
		t.Fatal("matching profile not reused", again, fetched)
	}
}

func TestCustomUpdateNeverTrustsChangedFiles(t *testing.T) {
	l := newUpdateLab(t)
	id, _ := l.install(t, guestScope, l.first)
	mods := filepath.Join(l.instances, id, "minecraft", "mods")
	compareWrite(t, filepath.Join(mods, "lithium.jar"), []byte("evilium")) // same size
	compareWrite(t, filepath.Join(mods, "extra.jar"), []byte("extra"))
	s := l.review(t, guestScope, l.second)
	if len(s.Updates) != 1 || s.Updates[0].Changed != 2 || s.Reuse != 0 {
		t.Fatal("local changes not reported", s.Updates, s.Reuse)
	}
	next, fetched := l.install(t, guestScope, l.second)
	if b, err := os.ReadFile(filepath.Join(l.instances, next, "minecraft", "mods", "lithium.jar")); err != nil || string(b) != "lithium" || fetched != 3 {
		t.Fatal("changed bytes reused", string(b), err, fetched)
	}
	if b, err := os.ReadFile(filepath.Join(mods, "lithium.jar")); err != nil || string(b) != "evilium" {
		t.Fatal("earlier profile repaired in place", err)
	}
	// A profile that no longer carries its release marker isn't a reliable base.
	if err := os.Remove(filepath.Join(l.instances, id, "harbor.sha512")); err != nil {
		t.Fatal(err)
	}
	if s := l.review(t, guestScope, l.second); s.Updates != nil {
		t.Fatal("compared an unmarked profile", s.Updates)
	}
	// A damaged or edited history can't point outside a managed profile.
	file := filepath.Join(l.home, priorInstallFile)
	raw, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	for _, bad := range []string{"{", strings.ReplaceAll(string(raw), "mods/lithium.jar", "../../lithium.jar"), strings.ReplaceAll(string(raw), "GameHarbor-", "Personal-")} {
		compareWrite(t, file, []byte(bad))
		if list := readPriorInstalls(l.home); len(list) != 0 {
			t.Fatal("accepted unsafe history", list)
		}
	}
}

func TestComparePriorPairing(t *testing.T) {
	f := func(project, name, sum string) priorFile {
		return priorFile{Project: project, Path: "mods/" + name, SHA512: sum}
	}
	u := comparePrior(
		[]priorFile{f("A", "same.jar", "1"), f("B", "fixed.jar", "2"), f("C", "c-api.jar", "3"), f("C", "c-main.jar", "4"), f("", "x.jar", "5")},
		[]priorFile{f("A", "same.jar", "1"), f("B", "fixed.jar", "9"), f("C", "c-all.jar", "6"), f("", "y.jar", "7")})
	want := packUpdate{Same: 1, Updated: []packChange{{"mods/fixed.jar", "mods/fixed.jar"}}, Added: []string{"mods/c-all.jar", "mods/y.jar"},
		Removed: []string{"mods/c-api.jar", "mods/c-main.jar", "mods/x.jar"}}
	if !reflect.DeepEqual(u, want) {
		t.Fatalf("got %+v, want %+v", u, want)
	}
}

func TestInstallScopeSeparatesIdentities(t *testing.T) {
	i := customGuestInvite()
	i.From = "alexhost"
	s := Screen{pin: "community-pin", View: View{Me: Person{Name: "sam"}}}
	base := installScope(&s, i)
	seen := map[string]bool{base: true}
	for _, change := range []func(*Screen, *Invite){
		func(s *Screen, _ *Invite) { s.pin = "other-pin" },
		func(s *Screen, _ *Invite) { s.Me.Name = "robin" },
		func(_ *Screen, i *Invite) { i.From = "otherhost" },
		func(_ *Screen, i *Invite) { i.guest = true },
		func(s *Screen, _ *Invite) { s.pin = "" },
	} {
		s2, i2 := s, i
		change(&s2, &i2)
		if scope := installScope(&s2, i2); seen[scope] {
			t.Fatal("scopes overlap", scope)
		} else {
			seen[scope] = true
		}
	}
	// A new run of the same host's server keeps its history.
	i.Room.Session, i.Room.Address, i.CustomDigest = "next", "192.168.1.9:25565", strings.Repeat("c", 128)
	if installScope(&s, i) != base {
		t.Fatal("scope depends on the current run")
	}
	l := newUpdateLab(t)
	l.install(t, base, l.first)
	raw, err := os.ReadFile(filepath.Join(l.home, priorInstallFile))
	if err != nil {
		t.Fatal(err)
	}
	for _, private := range []string{"alexhost", "sam", "community-pin", "192.168.", "25565"} {
		if bytes.Contains(raw, []byte(private)) {
			t.Fatal("history contains", private)
		}
	}
}

func TestCustomUpdateNeedsCurrentInvite(t *testing.T) {
	for mode, change := range map[string]func(*Invite){
		"session": func(i *Invite) { i.Room.Session = "restarted" },
		"digest":  func(i *Invite) { i.CustomDigest = strings.Repeat("c", 128) },
		"expired": func(i *Invite) { i.Until = time.Now().Unix() - 1 },
		"revoked": func(i *Invite) { i.ID = "another" },
	} {
		t.Run(mode, func(t *testing.T) {
			i := customGuestInvite()
			c := Client{pack: &localPack{invite: i, cancel: func() {}, info: updateInfo(t, "a", updateMod{"LITHIUM0", "lithium.jar", "lithium"}),
				status: PackProgress{ID: i.ID, State: "review", Custom: true, Approval: "approved", Updates: []packUpdate{{Profile: "earlier"}}}}}
			q := Request{Op: "installPack", ID: i.ID, Key: "approved"}
			change(&i)
			s := Screen{View: View{Me: Person{Name: i.To}, Invites: []Invite{i}}}
			locate := func() (string, string) { t.Error("reached the installer"); return "", "" }
			if err := c.syncPackWithPrism(q, &s, time.Now(), locate); err == nil || c.pack != nil || c.launch != nil || s.PackJob != nil {
				t.Fatal("old approval survived a changed invitation", err)
			}
		})
	}
}
