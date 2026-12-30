package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"sync"
	"time"
)

// The UI only gets opaque keys. Directory paths always come from a fresh
// enumeration of complete saves belonging to this specific profile.
type dedicatedCopy struct {
	Key, Label string
	src        string
	when       time.Time
	auto       bool // Made after a clean stop.
	pinned     bool // Clean-up skips it.
	fixed      bool // Clean-up never applies to it.
}

const dedicatedKeep = 6

func validRetention(keep int) bool {
	return keep == dedicatedKeep || keep == 12 || keep == 24
}

// An unreadable limit suspends rotation without affecting pins or the save.
func dedicatedRetention(room string) int {
	path := filepath.Join(room, "retention.json")
	info, err := os.Lstat(path)
	if os.IsNotExist(err) {
		return dedicatedKeep
	}
	if err != nil || !info.Mode().IsRegular() || info.Size() > 128 {
		return 0
	}
	raw, err := os.ReadFile(path)
	var keep int
	if err != nil || json.Unmarshal(raw, &keep) != nil || !validRetention(keep) {
		return 0
	}
	return keep
}

// Kept beside the backups folder, because that folder may hold only snapshots.
type dedicatedKept struct {
	Baseline int // Snapshots up to this one predate clean-up. Never remove them.
	Pinned   []string
}

// Held while pinning and cleaning up, so a pin cannot land halfway.
var keptMu sync.Mutex

func keptFile(room string) string { return filepath.Join(room, "harbor-kept.json") }

func readKept(room string) (dedicatedKept, bool, error) {
	var kept dedicatedKept
	raw, err := os.ReadFile(keptFile(room))
	if os.IsNotExist(err) {
		return kept, false, nil
	}
	if err == nil {
		err = json.Unmarshal(raw, &kept)
	}
	return kept, true, err
}

func snapshotNumbers(backups string) []int {
	entries, _ := os.ReadDir(backups)
	var numbers []int
	for _, d := range entries {
		if n, e := strconv.Atoi(d.Name()); e == nil && d.IsDir() && d.Name() == fmt.Sprintf("%08d", n) {
			numbers = append(numbers, n)
		}
	}
	return numbers
}

// startKeeping records which snapshots were there before clean-up existed.
func startKeeping(room string) error {
	keptMu.Lock()
	defer keptMu.Unlock()
	if _, found, err := readKept(room); found || err != nil {
		return err
	}
	kept := dedicatedKept{}
	if made := snapshotNumbers(filepath.Join(room, "backups")); len(made) > 0 {
		kept.Baseline = slices.Max(made)
	}
	return writeValheim(keptFile(room), kept)
}

// cleanSnapshots keeps the selected number of recent saves, the pinned ones and any from before
// clean-up existed. The newest is the world itself, so it always stays.
func cleanSnapshots(room string) {
	keptMu.Lock()
	defer keptMu.Unlock()
	kept, found, err := readKept(room)
	keep := dedicatedRetention(room)
	if !found || err != nil || keep == 0 {
		return
	}
	made := snapshotNumbers(filepath.Join(room, "backups"))
	slices.Sort(made)
	slices.Reverse(made)
	n := 0
	for _, number := range made {
		name := fmt.Sprintf("%08d", number)
		if number <= kept.Baseline || slices.Contains(kept.Pinned, name) {
			continue
		}
		if n++; n > keep {
			// Move it out first, so a half-removed snapshot is never resumed.
			gone := filepath.Join(room, "removed-"+name)
			if os.Rename(filepath.Join(room, "backups", name), gone) == nil {
				os.RemoveAll(gone)
			}
		}
	}
}

func pinDedicated(room, name string, on bool) error {
	if err := startKeeping(room); err != nil {
		return err
	}
	keptMu.Lock()
	defer keptMu.Unlock()
	if on && !directPath(filepath.Join(room, "backups", name)) {
		return errGone
	}
	kept, _, err := readKept(room)
	if err != nil {
		return err
	}
	kept.Pinned = slices.DeleteFunc(kept.Pinned, func(p string) bool { return p == name || !directPath(filepath.Join(room, "backups", p)) })
	if on {
		if len(kept.Pinned) >= maxPinned {
			return errPinned
		}
		kept.Pinned = append(kept.Pinned, name)
	}
	return writeValheim(keptFile(room), kept)
}

func dedicatedCopies(home, local string, room HostRoom) ([]dedicatedCopy, error) {
	if !room.Valid() || !directPath(home) {
		return nil, errInvalid
	}
	room.Resume = false
	_, next, err := roomSnapshot(local, room)
	if err != nil {
		return nil, err
	}
	copies := []dedicatedCopy{}
	kept, _, err := readKept(filepath.Dir(filepath.Dir(next)))
	if err != nil {
		return nil, err
	}
	for _, source := range []struct{ label, folder, pattern string }{
		{"Auto", filepath.Dir(next), "^[0-9]{8}$"},
		{"Backup", filepath.Join(home, "Backups", string(room.Game), room.ID), "^[0-9]{8}-[0-9]{6}-[a-zA-Z2-7]{8}$"},
	} {
		if !directPath(source.folder) {
			continue
		}
		names, err := os.ReadDir(source.folder)
		if err != nil {
			return nil, err
		}
		re := regexp.MustCompile(source.pattern)
		for _, entry := range names {
			if !entry.IsDir() || !re.MatchString(entry.Name()) {
				continue
			}
			path := filepath.Join(source.folder, entry.Name())
			if !directPath(path) || !completeSave(path, room.Game) {
				continue
			}
			info, err := entry.Info()
			if err != nil {
				return nil, err
			}
			auto := source.label == "Auto"
			number, _ := strconv.Atoi(entry.Name())
			copies = append(copies, dedicatedCopy{Key: source.label + "-" + entry.Name(), Label: source.label + " - " + info.ModTime().Local().Format("Jan 2, 2006 15:04:05") + " (" + entry.Name() + ")", src: path, when: info.ModTime(),
				auto: auto, pinned: auto && slices.Contains(kept.Pinned, entry.Name()), fixed: !auto || number <= kept.Baseline})
		}
	}
	slices.SortStableFunc(copies, func(a, b dedicatedCopy) int { return b.when.Compare(a.when) })
	return copies, nil
}

func restoreDedicated(home, local string, source, target HostRoom, key string) error {
	if source.Game != target.Game || source.ID == target.ID || source.Admin != target.Admin || !target.Valid() {
		return errInvalid
	}
	copies, e := dedicatedCopies(home, local, source)
	if e != nil {
		return e
	}
	for _, copy := range copies {
		if key != copy.Key {
			continue
		}
		return placeDedicated(local, copy.src, target)
	}
	return errors.New("That saved copy is no longer available. Refresh the list and choose again.")
}

// placeDedicated copies a complete save in as the first snapshot of a new room.
func placeDedicated(local, src string, target HostRoom) error {
	// Do not restore into an existing profile, even if it looks empty.
	if _, e := os.Lstat(filepath.Join(local, "GameHarborWorlds", string(target.Game), target.ID)); !os.IsNotExist(e) {
		return errInvalid
	}
	prior, next, e := roomSnapshot(local, target)
	if e != nil || prior != "" {
		return errInvalid
	}
	stage, e := os.MkdirTemp(filepath.Dir(filepath.Dir(next)), ".restore-")
	if e != nil {
		return e
	}
	defer os.RemoveAll(stage)
	if copyServerFiles(context.Background(), src, stage, false) != nil || !completeSave(stage, target.Game) {
		return errors.New("Could not restore that copy. Check free space. The original is unchanged.")
	}
	return os.Rename(stage, next)
}
