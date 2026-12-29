package main

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"time"
)

// The UI only gets opaque keys. Directory paths always come from a fresh
// enumeration of complete saves belonging to this specific profile.
type dedicatedCopy struct {
	Key, Label string
	src        string
	when       time.Time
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
			copies = append(copies, dedicatedCopy{source.label + "-" + entry.Name(), source.label + " - " + info.ModTime().Local().Format("Jan 2, 2006 15:04:05") + " (" + entry.Name() + ")", path, info.ModTime()})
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
		// Do not restore into an existing profile, even if it looks empty.
		if _, e = os.Lstat(filepath.Join(local, "GameHarborWorlds", string(target.Game), target.ID)); !os.IsNotExist(e) {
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
		if copyServerFiles(context.Background(), copy.src, stage, false) != nil || !completeSave(stage, target.Game) {
			return errors.New("Could not restore that copy. Check free space. The original is unchanged.")
		}
		return os.Rename(stage, next)
	}
	return errors.New("That saved copy is no longer available. Refresh the list and choose again.")
}
