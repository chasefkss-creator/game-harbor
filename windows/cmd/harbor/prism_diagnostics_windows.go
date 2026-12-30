package main

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"math"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync"
	"syscall"
	"time"
)

const (
	prismSample = 256 << 10
	prismAnchor = 4096
)

var (
	prismJVMDump     = regexp.MustCompile(`^hs_err_pid[0-9]+\.log$`)
	prismDiagnosisMu sync.Mutex
)

// The same Windows file ID can survive truncation. Verify a short digest
// immediately before the saved offset before treating a change as an append.
type prismCursor struct {
	File, Tail string
	Size       int64
}

type prismWatch struct {
	ID      string
	Started int64
	Files   map[string]prismCursor
}

type prismDiagnosticState struct {
	Watch    *prismWatch
	Good     map[string]string
	Repeated []string
}

func prismDigest(values ...string) string {
	raw, _ := json.Marshal(values)
	return fmt.Sprintf("%x", sha256.Sum256(raw))
}

// Save fingerprints only. Mod records can lack versions, so include the
// existing file token to catch replacement of a jar with the same name.
func prismComparison(instance *os.Root, id string) (map[string]string, bool, error) {
	state, err := readPrismState(instance, id)
	if err != nil {
		return nil, false, err
	}
	var mods []string
	for _, mod := range state.mods {
		if mod.Enabled {
			mods = append(mods, prismDigest(mod.ID, mod.Version))
		}
	}
	slices.Sort(mods)
	settings := func(keys ...string) string {
		var fields []string
		for _, key := range keys {
			fields = append(fields, prismSetting(state.config, key))
		}
		return prismDigest(fields...)
	}
	return map[string]string{
		"minecraft": prismDigest(state.profile.Minecraft),
		"loader":    prismDigest(state.profile.Loader),
		"java":      settings("OverrideJava", "OverrideJavaLocation", "JavaPath", "JavaVersion"),
		"memory":    settings("OverrideMemory", "MinMemAlloc", "MaxMemAlloc"),
		"mods":      prismDigest(mods...),
	}, state.linked != 0, nil
}

// Only the newest candidate from each instance-local source is sampled.
// Refuse oversized directories instead of choosing a partial result.
func newestPrismLog(folder *os.Root, pattern *regexp.Regexp, now int64) (string, error) {
	dir, err := folder.Open(".")
	if err != nil {
		return "", err
	}
	defer dir.Close()
	entries, err := dir.ReadDir(maxPrismFiles + 1)
	if err != nil && !errors.Is(err, io.EOF) {
		return "", err
	}
	if len(entries) > maxPrismFiles {
		return "", errPrismFolder
	}
	var latest int64
	var name string
	for _, entry := range entries {
		if !pattern.MatchString(entry.Name()) {
			continue
		}
		info, err := entry.Info()
		if err != nil {
			return "", err
		}
		stamp := info.ModTime().UnixMilli()
		if stamp <= now && (stamp > latest || stamp == latest && entry.Name() > name) {
			latest, name = stamp, entry.Name()
		}
	}
	return name, nil
}

func prismIdentity(info syscall.ByHandleFileInformation) string {
	return prismDigest(fmt.Sprint(info.VolumeSerialNumber, info.FileIndexHigh, info.FileIndexLow, info.CreationTime.Nanoseconds()))
}

func prismLogAnchor(f *os.File, end int64) (string, error) {
	raw := make([]byte, min(end, prismAnchor))
	if _, err := f.ReadAt(raw, end-int64(len(raw))); err != nil {
		return "", err
	}
	return fmt.Sprintf("%x", sha256.Sum256(raw)), nil
}

