package main

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"sort"
	"strings"
)

func valheimOptionsOK(p valheimProfile) bool {
	return slices.Contains([]string{"", "normal", "easy", "casual", "hard", "hardcore", "immersive", "hammer"}, p.Preset) &&
		slices.Contains([]int{0, 300, 600, 900, 1800}, p.SaveInterval) && slices.Contains([]int{0, 2, 4, 8, 12}, p.AutoBackups) &&
		slices.Contains([]string{"", "bedtime", "repair", "builder"}, p.ModPack)
}

// Valheim 1.0 rotates complete slots under Harbor/. Never pair a database
// with another slot's metadata or present an unfinished save as restorable.
var vhSlot = regexp.MustCompile("^_main[.][0-9]+[.]ok$")

func valheimWorldComplete(dir string) bool {
	if !directPath(dir) {
		return false
	}
	world := filepath.Join(dir, "Harbor")
	if _, e := os.Lstat(world); os.IsNotExist(e) {
		return regularFile(filepath.Join(dir, "Harbor.db")) && regularFile(filepath.Join(dir, "Harbor.fwl"))
	}
	if !directPath(world) {
		return false
	}
	entries, e := os.ReadDir(world)
	if e != nil {
		return false
	}
	for _, entry := range entries {
		if !vhSlot.MatchString(entry.Name()) {
			continue
		}
		prefix := filepath.Join(world, strings.TrimSuffix(entry.Name(), "ok"))
		if regularFile(prefix+"ok") && regularFile(prefix+"db2") && regularFile(prefix+"fwl2") && regularFile(prefix+"chunks") {
			return true
		}
	}
	return false
}

func valheimHasSaves(dir string) bool {
	for _, folder := range []string{"worlds_local", "worlds"} {
		if _, e := os.Lstat(filepath.Join(dir, folder)); !os.IsNotExist(e) {
			return true
		}
	}
	return false
}

func valheimReadProfile(dir, id string) (valheimProfile, error) {
	var p valheimProfile
	path := filepath.Join(dir, "profile.json")
	if !directPath(path) || !regularFile(path) {
		return p, errInvalid
	}
	raw, e := os.ReadFile(path)
	if e != nil || json.Unmarshal(raw, &p) != nil || !validValheim(p) || p.ID != id {
		return p, errors.New("Reopen the saved Valheim profile.")
	}
	return p, nil
}

func valheimBackup(home, dir, id, source string) (string, error) {
	p, err := valheimReadProfile(dir, id)
	if err != nil {
		return "", err
	}
	out, err := backupServerWorld(home, "valheim", id, source)
	if err != nil {
		return "", err
	}
	// Keep the settings beside the archive so no metadata reaches worlds_local.
	if err = writeValheim(out+".json", p); err != nil {
		return "", errors.New("World saved, but the backup profile could not be written. Check free disk space.")
	}
	return out, nil
}

// valheimSavedWorld returns the folder with a complete save, or "".
func valheimSavedWorld(dir string) string {
	for _, folder := range []string{"worlds_local", "worlds"} {
		if source := filepath.Join(dir, folder); valheimWorldComplete(source) {
			return source
		}
	}
	return ""
}

func sameFolder(a, b string) bool {
	sizes := func(root string) map[string]int64 {
		files := map[string]int64{}
		if filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
			if err != nil || d.IsDir() {
				return err
			}
			info, err := d.Info()
			if err != nil {
				return err
			}
			rel, err := filepath.Rel(root, path)
			files[rel] = info.Size()
			return err
		}) != nil {
			return nil
		}
		return files
	}
	x, y := sizes(a), sizes(b)
	if x == nil || y == nil || !maps.Equal(x, y) {
		return false
	}
	for name := range x {
		if !sameFile(filepath.Join(a, name), filepath.Join(b, name)) {
			return false
		}
	}
	return true
}

const valheimKeep = 6

