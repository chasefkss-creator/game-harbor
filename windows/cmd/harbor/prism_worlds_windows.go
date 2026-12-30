package main

import (
	"bytes"
	"compress/gzip"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"fmt"
	"hash"
	"io"
	"io/fs"
	"log/slog"
	"math"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"golang.org/x/sys/windows"
)

const prismWorldStageMarker = "prism-world-stage"

var (
	prismWorldStage  = regexp.MustCompile(`^\.harbor-world-[A-Z2-7]{26}$`)
	prismWorldStamp  = regexp.MustCompile(`^(start|after|manual)-([0-9]{19})$`)
	prismWorldFolder = regexp.MustCompile(`^[^.\/:*?"<>|][^\/:*?"<>|]*$`)
	prismWorldName   = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9 _-]{0,39}$`)
	errPrismChecksum = errors.New("This copy no longer matches its saved checksum. Try another copy.")
	prismGameBusy    = func(dir string) error { return prismProcessBusy(dir, true) }
	prismReport      = regexp.MustCompile(`^crash-\d{4}-\d\d-\d\d_\d\d\.\d\d\.\d\d-(client|server)\.txt$`)
)

type prismWorldProfile struct {
	Instance string `json:"instance"`
	World    string `json:"world"`
}

func prismCrashAt(instance *os.Root, launched, now int64) int64 {
	if launched < 1e11 {
		launched *= 1000
	}
	if launched <= 0 || launched > now {
		return 0
	}
	game, _, err := openPrismGame(instance)
	if err != nil || game == nil {
		return 0
	}
	defer game.Close()
	reports, err := openPrismChild(game, "crash-reports")
	if err != nil {
		return 0
	}
	defer reports.Close()
	entries, err := fs.ReadDir(reports.FS(), ".")
	if err != nil {
		return 0
	}
	var latest int64
	for _, entry := range entries {
		if !prismReport.MatchString(entry.Name()) {
			continue
		}
		info, err := entry.Info()
		if err == nil && info.Mode().IsRegular() && directPath(filepath.Join(reports.Name(), entry.Name())) {
			stamp := info.ModTime().UnixMilli()
			if stamp >= launched && stamp <= now {
				latest = max(latest, stamp)
			}
		}
	}
	return latest
}

func prismWorldBase(home string) string {
	return filepath.Join(home, "prism-world-backups")
}

func validPrismWorldFolder(name string) bool {
	return len(name) <= 255 && utf8.ValidString(name) && !strings.ContainsFunc(name, func(r rune) bool { return !unicode.IsPrint(r) }) &&
		!strings.HasSuffix(name, ".") && !strings.HasSuffix(name, " ") &&
		prismWorldFolder.MatchString(name) && !prismDevice.MatchString(strings.TrimRight(strings.SplitN(name, ".", 2)[0], " "))
}

func prismWorldDirs(path string) ([]string, error) {
	root, err := openPrismDir(path)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	defer root.Close()
	entries, err := fs.ReadDir(root.FS(), ".")
	if err != nil {
		return nil, err
	}
	var dirs []string
	for _, entry := range entries {
		if entry.IsDir() && validPrismWorldFolder(entry.Name()) {
			dirs = append(dirs, entry.Name())
		}
	}
	return dirs, nil
}

func prismLiveWorlds(instance *os.Root, strict bool) (string, map[string]string, error) {
	folder, rows, skipped, err := prismFiles(instance, "worlds")
	if err != nil || folder == nil {
		return "", nil, err
	}
	defer folder.Close()
	worlds := make(map[string]string, len(rows))
	for _, row := range rows {
		if validPrismWorldFolder(row.Name) {
			worlds[row.Name] = row.ID
		} else {
			skipped++
		}
	}
	if strict && skipped != 0 {
		return folder.Name(), worlds, errors.New("Some save folders are linked, unreadable or have unsupported names.")
	}
	return folder.Name(), worlds, nil
}

func (a *app) savedPrism() ([]savedWorld, error) {
	base := prismWorldBase(a.home)
	stored, err := prismWorldDirs(base)
	if err != nil {
		return nil, prismFailure(err)
	}
	instances := map[string]string{}
	for _, id := range stored {
		instances[id] = id
	}
	if dir, err := prismInstances(); err == nil {
		if ids, err := prismWorldDirs(dir); err == nil {
			for _, id := range ids {
				instances[id] = id
			}
		}
	}
	var result []savedWorld
	for id, label := range instances {
		if !validPrismID(id) {
			continue
		}
		var live map[string]string
		if _, root, instance, err := openPrismInstance(id); err == nil {
			if profile, err := readPrismProfile(instance, id); err == nil {
				label = profile.Name
				_, live, _ = prismLiveWorlds(instance, false)
			}
			instance.Close()
			root.Close()
		}
		history, err := prismWorldDirs(filepath.Join(base, id))
		if err != nil {
			continue
		}
		names := map[string]bool{}
		for _, name := range history {
			names[name] = false
		}
		for name := range live {
			names[name] = true
		}
		for name, exists := range names {
			folder := filepath.Join(base, id, name)
			keys, err := prismWorldDirs(folder)
			if err != nil {
				continue
			}
			sum := sha256.Sum256([]byte(id + "\x00" + name))
			w := savedWorld{Game: "prism", ID: fmt.Sprintf("%x", sum), Name: name, Instance: label,
				CanBackup: exists, profile: prismWorldProfile{Instance: id, World: name}}
			if !exists {
				w.Status = "gone"
			}
			for _, key := range keys {
				fields := prismWorldStamp.FindStringSubmatch(key)
				if fields == nil {
					continue
				}
				path := filepath.Join(folder, key)
				at, _ := strconv.ParseInt(fields[2], 10, 64)
				w.Copies = append(w.Copies, savedCopy{ID: key, At: at / 1e6, Bytes: copySize(path), Kind: fields[1],
					Pinned: regularFile(path + pinSuffix), Fixed: fields[1] == "manual", path: path})
			}
			result = append(result, w)
		}
	}
	return result, nil
}

// The source fingerprint uses filesystem metadata. The checksum instead frames
// sorted entries as D name NUL ... E or F name NUL size NUL bytes.
type prismWorldCheck struct {
	hash.Hash
	progress func(int64)
	saved    bool
}

func (check prismWorldCheck) Write(data []byte) (int, error) {
	if check.progress != nil {
		check.progress(int64(len(data)))
	}
	return check.Hash.Write(data)
}

// A nil target checks the files in place without making a copy.
func (check prismWorldCheck) walk(ctx context.Context, source, target *os.Root) error {
	before, err := source.Stat(".")
	if err != nil {
		return err
	}
	entries, err := fs.ReadDir(source.FS(), ".")
	if err != nil {
		return err
	}
	for _, entry := range entries {
		name := entry.Name()
		if strings.EqualFold(name, "session.lock") {
			if check.saved {
				return errors.New("This copy contains a Minecraft session lock. Try another copy.")
			}
			continue
		}
		if err := ctx.Err(); err != nil {
			return err
		}
		if entry.IsDir() {
			fmt.Fprintf(check.Hash, "D%s\x00", name)
			src, err := openPrismChild(source, name)
			if err != nil {
				return err
			}
			var dst *os.Root
			if target != nil {
				if err = target.Mkdir(name, 0700); err == nil {
					dst, err = openPrismChild(target, name)
				}
			}
			if err == nil {
				err = check.walk(ctx, src, dst)
			}
			if dst != nil {
				dst.Close()
			}
			src.Close()
			if err != nil {
				return err
			}
			continue
		}
		if !directPath(filepath.Join(source.Name(), name)) {
			return errPrismLink
		}
		file, size, previous, err := openPrismToken(source, name, math.MaxInt64-1)
		if err != nil {
			return err
		}
		fmt.Fprintf(check.Hash, "F%s\x00%d\x00", name, size)
		if target != nil {
			err = writePrism(ctx, target, name, io.TeeReader(file, check), size)
		} else {
			var n int64
			n, err = io.Copy(check, io.LimitReader(prismReader{ctx, file}, size+1))
			if err == nil && n != size {
				err = errPrismChanged
			}
		}
		after, tokenErr := prismToken(file, name)
		file.Close()
		if err != nil {
			return err
		}
		if tokenErr != nil || after != previous {
			return errPrismChanged
		}
	}
	after, err := source.Stat(".")
	if err != nil || !before.ModTime().Equal(after.ModTime()) {
		return errPrismChanged
	}
	check.Hash.Write([]byte("E"))
	return nil
}

func expectedPrismChecksum(source string) (string, error) {
	key := filepath.Base(source)
	if !prismWorldStamp.MatchString(key) {
		return "", nil // Drive imports have their own manifest.
	}
	root, err := openPrismDir(filepath.Dir(source))
	if err != nil {
		return "", err
	}
	defer root.Close()
	raw, _, err := readPrismToken(root, key+".sha256", 64)
	if errors.Is(err, fs.ErrNotExist) {
		return "", nil // Older copies have no checksum.
	}
	if _, decodeErr := hex.DecodeString(string(raw)); err != nil || decodeErr != nil || len(raw) != 64 {
		return "", errors.New("The saved checksum cannot be read. Try another copy.")
	}
	return string(raw), nil
}

func checkPrismLevel(src *os.Root) error {
	content, size, _, err := openPrismToken(src, "level.dat", math.MaxInt64)
	if err == nil {
		content.Close()
	}
	if err != nil || size == 0 {
		return errors.New("This Minecraft save is incomplete.")
	}
	return nil
}

func verifyPrismWorld(ctx context.Context, source, contents string, progress func(int64)) (string, error) {
	prismMu.Lock()
	defer prismMu.Unlock()
	src, err := openPrismDir(contents)
	if err != nil {
		return "", prismFailure(err)
	}
	defer src.Close()
	if err := checkPrismLevel(src); err != nil {
		return "", err
	}
	expected, err := expectedPrismChecksum(source)
	if err != nil {
		return "", prismFailure(err)
	}
	before, err := inventoryPrismWorld(ctx, src)
	if err != nil {
		return "", prismFailure(err)
	}
	check := prismWorldCheck{Hash: sha256.New(), progress: progress, saved: true}
	if err := check.walk(ctx, src, nil); err != nil {
		return "", prismFailure(err)
	}
	after, err := inventoryPrismWorld(ctx, src)
	if err != nil || after != before {
		return "", errors.New("The copy changed during verification. Check it again.")
	}
	if expected == "" {
		return "Basic check only. The files are readable, but there is no saved checksum to compare.", nil
	}
	if hex.EncodeToString(check.Sum(nil)) != expected {
		return "", errPrismChecksum
	}
	return "Checksum matched. The files are unchanged since backup. Open the restored world in Minecraft to check gameplay.", nil
}

type prismWorldInventory struct {
	fingerprint string
	size        int64
}

func inventoryPrismWorld(ctx context.Context, root *os.Root) (prismWorldInventory, error) {
	var inv prismWorldInventory
	digest := sha256.New()
	err := fs.WalkDir(root.FS(), ".", func(rel string, entry fs.DirEntry, err error) error {
		if err != nil || rel == "." {
			return err
		}
		if err := ctx.Err(); err != nil {
			return err
		}
		if strings.EqualFold(entry.Name(), "session.lock") && !entry.IsDir() {
			return nil
		}
		local, err := filepath.Localize(rel)
		if err != nil || !directPath(filepath.Join(root.Name(), local)) {
			return errPrismLink
		}
		info, err := root.Lstat(local)
		if err != nil || !info.IsDir() && !info.Mode().IsRegular() {
			return errPrismLink
		}
		if info.Mode().IsRegular() {
			f, size, token, err := openPrismToken(root, local, math.MaxInt64-1)
			if err != nil {
				return err
			}
			f.Close()
			inv.size += size
			fmt.Fprintln(digest, token)
		}
		fmt.Fprintf(digest, "%q %d %d %d\n", rel, info.Mode(), info.Size(), info.ModTime().UnixNano())
		return nil
	})
	inv.fingerprint = fmt.Sprintf("%x", digest.Sum(nil))
	return inv, err
}

func sweepPrismWorldStages(target *os.Root, backups bool) {
	entries, err := fs.ReadDir(target.FS(), ".")
	if err != nil {
		return
	}
	cutoff := time.Now().Add(-48 * time.Hour)
	for _, entry := range entries {
		name := entry.Name()
		stage := prismWorldStage.MatchString(name)
		retired, old := strings.CutPrefix(name, ".retired-")
		if !entry.IsDir() || !stage && !(backups && old && prismWorldStamp.MatchString(retired)) {
			continue
		}
		info, err := entry.Info()
		if err != nil || !info.ModTime().Before(cutoff) {
			continue
		}
		if stage {
			child, err := openPrismChild(target, name)
			if err != nil {
				continue
			}
			raw, err := readPrism(child, ".stage", int64(len(prismWorldStageMarker)))
			child.Close()
			if err != nil || string(raw) != prismWorldStageMarker {
				continue
			}
		}
		_ = target.RemoveAll(name)
	}
}

func publishPrismWorld(ctx context.Context, source, parent, name string, guard func() error, inventory prismWorldInventory) error {
	src, err := openPrismDir(source)
	if err != nil {
		return err
	}
	defer src.Close()
	if err := checkPrismLevel(src); err != nil {
		return err
	}
	target, err := openPrismDir(parent)
	if err != nil {
		return err
	}
	defer target.Close()
	backup := inventory.fingerprint != ""
	sweepPrismWorldStages(target, backup)
	var expected string
	if !backup {
		expected, err = expectedPrismChecksum(source)
		if err != nil {
			return err
		}
		inventory, err = inventoryPrismWorld(ctx, src)
		if err != nil {
			return err
		}
	}
	free, err := prismFree(parent)
	if err != nil {
		return err
	}
	if free < uint64(inventory.size)+(64<<20) {
		return errors.New("There is not enough free space to copy this world.")
	}
	temp := ".harbor-world-" + rand.Text()
	if err := target.Mkdir(temp, 0700); err != nil {
		return err
	}
	defer target.RemoveAll(temp)
	stage, err := openPrismChild(target, temp)
	if err != nil {
		return err
	}
	if err := writePrismBytes(ctx, stage, ".stage", []byte(prismWorldStageMarker)); err != nil {
		stage.Close()
		return err
	}
	if err := stage.Mkdir("world", 0700); err != nil {
		stage.Close()
		return err
	}
	check := prismWorldCheck{Hash: sha256.New(), saved: expected != ""}
	world, err := openPrismChild(stage, "world")
	if err == nil {
		err = check.walk(ctx, src, world)
		world.Close()
	}
	stage.Close()
	if err != nil {
		return err
	}
	updated, err := inventoryPrismWorld(ctx, src)
	if err != nil {
		return err
	}
	if updated != inventory {
		return errPrismChanged
	}
	sum := hex.EncodeToString(check.Sum(nil))
	if expected != "" && sum != expected {
		return errPrismChecksum
	}
	from, err := windows.UTF16PtrFromString(filepath.Join(parent, temp, "world"))
	if err != nil {
		return err
	}
	to, err := windows.UTF16PtrFromString(filepath.Join(parent, name))
	if err != nil {
		return err
	}
	// Publish the checksum first so a new copy can never appear as a legacy copy.
	published := false
	if backup {
		if err := prismNameFree(target, name); err != nil {
			return err
		}
		if err := writePrismBytes(ctx, target, name+".sha256", []byte(sum)); err != nil {
			return err
		}
		defer func() {
			if !published {
				_ = target.Remove(name + ".sha256")
			}
		}()
	}
	// Scanners can briefly hold new files. Never replace an existing save.
	for attempt := 0; ; attempt++ {
		if err := ctx.Err(); err != nil {
			return err
		}
		if err := guard(); err != nil {
			return err
		}
		if err := prismNameFree(target, name); err != nil {
			return err
		}
		if !directPath(parent) {
			return errPrismLink
		}
		err = windows.MoveFile(from, to)
		published = err == nil
		if attempt >= 20 || (!errors.Is(err, windows.ERROR_SHARING_VIOLATION) && !errors.Is(err, windows.ERROR_ACCESS_DENIED)) {
			return err
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(250 * time.Millisecond):
		}
	}
}

func prismWorldSnapshot(ctx context.Context, home, id, source, kind string, guard func() error) error {
	folder := filepath.Join(prismWorldBase(home), id, filepath.Base(source))
	// Create children through a checked root so an existing junction is never followed.
	root, err := openPrismDir(home)
	if err != nil {
		return err
	}
	defer root.Close()
	at := root
	for _, part := range []string{filepath.Base(prismWorldBase(home)), id, filepath.Base(source)} {
		if err := at.Mkdir(part, 0700); err != nil && !errors.Is(err, fs.ErrExist) {
			return err
		}
		next, err := openPrismChild(at, part)
		if err != nil {
			return err
		}
		at = next
		defer at.Close()
	}
	src, err := openPrismDir(source)
	if err != nil {
		return err
	}
	inv, err := inventoryPrismWorld(ctx, src)
	src.Close()
	if err != nil {
		return err
	}
	existing, err := prismWorldDirs(folder)
	if err != nil {
		return err
	}
	var previous []string
	var lastAfter string
	for _, key := range existing {
		fields := prismWorldStamp.FindStringSubmatch(key)
		if fields == nil {
			continue
		}
		if fields[1] == kind {
			previous = append(previous, key)
		}
		if fields[1] == "after" && fields[2] > lastAfter {
			lastAfter = fields[2]
		}
	}
	slices.Sort(previous)
	if kind != "manual" && len(previous) > 0 {
		raw, err := readPrism(at, previous[len(previous)-1]+".source", 128)
		if err == nil && string(raw) == inv.fingerprint {
			return nil
		}
	}
	key := fmt.Sprintf("%s-%019d", kind, time.Now().UnixNano())
	if err := publishPrismWorld(ctx, source, folder, key, guard, inv); err != nil {
		return err
	}
	if kind == "manual" {
		return nil
	}
	if err := writePrismBytes(ctx, at, key+".source", []byte(inv.fingerprint)); err != nil {
		slog.Warn("Could not record the source of a Prism backup")
	}
	var protected string
	if kind == "start" {
		for _, k := range append(previous, key) {
			if strings.TrimPrefix(k, "start-") > lastAfter {
				protected = k
				break
			}
		}
	}
	kept := 1 // The new copy is included in the limit unless it is the protected copy.
	if key == protected {
		kept = 0
	}
	for _, key := range slices.Backward(previous) {
		path := filepath.Join(folder, key)
		if key == protected || regularFile(path+pinSuffix) {
			continue
		}
		kept++
		if kept > 3 {
			hidden := ".retired-" + key
			if err := at.Rename(key, hidden); err == nil {
				copySizes.Delete(path)
				_ = at.RemoveAll(hidden)
				_ = at.Remove(key + ".source")
				_ = at.Remove(key + ".sha256")
			}
		}
	}
	return nil
}

func manualPrismWorld(ctx context.Context, home string, p prismWorldProfile) error {
	prismMu.Lock()
	defer prismMu.Unlock()
	dir, root, instance, err := openPrismInstance(p.Instance)
	if err != nil {
		return err
	}
	defer root.Close()
	defer instance.Close()
	if err := prismBusy(dir); err != nil {
		return err
	}
	saves, worlds, err := prismLiveWorlds(instance, false)
	if err != nil {
		return err
	}
	if _, exists := worlds[p.World]; !exists {
		return errGone
	}
	return prismWorldSnapshot(ctx, home, p.Instance, filepath.Join(saves, p.World), "manual", func() error { return prismBusy(dir) })
}

func restorePrismWorld(ctx context.Context, source string, p prismWorldProfile, name string) error {
	if !safePrismFile(name, prismWorldName) || name != strings.TrimSpace(name) {
		return errors.New("Use 1–40 letters, numbers, spaces, underscores or hyphens for the save folder.")
	}
	prismMu.Lock()
	defer prismMu.Unlock()
	dir, root, instance, err := openPrismInstance(p.Instance)
	if errors.Is(err, fs.ErrNotExist) {
		return fmt.Errorf("Set up the %s instance in Prism before restoring this save.", p.Instance)
	}
	if err != nil {
		return err
	}
	defer root.Close()
	defer instance.Close()
	if _, err := readPrismProfile(instance, p.Instance); err != nil {
		return err
	}
	if err := prismBusy(dir); err != nil {
		return err
	}
	game, _, err := openPrismGame(instance)
	if err != nil {
		return err
	}
	if game == nil {
		return errors.New("Open this instance in Prism once to set up its game folder.")
	}
	defer game.Close()
	if err := game.Mkdir("saves", 0700); err != nil && !errors.Is(err, fs.ErrExist) {
		return err
	}
	return publishPrismWorld(ctx, source, filepath.Join(game.Name(), "saves"), name, func() error { return prismBusy(dir) }, prismWorldInventory{})
}

func finishPrismPlay(home, id string, before prismProfile, baseline map[string]string, wait func() error) {
	exited := make(chan error, 1)
	go func() { exited <- wait() }()
	ticker := time.NewTicker(2 * time.Second)
	defer ticker.Stop()
	timeout := time.NewTimer(24 * time.Hour)
	defer timeout.Stop()
	for {
		select {
		case err := <-exited:
			if err != nil {
				return
			}
			timeout.Reset(time.Minute)
		case <-ticker.C:
			done, err := snapshotPrismAfterPlay(home, id, before, baseline)
			if err != nil {
				slog.Warn("Could not save a Prism world after play")
			}
			if done || err != nil {
				return
			}
		case <-timeout.C:
			return
		}
	}
}

func snapshotPrismAfterPlay(home, id string, before prismProfile, baseline map[string]string) (bool, error) {
	prismMu.Lock()
	defer prismMu.Unlock()
	dir, root, instance, err := openPrismInstance(id)
	if err != nil {
		return true, err
	}
	defer root.Close()
	defer instance.Close()
	if prismGameBusy(dir) != nil {
		return false, nil
	}
	profile, err := readPrismProfile(instance, id)
	if err != nil {
		return false, nil // Prism may be rewriting instance.cfg.
	}
	if profile.LastPlayed <= before.LastPlayed || profile.PlayTime <= before.PlayTime {
		return false, nil
	}
	if prismCrashAt(instance, profile.LastPlayed, time.Now().UnixMilli()) != 0 {
		return false, nil
	}
	guard := func() error {
		if err := prismGameBusy(dir); err != nil {
			return err
		}
		current, err := readPrismProfile(instance, id)
		if err != nil {
			return err
		}
		if current.LastPlayed != profile.LastPlayed || prismCrashAt(instance, profile.LastPlayed, time.Now().UnixMilli()) != 0 {
			return errPrismChanged
		}
		return nil
	}
	saves, worlds, err := prismLiveWorlds(instance, false)
	if err != nil {
		return true, err
	}
	var failures []error
	for name, token := range worlds {
		if baseline[name] != token {
			if err := prismWorldSnapshot(context.Background(), home, id, filepath.Join(saves, name), "after", guard); err != nil {
				failures = append(failures, err)
			}
		}
	}
	return true, errors.Join(failures...)
}

// Keep the launch target on this PC. Only the opaque ID comes back from the page.
type restoredWorld struct {
	ID              string `json:"id"`
	Instance        string `json:"instance"`
	Label           string `json:"label"`
	Folder          string `json:"folder"`
	Title           string `json:"title"`
	revision, token string
}

func restoredPrismWorld(id, name string) *restoredWorld {
	prismMu.Lock()
	defer prismMu.Unlock()
	_, root, instance, err := openPrismInstance(id)
	if err != nil {
		return nil
	}
	defer root.Close()
	defer instance.Close()
	state, err := readPrismState(instance, id)
	if err != nil || state.linked != 0 {
		return nil
	}
	saves, worlds, err := prismLiveWorlds(instance, false)
	if err != nil || worlds[name] == "" {
		return nil
	}
	target := &restoredWorld{ID: rand.Text(), Instance: id, Label: state.profile.Name, Folder: name, revision: state.revision, token: worlds[name]}
	world, err := openPrismDir(filepath.Join(saves, name))
	if err == nil {
		defer world.Close()
		if raw, token, err := readPrismToken(world, "level.dat", 2<<20); err == nil && token == target.token {
			target.Title = prismLevelTitle(raw)
		}
	}
	return target
}

// Read only Data.LevelName from a bounded gzip NBT stream. Skip unfamiliar or
// damaged metadata without affecting a successful restore.
func prismLevelTitle(raw []byte) string { return prismLevelField(raw, false) }

func prismLevelField(raw []byte, version bool) string {
	stream, err := gzip.NewReader(bytes.NewReader(raw))
	if err != nil {
		return ""
	}
	defer stream.Close()
	data, err := io.ReadAll(io.LimitReader(stream, (8<<20)+1))
	if err != nil || len(data) > 8<<20 {
		return ""
	}
	r := levelReader{data: data, budget: 100000}
	if r.number(1) != 10 {
		return ""
	}
	r.text()
	r.version = version
	title := r.visit(10, 0, "")
	if !r.bad && utf8.ValidString(title) && utf8.RuneCountInString(title) <= 256 &&
		!strings.ContainsFunc(title, func(c rune) bool { return !unicode.IsPrint(c) }) {
		return title
	}
	return ""
}

type levelReader struct {
	version bool
	data    []byte
	budget  int
	bad     bool
}

func (r *levelReader) take(n int) []byte {
	if n < 0 || n > len(r.data) {
		r.bad = true
		return nil
	}
	b := r.data[:n]
	r.data = r.data[n:]
	return b
}

func (r *levelReader) number(size int) int {
	b := r.take(size)
	if r.bad {
		return 0
	}
	switch size {
	case 1:
		return int(b[0])
	case 2:
		return int(binary.BigEndian.Uint16(b))
	default:
		return int(binary.BigEndian.Uint32(b))
	}
}

func (r *levelReader) text() string { return string(r.take(r.number(2))) }

func (r *levelReader) visit(tag, depth int, section string) string {
	r.budget--
	if depth > 32 || r.budget < 0 {
		r.bad = true
		return ""
	}
	switch tag {
	case 1, 2, 3, 4, 5, 6:
		r.take([]int{0, 1, 2, 4, 8, 4, 8}[tag])
	case 7, 11, 12:
		width := 1
		if tag == 11 {
			width = 4
		} else if tag == 12 {
			width = 8
		}
		count := r.number(4)
		if count > len(r.data)/width {
			r.bad = true
			return ""
		}
		r.take(count * width)
	case 8:
		r.take(r.number(2))
	case 9:
		item, count := r.number(1), r.number(4)
		if count > r.budget {
			r.bad = true
			return ""
		}
		for i := 0; i < count && !r.bad; i++ {
			r.visit(item, depth+1, "")
		}
	case 10:
		for !r.bad {
			kind := r.number(1)
			if kind == 0 {
				break
			}
			key := r.text()
			if kind == 8 && ((section == "version" && key == "Name") || (!r.version && section == "data" && key == "LevelName")) {
				return r.text()
			}
			child := ""
			if depth == 0 && key == "Data" {
				child = "data"
			}
			if r.version && section == "data" && key == "Version" {
				child = "version"
			}
			if title := r.visit(kind, depth+1, child); title != "" {
				return title
			}
		}
	default:
		r.bad = true
	}
	return ""
}
