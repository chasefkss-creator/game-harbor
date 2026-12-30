package main

import (
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"time"
)

var (
	terraSeed     = regexp.MustCompile(`^[a-zA-Z0-9 ._-]{0,40}$`)
	terraMessage  = regexp.MustCompile(`^[\p{L}\p{N} !.,?'_-]{0,100}$`)
	terraWorkshop = regexp.MustCompile(`^[1-9][0-9]{0,17}$`)
	terraSnapshot = regexp.MustCompile(`^(manual|auto|start)-([0-9]{19})-([a-f0-9]{64})\.wld$`)
)

func validTerraMods(ids string) bool {
	if ids == "" {
		return true
	}
	parts := strings.Split(ids, ",")
	if len(parts) > 64 {
		return false
	}
	seen := map[string]bool{}
	for _, id := range parts {
		if !terraWorkshop.MatchString(id) || seen[id] {
			return false
		}
		seen[id] = true
	}
	return true
}

// Read only Steam's tModLoader Workshop folder. A file is a local hint,
// never evidence of compatibility, a reason to load code, or a launch path.
func terraWorkshopFiles(apps string) map[string]string {
	found := map[string]string{}
	if !fixedDisk(apps) || !directPath(apps) {
		return found
	}
	libs := []string{apps}
	if data, e := os.ReadFile(filepath.Join(apps, "libraryfolders.vdf")); e == nil {
		for _, m := range regexp.MustCompile(`(?im)^\s*"path"\s+"([^"]+)"`).FindAllStringSubmatch(string(data), -1) {
			libs = append(libs, filepath.Join(filepath.Clean(m[1]), "steamapps"))
		}
	}
	for _, lib := range libs {
		base := filepath.Join(lib, "workshop", "content", "1281930")
		if !fixedDisk(lib) || !directPath(base) {
			continue
		}
		dirs, _ := os.ReadDir(base)
		for _, d := range dirs {
			if len(found) >= 500 {
				return found
			}
			root := filepath.Join(base, d.Name())
			if !d.IsDir() || !terraWorkshop.MatchString(d.Name()) || !directPath(root) {
				continue
			}
			versions, _ := os.ReadDir(root)
			paths := []string{root}
			for _, v := range versions {
				if v.IsDir() && directPath(filepath.Join(root, v.Name())) && len(paths) < 32 {
					paths = append(paths, filepath.Join(root, v.Name()))
				}
			}
			for _, dir := range paths {
				files, _ := os.ReadDir(dir)
				for _, f := range files {
					path := filepath.Join(dir, f.Name())
					if strings.HasSuffix(f.Name(), ".tmod") && directPath(path) && regularFile(path) {
						found[d.Name()] = strings.TrimSuffix(f.Name(), ".tmod")
						break
					}
				}
			}
		}
	}
	return found
}

const terraMaxWorld = 256 << 20

func terraWorldFile(path string) bool {
	st, e := os.Lstat(path)
	return e == nil && st.Mode().IsRegular() && st.Size() > 0 && st.Size() <= terraMaxWorld && directPath(path)
}
func terraBackups(dir string) []string {
	base := filepath.Join(dir, "snapshots")
	out := []string{}
	if !directPath(base) {
		return out
	}
	items, _ := os.ReadDir(base)
	for _, d := range items {
		if terraSnapshot.MatchString(d.Name()) && terraWorldFile(filepath.Join(base, d.Name())) {
			out = append(out, d.Name())
		}
	}
	sort.Slice(out, func(i, j int) bool { return strings.Split(out[i], "-")[1] > strings.Split(out[j], "-")[1] })
	return out
}

// Write a fresh file before exposing it. Restore always gets its own new world.
func copyTerraWorld(src, dest, purpose string) error {
	if !terraWorldFile(src) || !directPath(dest) {
		return errors.New("Choose an existing Terraria save or backup on this PC.")
	}
	in, e := os.Open(src)
	if e != nil {
		return e
	}
	defer in.Close()
	tmp, e := os.CreateTemp(dest, ".world-*")
	if e != nil {
		return e
	}
	defer os.Remove(tmp.Name())
	hash := sha256.New()
	n, copyErr := io.Copy(io.MultiWriter(tmp, hash), io.LimitReader(in, terraMaxWorld+1))
	if e = errors.Join(copyErr, tmp.Sync(), tmp.Close()); e != nil {
		return e
	}
	if n == 0 || n > terraMaxWorld {
		return errors.New("Invalid Terraria world size.")
	}
	digest := fmt.Sprintf("%x", hash.Sum(nil))
	if purpose == "restore" {
		match := terraSnapshot.FindStringSubmatch(filepath.Base(src))
		if match == nil || match[3] != digest {
			return errors.New("This backup changed. Choose a different backup.")
		}
		return os.Rename(tmp.Name(), filepath.Join(dest, "harbor.wld"))
	}
	if newest := terraBackups(filepath.Dir(dest)); terraKeep[purpose] > 0 && len(newest) > 0 && terraSnapshot.FindStringSubmatch(newest[0])[3] == digest {
		// Another copy of the same save would only push older ones out.
		if rest, ok := strings.CutPrefix(newest[0], "start-"); ok && purpose == "auto" {
			// The server loaded it and shut down cleanly, so it is a good save after all.
			from, to := filepath.Join(dest, newest[0]), filepath.Join(dest, "auto-"+rest)
			// Pin the new name first, so an interruption never leaves it unprotected.
			pinned := regularFile(from + pinSuffix)
			if pinned {
				if e := os.WriteFile(to+pinSuffix, []byte("1"), 0600); e != nil {
					return e
				}
			}
			if e := os.Rename(from, to); e != nil {
				return e
			}
			if pinned {
				os.Remove(from + pinSuffix)
			}
			return nil
		}
		return nil
	}
	filename := fmt.Sprintf("%s-%d-%s.wld", purpose, time.Now().UnixNano(), digest)
	return os.Rename(tmp.Name(), filepath.Join(dest, filename))
}

// Automatic copies by kind, and how many of each to keep. auto follows a clean
// stop. start is whatever was on disk before a start, in case it ends badly.
var terraKeep = map[string]int{"auto": 6, "start": 3}

func backupTerraWorld(dir, kind string) error {
	folder := filepath.Join(dir, "snapshots")
	if e := os.Mkdir(folder, 0700); e != nil && !os.IsExist(e) {
		return e
	}
	if e := copyTerraWorld(filepath.Join(dir, "harbor.wld"), folder, kind); e != nil {
		return e
	}
	if keep := terraKeep[kind]; keep > 0 {
		n := 0
		for _, file := range terraBackups(dir) {
			if strings.HasPrefix(file, kind+"-") && !regularFile(filepath.Join(folder, file+pinSuffix)) {
				n++
				if n > keep {
					os.Remove(filepath.Join(folder, file))
				}
			}
		}
	}
	return nil
}
