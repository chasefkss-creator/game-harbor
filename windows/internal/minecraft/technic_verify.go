package minecraft

import (
	"crypto/sha256"
	"crypto/sha512"
	"encoding/hex"
	"errors"
	"fmt"
	"hash"
	"io"
	"maps"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"
)

const (
	technicMaxEntries = 4096
	technicMaxDepth   = 8
	technicMaxScans   = 8
	technicRecheck    = 10 * time.Minute
	technicSettle     = 2 * time.Second
)

// technicModSet pins every mod in one official server archive, including the
// ones in mods/1.12.2, which Forge also loads. The digest is the SHA-256 of one
// "<sha256>  <path>\n" line per mod, with lowercase paths relative to mods,
// sorted by path. TestTechnicArchiveMods prints these values from the archives.
type technicModSet struct {
	id     string
	files  int
	bytes  int64
	digest string // Empty means not pinned. Such a release is never verified.
}

var technicModSets = map[string]technicModSet{
	"Tekkit 2 1.2.6":  {"tekkit-2@1.2.6", 122, 166739682, "a9e9cf2e351abdf04021c8ce9a1ab6c594694f6571392e3b3908decef47166f4"},
	"Hexxit II 1.6.1": {"hexxit-ii@1.6.1", 173, 219416421, "beeed017b62896e1362cb7cbc8a25b57d2a12fad6460b2318ee8da730e577cbf"},
}

type technicSum struct {
	info os.FileInfo
	sum  string
	at   time.Time
}

// current reports whether a saved hash still describes this file. A file
// changed just before it was hashed could change again within the same
// timestamp, so its hash is never reused.
func (s technicSum) current(info os.FileInfo) bool {
	return s.info != nil && os.SameFile(s.info, info) && s.info.Size() == info.Size() && s.info.ModTime().Equal(info.ModTime()) &&
		s.at.Sub(info.ModTime()).Abs() >= technicSettle && time.Since(s.at) < technicRecheck
}

var technicScans = struct {
	sync.Mutex
	worlds map[string]map[string]technicSum
}{worlds: map[string]map[string]technicSum{}}

// VerifiedTechnicRelease returns "tekkit-2@1.2.6" or "hexxit-ii@1.6.1" when the
// mods on disk are exactly those of this world's pinned server archive, and an
// empty string otherwise. Repeated calls only hash files that changed.
func (w World) VerifiedTechnicRelease(root string) string {
	r := w.Pack.technic()
	if r == nil || w.validate() != nil {
		return ""
	}
	want := technicModSets[r.name]
	if want.digest == "" {
		return ""
	}
	digest, err := scanTechnicMods(w.directory(root), want)
	// On first launch Forge extracts four embedded jars into memory_repo.
	// Pin the complete expanded set too, including each generated file.
	if err != nil && want.id == "hexxit-ii@1.6.1" {
		want = technicModSet{want.id, 177, 220279240, "97385e9d8d5cacafb9344696b4ae05ad5b8cd21ac3cf77aa322b0925c1212a78"}
		digest, err = scanTechnicMods(w.directory(root), want)
	}
	if err != nil || digest != want.digest {
		return ""
	}
	return want.id
}

func scanTechnicMods(dir string, want technicModSet) (string, error) {
	return scanInviteMods(dir, want, nil)
}

// VerifiedPackMods compares the active public pack with the actual staged
// files. Only the public release identifier travels with the invitation.
func (w World) VerifiedPackMods(home string) bool {
	if w.validate() != nil || w.Pack.ClientCode() == "" {
		return false
	}
	return matchingInviteMods(w.directory(home), w.Pack.Mods)
}

func matchingInviteMods(dir string, mods []Mod) bool {
	expected := make(map[string]string)
	want := technicModSet{files: len(mods)}
	for _, m := range mods {
		if !shaPattern.MatchString(m.SHA512) {
			return false
		}
		expected[m.SHA512[:32]+".jar"] = m.SHA512
		want.bytes += m.Size
	}
	if len(mods) == 0 {
		if _, err := os.Lstat(filepath.Join(dir, "mods")); os.IsNotExist(err) {
			return true
		}
	}
	_, err := scanInviteMods(dir, want, expected)
	return err == nil
}