// valheimAutoBackup copies a changed world. kind is auto after a clean stop, or
// start for whatever was on disk before a start, in case it ends badly. A marker
// beside the copy holds the kind. Each kind keeps its own six, so failed starts
// cannot push out good backups, and copies made by hand are never removed.
func valheimAutoBackup(home, dir, id, kind string) error {
	source := valheimSavedWorld(dir)
	if source == "" {
		return nil // A new world, or nothing complete to keep.
	}
	base := filepath.Join(home, "Backups", "valheim", id)
	if made := valheimBackups(home, id); len(made) > 0 && sameFolder(source, filepath.Join(base, made[0])) {
		newest := filepath.Join(base, made[0])
		if kind == "auto" && regularFile(newest+".start") {
			// The server loaded it and shut down cleanly, so it is a good save after all.
			return os.Rename(newest+".start", newest+".auto")
		}
		return nil
	}
	out, err := valheimBackup(home, dir, id, source)
	if err != nil {
		return err
	}
	if err = os.WriteFile(out+"."+kind, []byte(kind), 0600); err != nil {
		return err
	}
	n := 0
	for _, stamp := range valheimBackups(home, id) {
		old := filepath.Join(base, stamp)
		if !regularFile(old+"."+kind) || regularFile(old+pinSuffix) {
			continue
		}
		if n++; n <= valheimKeep {
			continue
		}
		// The dashboard pins from another process. Move the copy out first, then
		// look again, so a pin made in between brings it back.
		gone := filepath.Join(base, ".removed-"+stamp)
		if os.Rename(old, gone) != nil {
			continue
		}
		if regularFile(old + pinSuffix) {
			_ = os.Rename(gone, old)
			continue
		}
		if os.RemoveAll(gone) == nil {
			os.Remove(old + ".json")
			os.Remove(old + "." + kind)
		}
	}
	return nil
}

var valheimStamp = regexp.MustCompile("^[0-9]{8}-[0-9]{6}-[A-Z2-7]{8}$")

func valheimBackups(home, id string) []string {
	base := filepath.Join(home, "Backups", "valheim", id)
	result := []string{}
	if !vhID.MatchString(id) || !directPath(base) {
		return result
	}
	entries, _ := os.ReadDir(base)
	for _, entry := range entries {
		path := filepath.Join(base, entry.Name())
		if entry.IsDir() && valheimStamp.MatchString(entry.Name()) && valheimWorldComplete(path) {
			result = append(result, entry.Name())
		}
	}
	sort.Sort(sort.Reverse(sort.StringSlice(result)))
	return result
}

// Restore to a fresh profile. Never overwrite the running or original save.
func valheimRestore(home string, req valheimRequest) (*valheimProfile, error) {
	root := filepath.Join(home, "Valheim")
	id := req.Profile.ID
	name := strings.TrimSpace(req.CopyName)
	if !vhName.MatchString(name) || !slices.Contains(valheimBackups(home, id), req.Backup) {
		return nil, errors.New("Choose a complete backup and give the restored world a new name.")
	}
	path := filepath.Join(home, "Backups", "valheim", id, req.Backup)
	p, err := valheimReadProfile(filepath.Join(root, id), id)
	if err != nil {
		return nil, err
	}
	if _, e := os.Lstat(path + ".json"); !os.IsNotExist(e) {
		if !directPath(path+".json") || !regularFile(path+".json") {
			return nil, errInvalid
		}
		raw, e := os.ReadFile(path + ".json")
		if e != nil || json.Unmarshal(raw, &p) != nil || !validValheim(p) || p.ID != id {
			return nil, errInvalid
		}
	}
	return placeValheim(home, p, path, name)
}

// placeValheim copies a complete save in under a fresh profile.
func placeValheim(home string, p valheimProfile, path, name string) (*valheimProfile, error) {
	root := filepath.Join(home, "Valheim")
	tmp, e := os.MkdirTemp(root, ".restore-")
	if e != nil {
		return nil, e
	}
	defer os.RemoveAll(tmp)
	dest := filepath.Join(tmp, "worlds_local")
	if e = copyServerFiles(context.Background(), path, dest, false); e != nil || !valheimWorldComplete(dest) {
		return nil, errors.New("Could not copy the backup. Check permissions and disk space.")
	}
	var key [12]byte
	if _, e = rand.Read(key[:]); e != nil {
		return nil, e
	}
	p.ID, p.Name = hex.EncodeToString(key[:]), name
	if e = writeValheim(filepath.Join(tmp, "profile.json"), p); e != nil {
		return nil, e
	}
	if e = os.Rename(tmp, filepath.Join(root, p.ID)); e != nil {
		return nil, e
	}
	return &p, nil
}