// Snapshot reads the boundary digest only. A later check never moves the
// cursor, so a failed attempt remains visible until the watch is cleared.
func prismEvidence(instance, game *os.Root, source string, snapshot bool, previous prismCursor, start, now int64) (prismCursor, prismAttempt, error) {
	var cursor prismCursor
	var attempt prismAttempt
	folder, name := game, ""
	var err error
	if source != "launcher" && game == nil {
		return cursor, attempt, nil
	}
	switch source {
	case "launcher":
		folder, name = instance, "launcher.log"
	case "log", "report":
		dir := "logs"
		if source == "report" {
			dir = "crash-reports"
		}
		folder, err = openPrismChild(game, dir)
		if err != nil {
			return cursor, attempt, err
		}
		defer folder.Close()
		name = "latest.log"
		if source == "report" {
			name, err = newestPrismLog(folder, prismReport, now)
		}
	case "jvm":
		name, err = newestPrismLog(folder, prismJVMDump, now)
	}
	if err != nil || name == "" {
		return cursor, attempt, err
	}
	f, size, token, err := openPrismToken(folder, name, math.MaxInt64)
	if err != nil {
		return cursor, attempt, err
	}
	defer f.Close()
	var info syscall.ByHandleFileInformation
	if err = syscall.GetFileInformationByHandle(syscall.Handle(f.Fd()), &info); err != nil {
		return cursor, attempt, err
	}
	stamp := info.LastWriteTime.Nanoseconds()
	// Some filesystems report a new creation time after every append.
	// Use the volume and file index for the log, plus the saved boundary
	// digest below. Keep the stronger instance identity for the watch itself.
	cursor.File = prismDigest(fmt.Sprint(info.VolumeSerialNumber, info.FileIndexHigh, info.FileIndexLow))
	cursor.Size = size
	if snapshot {
		cursor.Tail, err = prismLogAnchor(f, size)
		if err != nil {
			return cursor, attempt, err
		}
	} else if size > 0 && stamp/int64(time.Millisecond) >= start && stamp/int64(time.Millisecond) <= now {
		var offset int64
		if (previous.File == cursor.File || previous.File == prismIdentity(info)) && previous.Size > 0 && size >= previous.Size {
			tail, err := prismLogAnchor(f, previous.Size)
			if err != nil {
				return cursor, attempt, err
			}
			if tail == previous.Tail {
				offset = previous.Size
			}
		}
		if size > offset {
			head := source == "report" || source == "jvm"
			clipped := !head && size-offset > prismSample
			if clipped {
				offset = size - prismSample
			}
			raw := make([]byte, min(size-offset, prismSample))
			if _, err = f.ReadAt(raw, offset); err != nil {
				return cursor, attempt, err
			}
			if clipped {
				// The beginning of a chat or quoted example may be missing.
				_, raw, _ = bytes.Cut(raw, []byte("\n"))
			}
			attempt = parsePrismAttempt(source, stamp, raw)
		}
	}
	if after, err := prismToken(f, name); err != nil || after != token {
		return cursor, prismAttempt{}, errPrismChanged
	}
	return cursor, attempt, nil
}

func (d *prismDiagnosis) scan(instance *os.Root, watch *prismWatch, snapshot bool, start, now int64) ([]prismAttempt, error) {
	game, _, err := openPrismGame(instance)
	if err != nil {
		return nil, err
	}
	if game != nil {
		defer game.Close()
	}
	var attempts []prismAttempt
	if !snapshot {
		d.State = "no-log"
	}
	for _, source := range []string{"log", "report", "jvm", "launcher"} {
		var prev prismCursor
		if watch != nil {
			prev = watch.Files[source]
		}
		cursor, attempt, err := prismEvidence(instance, game, source, snapshot, prev, start, now)
		if errors.Is(err, fs.ErrNotExist) {
			continue
		}
		if err != nil {
			d.Skipped = true
			continue
		}
		if cursor.File == "" {
			continue
		}
		if snapshot {
			watch.Files[source] = cursor
			continue
		}
		if watch != nil {
			d.State = "unchanged"
		}
		if attempt.source != "" {
			attempts = append(attempts, attempt)
		}
	}
	return attempts, nil
}

func prismDiagnosisStart(instance *os.Root, watch *prismWatch, now int64) (int64, error) {
	raw, _, err := readPrismToken(instance, "instance.cfg", 1<<20)
	if err != nil {
		return 0, err
	}
	values, _, err := prismConfig(raw, nil)
	if err != nil {
		return 0, err
	}
	start := prismNumber(values["lastLaunchTime"])
	if start < 1e11 {
		start *= 1000
	}
	if watch != nil {
		start = max(start, watch.Started)
	}
	return max(start, now-7*86400000), nil
}