func scanInviteMods(dir string, want technicModSet, expected map[string]string) (string, error) {
	info, err := os.Lstat(dir)
	if err != nil || !info.IsDir() {
		return "", errors.New("The world must be a local folder.")
	}
	root, err := os.OpenRoot(dir)
	if err != nil {
		return "", err
	}
	defer root.Close()
	if opened, err := root.Stat("."); err != nil || !os.SameFile(info, opened) {
		return "", errors.New("The world folder changed.")
	}

	technicScans.Lock()
	defer technicScans.Unlock()
	list := technicListing{root: root, files: map[string]technicFile{}}
	if err := list.add("mods", 0); err != nil {
		return "", err
	}
	// A different set never needs hashing. This also bounds the reads below.
	if len(list.files) != want.files || list.bytes != want.bytes {
		return "", errors.New("The mods folder has different files.")
	}
	saved, next, sums := technicScans.worlds[dir], map[string]technicSum{}, map[string]string{}
	for key, file := range list.files {
		sum := saved[key]
		if !sum.current(file.info) || (expected != nil) != (len(sum.sum) == 128) {
			if sum, err = hashTechnicMod(root, file, expected != nil); err != nil {
				return "", err
			}
		}
		if expected != nil && expected[key] != sum.sum {
			return "", errors.New("Mod does not match the release.")
		}
		next[key], sums[key] = sum, sum.sum
	}
	if saved == nil && len(technicScans.worlds) >= technicMaxScans {
		clear(technicScans.worlds)
	}
	technicScans.worlds[dir] = next
	return technicModDigest(sums), nil
}

func technicModDigest(sums map[string]string) string {
	h := sha256.New()
	for _, key := range slices.Sorted(maps.Keys(sums)) {
		fmt.Fprintf(h, "%s  %s\n", sums[key], key)
	}
	return hex.EncodeToString(h.Sum(nil))
}

type technicFile struct {
	name string
	info os.FileInfo
}

type technicListing struct {
	root    *os.Root
	files   map[string]technicFile // By lowercase path relative to mods.
	bytes   int64
	entries int
}

// add lists mods in one folder and its subfolders. Other files are ignored, but
// links are refused everywhere because they could stand in for a folder.
func (l *technicListing) add(folder string, depth int) error {
	bad := errors.New("The mods folder has an unexpected file.")
	info, err := l.root.Lstat(folder)
	if err != nil || !info.IsDir() || depth > technicMaxDepth {
		return bad
	}
	dir, err := l.root.Open(folder)
	if err != nil {
		return err
	}
	defer dir.Close()
	if opened, err := dir.Stat(); err != nil || !os.SameFile(info, opened) {
		return bad
	}
	for {
		items, err := dir.ReadDir(256)
		if err != nil && err != io.EOF {
			return err
		}
		if l.entries += len(items); l.entries > technicMaxEntries {
			return bad
		}
		for _, item := range items {
			name := path.Join(folder, item.Name())
			if item.IsDir() {
				if err := l.add(name, depth+1); err != nil {
					return err
				}
				continue
			}
			// Forge can load mods from outside this folder through mod_list.json.
			if !item.Type().IsRegular() || strings.EqualFold(item.Name(), "mod_list.json") {
				return bad
			}
			if !technicCode(name) {
				continue
			}
			info, err := l.root.Lstat(name)
			key := strings.ToLower(strings.TrimPrefix(name, "mods/"))
			if err != nil || !info.Mode().IsRegular() || info.Size() > technicMaxFile || !technicPath(name) || l.files[key].info != nil {
				return bad
			}
			l.files[key] = technicFile{name, info}
			l.bytes += info.Size()
		}
		if err == io.EOF {
			return nil
		}
	}
}

func hashTechnicMod(root *os.Root, file technicFile, public bool) (technicSum, error) {
	changed := errors.New("A mod changed while it was checked.")
	f, err := root.Open(filepath.FromSlash(file.name))
	if err != nil {
		return technicSum{}, err
	}
	defer f.Close()
	at := time.Now()
	info, err := f.Stat()
	if err != nil || !os.SameFile(file.info, info) || info.Size() != file.info.Size() {
		return technicSum{}, changed
	}
	var h hash.Hash = sha256.New()
	if public {
		h = sha512.New()
	}
	n, err := io.Copy(h, io.LimitReader(f, info.Size()+1))
	if err != nil || n != info.Size() {
		return technicSum{}, changed
	}
	if after, err := f.Stat(); err != nil || after.Size() != info.Size() || !after.ModTime().Equal(info.ModTime()) {
		return technicSum{}, changed
	}
	return technicSum{info, hex.EncodeToString(h.Sum(nil)), at}, nil
}
