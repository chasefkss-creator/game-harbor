package minecraft

import (
	"archive/zip"
	"crypto/sha256"
	"crypto/sha512"
	"encoding/hex"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

const technicNested = "1.12.2/ChickenASM.jar"

// technicWorld creates a server with small stand-in mods and pins that set.
func technicWorld(t *testing.T, index int) (World, string, string) {
	t.Helper()
	root := t.TempDir()
	w, err := Create(root, "Technic", TechnicServers()[index])
	if err != nil {
		t.Fatal(err)
	}
	mods := filepath.Join(w.directory(root), "mods")
	one, nested := fmt.Sprintf("mod for %d", index), "nested"
	writeTechnicMod(t, mods, "One.jar", one)
	writeTechnicMod(t, mods, technicNested, nested)
	sum := func(s string) string {
		b := sha256.Sum256([]byte(s))
		return hex.EncodeToString(b[:])
	}
	name := technicReleases[index].name
	old := technicModSets[name]
	t.Cleanup(func() { technicModSets[name] = old })
	technicModSets[name] = technicModSet{old.id, 2, int64(len(one + nested)),
		sum(sum(nested) + "  1.12.2/chickenasm.jar\n" + sum(one) + "  one.jar\n")}
	return w, root, mods
}

var technicWrites int

// Old timestamps let the scan reuse hashes, as on a server that is running.
// Each write gets its own time, even where the clock advances in coarse steps.
func writeTechnicMod(t *testing.T, mods, name, text string) {
	t.Helper()
	file := filepath.Join(mods, filepath.FromSlash(name))
	if err := os.MkdirAll(filepath.Dir(file), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(file, []byte(text), 0600); err != nil {
		t.Fatal(err)
	}
	technicWrites++
	old := time.Now().Add(time.Duration(technicWrites)*time.Second - 24*time.Hour)
	if err := os.Chtimes(file, old, old); err != nil {
		t.Fatal(err)
	}
}

// This fails until both sets are filled in from TestTechnicArchiveMods.
func TestTechnicModPins(t *testing.T) {
	for i, id := range []string{"tekkit-2@1.2.6", "hexxit-ii@1.6.1"} {
		set := technicModSets[technicReleases[i].name]
		if set.id != id || set.files < 1 || set.bytes < 1 || len(set.digest) != 64 {
			t.Errorf("%s has no pinned mods: %+v", id, set)
		}
	}
}

func TestVerifiedTechnicRelease(t *testing.T) {
	for i, id := range []string{"tekkit-2@1.2.6", "hexxit-ii@1.6.1"} {
		t.Run(id, func(t *testing.T) {
			w, root, mods := technicWorld(t, i)
			// Files that are not mods may change.
			writeTechnicMod(t, mods, "notes.txt", "notes")
			writeTechnicMod(t, mods, "data/settings.json", "{}")
			for range 2 {
				if got := w.VerifiedTechnicRelease(root); got != id {
					t.Fatalf("got %q", got)
				}
			}
			other := w
			other.Pack = TechnicServers()[1-i]
			if other.VerifiedTechnicRelease(root) != "" {
				t.Error("verified as the other release")
			}
			other.Pack = Vanilla("")
			if other.VerifiedTechnicRelease(root) != "" {
				t.Error("verified an ordinary pack")
			}
			other = w
			other.ID = "../" + w.ID
			if other.VerifiedTechnicRelease(root) != "" {
				t.Error("verified an invalid world")
			}
			name := technicReleases[i].name
			set := technicModSets[name]
			technicModSets[name] = technicModSet{id: id}
			if w.VerifiedTechnicRelease(root) != "" {
				t.Error("verified a release without a pin")
			}
			technicModSets[name] = set
		})
	}
}

func TestTechnicModTampering(t *testing.T) {
	link := func(t *testing.T, target, name string) {
		t.Helper()
		if err := os.Symlink(target, name); err != nil {
			t.Skip("links are not available:", err)
		}
	}
	add := func(name string) func(*testing.T, string) {
		return func(t *testing.T, mods string) { writeTechnicMod(t, mods, name, "extra") }
	}
	for name, change := range map[string]func(*testing.T, string){
		"same size":      func(t *testing.T, mods string) { writeTechnicMod(t, mods, "One.jar", "MOD for x") },
		"nested content": func(t *testing.T, mods string) { writeTechnicMod(t, mods, technicNested, "NESTED") },
		"longer":         func(t *testing.T, mods string) { writeTechnicMod(t, mods, "One.jar", "a much longer mod") },
		"extra":          add("Extra.JAR"),
		"extra zip":      add("extra.zip"),
		"extra litemod":  add("extra.litemod"),
		"extra nested":   add("1.12.2/extra.jar"),
		"extracted":      add("memory_repo/a/b.jar"),
		"empty extra":    func(t *testing.T, mods string) { writeTechnicMod(t, mods, "empty.jar", "") },
		"mod list":       add("mod_list.json"),
		"too deep":       add(strings.Repeat("a/", technicMaxDepth+1) + "a.txt"),
		"missing": func(t *testing.T, mods string) {
			if err := os.Remove(filepath.Join(mods, "One.jar")); err != nil {
				t.Fatal(err)
			}
		},
		"renamed": func(t *testing.T, mods string) {
			if err := os.Rename(filepath.Join(mods, "One.jar"), filepath.Join(mods, "Two.jar")); err != nil {
				t.Fatal(err)
			}
		},
		"no mods": func(t *testing.T, mods string) {
			if err := os.RemoveAll(mods); err != nil {
				t.Fatal(err)
			}
		},
		"linked mod": func(t *testing.T, mods string) {
			file, moved := filepath.Join(mods, "One.jar"), filepath.Join(mods, "one.txt")
			if err := os.Rename(file, moved); err != nil {
				t.Fatal(err)
			}
			link(t, "one.txt", file)
		},
		"linked folder": func(t *testing.T, mods string) {
			moved := mods + "-moved"
			if err := os.Rename(mods, moved); err != nil {
				t.Fatal(err)
			}
			link(t, filepath.Base(moved), mods)
		},
		"other link": func(t *testing.T, mods string) { link(t, t.TempDir(), filepath.Join(mods, "more")) },
	} {
		t.Run(name, func(t *testing.T) {
			w, root, mods := technicWorld(t, 0)
			// Check once first, so a saved hash must not hide the change.
			if w.VerifiedTechnicRelease(root) == "" {
				t.Fatal("the unchanged mods were refused")
			}
			change(t, mods)
			if got := w.VerifiedTechnicRelease(root); got != "" {
				t.Fatalf("got %q", got)
			}
		})
	}
}

func TestTechnicModCache(t *testing.T) {
	w, root, mods := technicWorld(t, 0)
	dir, file := w.directory(root), filepath.Join(mods, "One.jar")
	check := func(want bool) {
		t.Helper()
		if got := w.VerifiedTechnicRelease(root) != ""; got != want {
			t.Fatalf("verified: %t", got)
		}
	}
	check(true)
	first := technicScans.worlds[dir]["one.jar"].at
	check(true)
	if !technicScans.worlds[dir]["one.jar"].at.Equal(first) {
		t.Fatal("an unchanged mod was hashed again")
	}

	// A replacement with the same size and time is still a different file.
	before, err := os.Stat(file)
	if err != nil {
		t.Fatal(err)
	}
	restore := func(name string) {
		t.Helper()
		if err := os.Chtimes(name, before.ModTime(), before.ModTime()); err != nil {
			t.Fatal(err)
		}
	}
	writeTechnicMod(t, root, "new.jar", "bad for 0")
	restore(filepath.Join(root, "new.jar"))
	if err := os.Rename(filepath.Join(root, "new.jar"), file); err != nil {
		t.Fatal(err)
	}
	check(false)

	// An edit in place that also restores the time is found by the recheck.
	writeTechnicMod(t, mods, "One.jar", "mod for 0")
	check(true)
	if before, err = os.Stat(file); err != nil {
		t.Fatal(err)
	}
	writeTechnicMod(t, mods, "One.jar", "bad for 0")
	restore(file)
	saved := technicScans.worlds[dir]["one.jar"]
	saved.at = saved.at.Add(-technicRecheck)
	technicScans.worlds[dir]["one.jar"] = saved
	check(false)

	// A fresh file is hashed every time.
	now := time.Now()
	if err := os.WriteFile(file, []byte("mod for 0"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes(file, now, now); err != nil {
		t.Fatal(err)
	}
	check(true)
	info, err := os.Stat(file)
	if err != nil {
		t.Fatal(err)
	}
	if technicScans.worlds[dir]["one.jar"].current(info) {
		t.Fatal("reused the hash of a file that just changed")
	}

	for range technicMaxScans + 2 {
		other, folder, _ := technicWorld(t, 0)
		if other.VerifiedTechnicRelease(folder) == "" {
			t.Fatal("refused")
		}
		if len(technicScans.worlds) > technicMaxScans {
			t.Fatal("too many saved scans", len(technicScans.worlds))
		}
	}
}

// Set HARBOR_TECHNIC_ARCHIVES as for TestTechnicArchives. This prints the line
// for technicModSets when a pin is missing or wrong. It runs no pack code.
func TestTechnicArchiveMods(t *testing.T) {
	folder := os.Getenv("HARBOR_TECHNIC_ARCHIVES")
	if folder == "" {
		t.Skip("opt-in check of the published archives")
	}
	for i, name := range []string{"tekkit-2.zip", "hexxit-ii.zip"} {
		t.Run(name, func(t *testing.T) {
			r := &technicReleases[i]
			file := filepath.Join(folder, name)
			if !checkFile(file, r.archive) {
				t.Fatal("archive does not match its pin")
			}
			z, err := zip.OpenReader(file)
			if err != nil {
				t.Fatal(err)
			}
			defer z.Close()
			entries, err := r.plan(&z.Reader)
			if err != nil {
				t.Fatal(err)
			}
			base := t.TempDir()
			world, err := Create(base, r.name, r.pack())
			if err != nil {
				t.Fatal(err)
			}
			root, err := os.OpenRoot(world.directory(base))
			if err != nil {
				t.Fatal(err)
			}
			defer root.Close()
			got := technicModSet{id: technicModSets[r.name].id}
			sums := map[string]string{}
			for _, e := range entries {
				key, ok := strings.CutPrefix(strings.ToLower(e.file.Name), "mods/")
				if !ok || !technicCode(key) {
					continue
				}
				in, err := e.file.Open()
				if err != nil {
					t.Fatal(err)
				}
				h := sha256.New()
				n, err := io.Copy(h, in)
				in.Close()
				if err != nil {
					t.Fatal(err)
				}
				sums[key] = hex.EncodeToString(h.Sum(nil))
				got.files++
				got.bytes += n
				if strings.Contains(key, "/") {
					t.Log("nested", key, sums[key])
				}
				if err := placeMember(root, e.file); err != nil {
					t.Fatal(err)
				}
			}
			got.digest = technicModDigest(sums)
			if got != technicModSets[r.name] {
				t.Fatalf("pin this set:\n%q: {id: %q, files: %d, bytes: %d, digest: %q},", r.name, got.id, got.files, got.bytes, got.digest)
			}
			for range 2 {
				start := time.Now()
				if id := world.VerifiedTechnicRelease(base); id != got.id {
					t.Fatalf("got %q", id)
				}
				t.Log("scan took", time.Since(start).Round(time.Millisecond))
			}
		})
	}
}

func TestInvitePublicFiles(t *testing.T) {
	dir := t.TempDir()
	if !matchingInviteMods(dir, nil) {
		t.Fatal("client-only")
	}
	folder := filepath.Join(dir, "mods")
	if err := os.Mkdir(folder, 0700); err != nil {
		t.Fatal(err)
	}
	digest := fmt.Sprintf("%x", sha512.Sum512([]byte("mod")))
	mods := []Mod{{SHA512: digest, Size: 3}}
	file := filepath.Join(folder, digest[:32]+".jar")
	if err := os.WriteFile(file, []byte("mod"), 0600); err != nil {
		t.Fatal(err)
	}
	if !matchingInviteMods(dir, mods) || matchingInviteMods(dir, nil) {
		t.Fatal("public release scan")
	}
	if err := os.WriteFile(file, []byte("bad"), 0600); err != nil {
		t.Fatal(err)
	}
	if matchingInviteMods(dir, mods) {
		t.Fatal("changed mod")
	}
}