func diagnosePrism(home, id, op string) (prismDiagnosis, error) {
	prismDiagnosisMu.Lock()
	defer prismDiagnosisMu.Unlock()
	result := prismDiagnosis{State: "ready", Findings: []prismFinding{}, Changes: []string{}}
	dir, root, instance, err := openPrismInstance(id)
	if err != nil {
		return result, err
	}
	defer root.Close()
	defer instance.Close()

	// A newly created profile can reuse a previous profile's path.
	folder, err := instance.Open(".")
	if err != nil {
		return result, err
	}
	var info syscall.ByHandleFileInformation
	err = syscall.GetFileInformationByHandle(syscall.Handle(folder.Fd()), &info)
	folder.Close()
	if err != nil {
		return result, err
	}
	stateName := "prism-detective-" + prismDigest(strings.ToLower(filepath.Join(dir, id)), prismIdentity(info)) + ".json"
	var state prismDiagnosticState
	if op == "working" || op == "watch" {
		if err = os.MkdirAll(home, 0700); err != nil {
			return result, err
		}
	}
	store, storeErr := openPrismDir(home)
	if storeErr == nil {
		defer store.Close()
		raw, _, err := readPrismToken(store, stateName, 32<<10)
		if err == nil {
			if json.Unmarshal(raw, &state) != nil {
				return result, errors.New("Unable to read saved Crash Detective settings.")
			}
		} else if !errors.Is(err, fs.ErrNotExist) {
			return result, err
		}
	} else if !errors.Is(storeErr, fs.ErrNotExist) {
		return result, storeErr
	}
	now := time.Now().UnixMilli()
	switch op {
	case "watch":
		state.Watch = &prismWatch{ID: rand.Text(), Started: now, Files: map[string]prismCursor{}}
		_, err = result.scan(instance, state.Watch, true, now, now)
		if err == nil && result.Skipped {
			return result, errors.New("Couldn’t start watching. Close the game and check log access, then try again.")
		}
	case "clearwatch":
		state.Watch = nil
	case "clearbaseline":
		state.Good = nil
		state.Repeated = nil
	case "detectstatus":
	case "diagnose", "working":
		start, readErr := prismDiagnosisStart(instance, state.Watch, now)
		if readErr != nil {
			return result, readErr
		}
		attempts, readErr := result.scan(instance, state.Watch, false, start, now)
		if readErr != nil {
			return result, readErr
		}
		if op == "working" {
			result.State = "ready"
			var skipped bool
			state.Good, skipped, err = prismComparison(instance, id)
			result.Skipped = result.Skipped || skipped
			state.Repeated = nil
			for _, a := range attempts {
				for _, code := range a.causes {
					if !slices.Contains(state.Repeated, code) {
						state.Repeated = append(state.Repeated, code)
					}
				}
			}
			break
		}
		result.rank(attempts, state.Repeated...)
		if state.Good != nil {
			settings, skipped, readErr := prismComparison(instance, id)
			result.Skipped = result.Skipped || skipped || readErr != nil
			if readErr == nil {
				for _, key := range []string{"minecraft", "loader", "java", "memory", "mods"} {
					if state.Good[key] != settings[key] {
						result.Changes = append(result.Changes, key)
					}
				}
			}
		}
	default:
		return result, errInvalid
	}
	if err != nil {
		return result, err
	}
	result.Watching = state.Watch != nil
	result.Baseline = state.Good != nil
	if op == "detectstatus" || op == "diagnose" || store == nil {
		return result, nil
	}
	if !result.Watching && !result.Baseline {
		err = store.Remove(stateName)
		if errors.Is(err, fs.ErrNotExist) {
			err = nil
		}
		return result, err
	}
	raw, err := json.Marshal(state)
	if err != nil {
		return result, err
	}
	temp := ".detective-" + rand.Text()
	if err = writePrismBytes(context.Background(), store, temp, raw); err != nil {
		return result, err
	}
	defer store.Remove(temp)
	return result, store.Rename(temp, stateName)
}
