package main

import (
	"archive/zip"
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"crypto/sha512"
	_ "embed"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"
	"unicode"
	"unicode/utf8"
	"unsafe"

	"gameharbor/windows/internal/packhub"
	"gameharbor/windows/internal/social"
	"golang.org/x/sys/windows"
)

//go:embed prism.js
var prismJS string

const (
	maxPrismTotal   = 1536 << 20
	maxPrismCopy    = 512 // Plain copies.
	maxPrismAdded   = 500 // Copies with added mods, matching the server limit.
	maxPrismFiles   = 2048
	maxPrismRecords = 1024
	maxPrismRecord  = 64 << 10
	prismReserve    = 1 << 30
)

var (
	prismNewName = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9 _+-]{0,47}$`)
	prismJarName = regexp.MustCompile(`^[a-zA-Z0-9_+@() .\[\],!~-]{1,156}\.jar$`)
	prismRecord  = regexp.MustCompile(`^[a-zA-Z0-9_+@() .\[\],!~-]{1,156}\.pw\.toml$`)
	prismDevice  = regexp.MustCompile(`(?i)^(?:CON|PRN|AUX|NUL|COM[0-9]|LPT[0-9])$`)
	prismField   = regexp.MustCompile(`^([A-Za-z0-9_-]+)\s*=\s*(.*)$`)
	prismTerm    = regexp.MustCompile(`^(>=|<=|=|>|<)?(\d+(?:\.\d+){1,3})(\.[xX*])?$`)

	prismPackKeys = []string{"ManagedPack", "ManagedPackID", "ManagedPackName", "ManagedPackType",
		"ManagedPackVersionID", "ManagedPackVersionName", "iconKey"}
	prismOtherKeys = []string{"OverrideMemory", "MinMemAlloc", "MaxMemAlloc", "name", "InstanceType", "lastLaunchTime", "totalTimePlayed"}

	errPrismChanged = errors.New("This profile changed. Refresh it and try again.")
	errPrismName    = errors.New("Use 1–48 letters, numbers, spaces, plus signs, underscores or hyphens.")
	errPrismTaken   = errors.New("That instance name is already in use.")
	errPrismLink    = errors.New("Linked files and folders aren’t supported. Use a normal folder in Prism.")

	prismMu    sync.Mutex // Serializes every change to a Prism folder.
	prismPlans = struct {
		sync.Mutex
		rows map[string]prismPlan
	}{rows: map[string]prismPlan{}}

	// Replaced by tests.
	prismBusy      = prismRunning
	prismDownloads = func() (string, error) { return windows.KnownFolderPath(windows.FOLDERID_Downloads, 0) }
	prismStart     = startPrism

	prismSettingsCopy = copyPrismSettings

	prismKernel = windows.NewLazySystemDLL("kernel32.dll")
	prismNT     = windows.NewLazySystemDLL("ntdll.dll")
	prismUser   = windows.NewLazySystemDLL("user32.dll")

	prismStartup = 3 * time.Minute // Large packs can take a while to open a window.
	prismShown   struct {
		sync.Mutex
		pids map[uint32]bool
	}
)

type prismRequest struct {
	Pack                                                            packhub.Request
	Ref, Slug, Project, Release, Game                               string
	Job, Instance, Revision, Mod, Name, File, Plan, Section, Source string
	Check, Target                                                   string
	IDs                                                             []string
	Minimum, Maximum                                                int
	Enabled, Override                                               *bool
	Confirm, SkipBackup, Resources, Shaders, CopyMemory             bool
}

type prismPlan struct {
	instance, revision, file, token, sum string
	expires                              time.Time
}

type prismToolMod struct {
	ID      string `json:"id"` // Identifies this exact file, not the mod.
	File    string `json:"file"`
	Name    string `json:"name"`
	Version string `json:"version"`
	Enabled bool   `json:"enabled"`
	Size    int64  `json:"size"`
	actual  string
}

type prismState struct {
	profile          prismProfile
	config, manifest []byte
	configToken      string
	values           map[string]string
	game, revision   string
	mods             []prismToolMod
	linked           int
}

// prismTools runs disk work in the shared mod jobs. The page polls for results.
func (a *app) prismTools(op, raw string) (any, error) {
	var q prismRequest
	if raw == "" {
		raw = "{}"
	}
	decoder := json.NewDecoder(strings.NewReader(raw))
	decoder.DisallowUnknownFields()
	if len(raw) > 8192 || decoder.Decode(&q) != nil || decoder.Decode(new(any)) != io.EOF {
		return nil, errors.New("Check your Prism selection and try again.")
	}
	if q.SkipBackup && op != "launch" || (q.Resources || q.Shaders || q.CopyMemory) && op != "updatecopy" {
		return nil, errInvalid
	}
	home := a.home
	job := func(limit time.Duration, work func(context.Context) (any, error)) (any, error) {
		return startModJob(limit, func(ctx context.Context) (any, error) {
			value, err := work(ctx)
			return value, prismFailure(err)
		})
	}
	switch op {
	case "assetsearch", "assetreview", "assetsave":
		return job(10*time.Minute, func(ctx context.Context) (any, error) { return prismAssets(ctx, op, q) })
	case "packhub":
		return a.packHub(q.Pack)
	case "handoff", "imports":
		return job(time.Minute, func(context.Context) (any, error) { return prismHandoff(op, q) })
	case "poll":
		return a.pollModJob(q.Job)
	case "list":
		return job(20*time.Second, func(context.Context) (any, error) {
			data, err := prismProfiles()
			if err == nil {
				ids, _ := prismFavourites(home, "", nil)
				data.(map[string]any)["favourites"] = ids
				enrichPrismLibrary(data.(map[string]any))
			}
			return data, err
		})
	case "favourite":
		if q.Enabled == nil || q.Instance == "" || len(q.Instance) > 1024 || strings.ContainsAny(q.Instance, "/\\:\r\n\x00") {
			return nil, errInvalid
		}
		ids, err := prismFavourites(home, q.Instance, q.Enabled)
		return map[string]any{"favourites": ids}, err
	case "inspect":
		return job(time.Minute, func(context.Context) (any, error) { return inspectPrism(q.Instance) })
	case "leftovers":
		return job(time.Minute, listPrismLeftovers)
	case "leftover", "endleftover":
		if !q.Confirm {
			return nil, errors.New("Confirm which game to end first.")
		}
		// Windows owns the confirmation dialog on the dashboard thread.
		value, err := a.recoverPrismLeftover(q.Check, op == "endleftover")
		return value, prismFailure(err)
	case "clientruntime", "liveevents":
		return job(20*time.Second, func(context.Context) (any, error) { return prismClient(q.Instance, op) })
	case "watch", "diagnose", "detectstatus", "working", "clearwatch", "clearbaseline":
		return job(time.Minute, func(context.Context) (any, error) {
			return diagnosePrism(home, q.Instance, op)
		})
	case "identify":
		return job(3*time.Minute, func(ctx context.Context) (any, error) {
			return sourceClient{key: a.curseKey()}.identify(ctx, q)
		})
	case "updates", "updateplan", "updatecopy":
		if !q.Confirm {
			return nil, errors.New("Confirm the update step first.")
		}
		c := sourceClient{key: a.curseKey()}
		switch op {
		case "updates":
			return job(3*time.Minute, func(ctx context.Context) (any, error) { return c.checkUpdates(ctx, q) })
		case "updateplan":
			return job(5*time.Minute, func(ctx context.Context) (any, error) { return c.planUpdates(ctx, q) })
		}
		plan, err := takeUpdatePlan(q)
		if err != nil {
			return nil, err
		}
		return job(20*time.Minute, func(ctx context.Context) (any, error) { return c.add(ctx, plan, q.Name, home) })
	case "loadercheck":
		return job(3*time.Minute, func(ctx context.Context) (any, error) { return checkPackLoaders(ctx, q) })
	case "packversions", "packcompare":
		if !q.Confirm {
			return nil, errors.New("Confirm the pack check first.")
		}
		if op == "packversions" {
			return job(time.Minute, func(ctx context.Context) (any, error) { return packVersions(ctx, q) })
		}
		return job(10*time.Minute, func(ctx context.Context) (any, error) { return comparePack(ctx, q) })
	case "files", "picture", "icon":
		return job(time.Minute, func(context.Context) (any, error) { return browsePrism(op, q) })
	case "downloads":
		return job(20*time.Second, func(context.Context) (any, error) { return listPrismDownloads() })
	case "local":
		return job(5*time.Minute, func(ctx context.Context) (any, error) { return reviewPrismDownload(ctx, q) })
	case "add", "duplicate", "memory", "toggle", "launch", "pack":
		if !q.Confirm {
			return nil, errors.New("Confirm the change first.")
		}
	default:
		return nil, errors.New("Unsupported Prism action.")
	}
	if op != "add" && len(q.Revision) != sha256.Size*2 {
		return nil, errPrismChanged
	}
	return job(15*time.Minute, func(ctx context.Context) (any, error) {
		switch op {
		case "add":
			return addPrismDownload(ctx, q)
		case "duplicate":
			id, err := copyPrism(ctx, q.Instance, q.Name, q.Revision, nil)
			return map[string]any{"instance": id}, err
		case "launch":
			return launchPrism(ctx, home, q, nil, false)
		}
		return editPrism(home, op, q)
	})
}

// Windows errors can include private paths. Keep them out of the page.
func prismFailure(err error) error {
	var path *fs.PathError
	var link *os.LinkError
	var code syscall.Errno
	switch {
	case err == nil:
		return nil
	case errors.Is(err, fs.ErrExist):
		return errors.New("Destination already exists. Nothing was replaced.")
	case errors.As(err, &path), errors.As(err, &link), errors.As(err, &code):
		return errors.New("Check Prism file access, free space and running games. Refresh before retrying.")
	}
	return err
}

// ---- Safe file access ----

func validPrismID(id string) bool {
	return id != "" && len(id) <= 255 && utf8.ValidString(id) && !strings.ContainsAny(id, `/\:*?"<>|`) &&
		!strings.ContainsFunc(id, func(r rune) bool { return !unicode.IsPrint(r) }) &&
		!strings.HasPrefix(id, ".") && !strings.HasPrefix(id, "-") && !strings.HasPrefix(id, "_") &&
		!strings.HasSuffix(id, ".") && !strings.HasSuffix(id, " ")
}

func safePrismFile(name string, pattern *regexp.Regexp) bool {
	stem, _, _ := strings.Cut(name, ".")
	return pattern.MatchString(name) && !strings.HasPrefix(name, " ") && !strings.HasPrefix(name, ".") &&
		!prismDevice.MatchString(strings.TrimRight(stem, " "))
}

// openPrismDir refuses links and junctions at every level of an absolute path.
func openPrismDir(path string) (*os.Root, error) {
	path = filepath.Clean(path)
	if !filepath.IsAbs(path) || len(filepath.VolumeName(path)) != 2 {
		return nil, errors.New("Use a folder on this PC.")
	}
	for at := path; filepath.Dir(at) != at; at = filepath.Dir(at) {
		info, err := os.Lstat(at)
		if err != nil {
			return nil, err
		}
		if !info.IsDir() {
			return nil, errPrismLink
		}
	}
	return os.OpenRoot(path)
}

func openPrismChild(root *os.Root, name string) (*os.Root, error) {
	info, err := root.Lstat(name)
	if err != nil {
		return nil, err
	}
	if !info.IsDir() {
		return nil, errPrismLink
	}
	child, err := root.OpenRoot(name)
	if err != nil {
		return nil, err
	}
	opened, err := child.Stat(".")
	if err != nil || !os.SameFile(info, opened) {
		child.Close()
		return nil, errPrismLink
	}
	return child, nil
}

func prismToken(f *os.File, name string) (string, error) {
	var info syscall.ByHandleFileInformation
	if err := syscall.GetFileInformationByHandle(syscall.Handle(f.Fd()), &info); err != nil {
		return "", err
	}
	if info.NumberOfLinks != 1 {
		return "", errPrismLink
	}
	stamp := fmt.Sprintf("%q %d %d %d %d %d %d %d", name, info.VolumeSerialNumber, info.FileIndexHigh, info.FileIndexLow,
		info.FileSizeHigh, info.FileSizeLow, info.LastWriteTime.Nanoseconds(), info.CreationTime.Nanoseconds())
	sum := sha256.Sum256([]byte(stamp))
	return hex.EncodeToString(sum[:16]), nil
}

func openPrismToken(root *os.Root, name string, limit int64) (*os.File, int64, string, error) {
	f, size, err := openPrism(root, name, limit)
	if err != nil {
		return nil, 0, "", err
	}
	token, err := prismToken(f, name)
	if err != nil {
		f.Close()
		return nil, 0, "", err
	}
	return f, size, token, nil
}

func readPrismToken(root *os.Root, name string, limit int64) ([]byte, string, error) {
	f, size, token, err := openPrismToken(root, name, limit)
	if err != nil {
		return nil, "", err
	}
	defer f.Close()
	raw, err := io.ReadAll(io.LimitReader(f, limit+1))
	if err == nil && int64(len(raw)) != size {
		err = errPrismChanged
	}
	return raw, token, err
}

type prismReader struct {
	ctx context.Context
	in  io.Reader
}

func (r prismReader) Read(p []byte) (int, error) {
	if r.ctx.Err() != nil {
		return 0, errors.New("This took too long and was cancelled.")
	}
	return r.in.Read(p)
}

// writePrism creates a new file and never replaces one.
func writePrism(ctx context.Context, root *os.Root, name string, in io.Reader, size int64) error {
	out, err := root.OpenFile(name, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if err != nil {
		return err
	}
	n, err := io.Copy(out, io.LimitReader(prismReader{ctx, in}, size+1))
	if err == nil && n != size {
		err = errPrismChanged
	}
	if err == nil {
		err = out.Sync()
	}
	return errors.Join(err, out.Close())
}

func writePrismBytes(ctx context.Context, root *os.Root, name string, raw []byte) error {
	return writePrism(ctx, root, name, bytes.NewReader(raw), int64(len(raw)))
}

// ---- Prism file formats ----

// prismConfig reads the General section. With changes, it keeps unrelated Qt
// settings, escaped values, order and line endings.
func prismConfig(raw []byte, changes [][2]string) (map[string]string, []byte, error) {
	lines := strings.SplitAfter(string(raw), "\n")
	if !utf8.Valid(raw) || strings.TrimSpace(lines[0]) != "[General]" {
		return nil, nil, errors.New("Unrecognized instance settings.")
	}
	if lines[len(lines)-1] == "" {
		lines = lines[:len(lines)-1]
	}
	newline := "\n"
	if strings.HasSuffix(lines[0], "\r\n") {
		newline = "\r\n"
	}
	values, end := map[string]string{}, len(lines)
	for i := 1; i < len(lines); i++ {
		line := strings.TrimSpace(lines[i])
		if strings.HasPrefix(line, "[") {
			end = i
			break
		}
		key, value, ok := strings.Cut(line, "=")
		if !ok || !slices.Contains(prismPackKeys, key) && !slices.Contains(prismOtherKeys, key) {
			continue
		}
		if _, exists := values[key]; exists {
			return nil, nil, errors.New("Duplicate Prism setting.")
		}
		values[key] = value
		for _, change := range changes {
			if change[0] == key {
				lines[i] = key + "=" + change[1] + newline
			}
		}
	}
	if !strings.HasSuffix(lines[end-1], "\n") {
		lines[end-1] += newline
	}
	var added []string
	for _, change := range changes {
		if _, exists := values[change[0]]; !exists {
			added = append(added, change[0]+"="+change[1]+newline)
		}
	}
	return values, []byte(strings.Join(slices.Insert(lines, end, added...), "")), nil
}

// prismRecordFields reads single-line strings above the first table of a mod
// record. Anything ambiguous returns nil, so the record is ignored.
func prismRecordFields(raw []byte) map[string]string {
	text := string(raw)
	if !utf8.Valid(raw) || strings.Contains(text, `"""`) || strings.Contains(text, "'''") {
		return nil
	}
	fields := map[string]string{}
	for _, line := range strings.Split(text, "\n") {
		line = strings.TrimSpace(line)
		if strings.HasPrefix(line, "[") {
			break
		}
		m := prismField.FindStringSubmatch(line)
		if m == nil || m[2] == "" || m[2][0] != '"' && m[2][0] != '\'' {
			continue
		}
		end := 1
		for end < len(m[2]) && m[2][end] != m[2][0] {
			if m[2][0] == '"' && m[2][end] == '\\' {
				end++
			}
			end++
		}
		if end >= len(m[2]) {
			return nil
		}
		value, rest := m[2][1:end], strings.TrimSpace(m[2][end+1:])
		if m[2][0] == '"' && json.Unmarshal([]byte(m[2][:end+1]), &value) != nil {
			return nil
		}
		if _, exists := fields[m[1]]; exists || rest != "" && rest[0] != '#' {
			return nil
		}
		fields[m[1]] = value
	}
	return fields
}

func prismRecords(mods *os.Root) map[string]map[string]string {
	result := map[string]map[string]string{}
	index, err := openPrismChild(mods, ".index")
	if err != nil {
		return result
	}
	defer index.Close()
	entries, err := fs.ReadDir(index.FS(), ".")
	if err != nil || len(entries) > maxPrismFiles {
		return result
	}
	for _, entry := range entries {
		if !strings.HasSuffix(entry.Name(), ".pw.toml") {
			continue
		}
		if raw, _, err := readPrismToken(index, entry.Name(), maxPrismRecord); err == nil {
			if fields := prismRecordFields(raw); fields["filename"] != "" {
				result[strings.ToLower(fields["filename"])] = fields
			}
		}
	}
	return result
}

// ---- Reading a profile ----

// openPrismInstance returns the instances folder and one instance in it.
func openPrismInstance(id string) (string, *os.Root, *os.Root, error) {
	if !validPrismID(id) {
		return "", nil, nil, errors.New("Choose a Prism profile from the list.")
	}
	dir, err := prismInstances()
	if err != nil {
		return "", nil, nil, err
	}
	root, err := openPrismDir(dir)
	if err != nil {
		return "", nil, nil, err
	}
	instance, err := openPrismChild(root, id)
	if err != nil {
		root.Close()
		return "", nil, nil, err
	}
	return dir, root, instance, nil
}

func openPrismGame(instance *os.Root) (*os.Root, string, error) {
	game := ""
	for _, name := range []string{"minecraft", ".minecraft"} {
		if _, err := instance.Lstat(name); err == nil {
			if game != "" {
				return nil, "", errors.New("This profile has two game folders. Keep one before using these tools.")
			}
			game = name
		} else if !errors.Is(err, fs.ErrNotExist) {
			return nil, "", err
		}
	}
	if game == "" {
		return nil, "", nil
	}
	folder, err := openPrismChild(instance, game)
	return folder, game, err
}

// openPrismMods returns nil without an error when there is no mods folder.
func openPrismMods(instance *os.Root) (*os.Root, string, error) {
	folder, game, err := openPrismGame(instance)
	if err != nil || folder == nil {
		return nil, game, err
	}
	defer folder.Close()
	mods, err := openPrismChild(folder, "mods")
	if errors.Is(err, fs.ErrNotExist) {
		return nil, game, nil
	}
	return mods, game, err
}

func readPrismState(instance *os.Root, id string) (prismState, error) {
	var s prismState
	var err error
	if s.profile, err = readPrismProfile(instance, id); err != nil {
		return s, err
	}
	if s.config, s.configToken, err = readPrismToken(instance, "instance.cfg", 1<<20); err != nil {
		return s, err
	}
	if s.values, _, err = prismConfig(s.config, nil); err != nil {
		return s, err
	}
	var manifestToken string
	if s.manifest, manifestToken, err = readPrismToken(instance, "mmc-pack.json", 2<<20); err != nil {
		return s, err
	}
	snapshot := []string{id, s.configToken, manifestToken}
	mods, game, err := openPrismMods(instance)
	if err != nil {
		return s, err
	}
	s.game, s.mods = game, []prismToolMod{}
	if mods != nil {
		defer mods.Close()
		entries, err := fs.ReadDir(mods.FS(), ".")
		if err != nil {
			return s, err
		}
		if len(entries) > maxPrismFiles {
			return s, errors.New("Too many files in the mods folder.")
		}
		records := prismRecords(mods)
		for _, entry := range entries {
			actual := entry.Name()
			file, lower := actual, strings.ToLower(actual)
			enabled := !strings.HasSuffix(lower, ".jar.disabled")
			if !enabled {
				file = actual[:len(actual)-len(".disabled")]
			} else if !strings.HasSuffix(lower, ".jar") {
				continue
			}
			f, size, token, err := openPrismToken(mods, actual, maxPrismJar)
			if err != nil {
				s.linked++
				snapshot = append(snapshot, "unreadable "+strconv.Quote(actual))
				continue
			}
			f.Close()
			row := prismToolMod{ID: token, File: file, Name: file[:len(file)-len(".jar")], Enabled: enabled, Size: size, actual: actual}
			if fields := records[strings.ToLower(file)]; fields != nil {
				if name := modText(fields["name"], 150); name != "" {
					row.Name = name
				}
				row.Version = modText(fields["x-prismlauncher-version-number"], 80)
			}
			s.mods = append(s.mods, row)
			snapshot = append(snapshot, token)
		}
	}
	raw, _ := json.Marshal(snapshot)
	sum := sha256.Sum256(raw)
	s.revision = hex.EncodeToString(sum[:])
	sort.SliceStable(s.mods, func(i, j int) bool { return strings.ToLower(s.mods[i].Name) < strings.ToLower(s.mods[j].Name) })
	return s, nil
}

func inspectPrism(id string) (any, error) {
	dir, root, instance, err := openPrismInstance(id)
	if err != nil {
		return nil, err
	}
	defer root.Close()
	defer instance.Close()
	s, err := readPrismState(instance, id)
	if err != nil {
		return nil, err
	}
	locked := ""
	if err := prismBusy(dir); err != nil {
		locked = err.Error()
	}
	return map[string]any{"profile": s.profile, "revision": s.revision, "mods": s.mods, "linked": s.linked, "locked": locked,
		"crashAt": prismCrashAt(instance, s.profile.LastPlayed, time.Now().UnixMilli()), "override": s.values["OverrideMemory"] == "true", "minimum": s.values["MinMemAlloc"], "maximum": s.values["MaxMemAlloc"]}, nil
}

// ---- Editing a profile ----

func editPrism(home, op string, q prismRequest) (any, error) {
	if !prismMu.TryLock() {
		return nil, errors.New("Wait for the current Prism operation to finish before editing.")
	}
	defer prismMu.Unlock()
	dir, root, instance, err := openPrismInstance(q.Instance)
	if err != nil {
		return nil, err
	}
	defer root.Close()
	defer instance.Close()
	if err = prismBusy(dir); err != nil {
		return nil, err
	}
	s, err := readPrismState(instance, q.Instance)
	if err != nil {
		return nil, err
	}
	if s.revision != q.Revision {
		return nil, errPrismChanged
	}
	saved := ""
	switch {
	case op == "pack" && q.Enabled != nil:
		saved, err = togglePrismPack(home, dir, instance, q)
		if err != nil {
			return nil, err
		}
	case op == "memory" && q.Override != nil:
		changes := [][2]string{{"OverrideMemory", "false"}}
		if *q.Override {
			if q.Minimum < 256 || q.Minimum > q.Maximum || q.Maximum > 16384 || q.Maximum < 1024 {
				return nil, errors.New("Use 256–16384 MiB with a maximum of at least 1024 MiB and minimum ≤ maximum.")
			}
			changes = [][2]string{{"OverrideMemory", "true"}, {"MinMemAlloc", strconv.Itoa(q.Minimum)}, {"MaxMemAlloc", strconv.Itoa(q.Maximum)}}
		}
		_, content, err := prismConfig(s.config, changes)
		if err != nil {
			return nil, err
		}
		if bytes.Equal(content, s.config) {
			return nil, errors.New("Memory settings are unchanged.")
		}
		saved, err = commitPrism(home, dir, q.Instance, instance, "instance.cfg", s.configToken, "", content)
		if err != nil {
			return nil, err
		}
	case op == "toggle" && q.Enabled != nil:
		at := slices.IndexFunc(s.mods, func(m prismToolMod) bool { return m.ID == q.Mod })
		if at < 0 {
			return nil, errPrismChanged
		}
		row := s.mods[at]
		if row.Enabled == *q.Enabled {
			return nil, errors.New("Mod already has that setting.")
		}
		target := row.File
		if !*q.Enabled {
			target += ".disabled"
		}
		mods, _, err := openPrismMods(instance)
		if err != nil {
			return nil, err
		}
		if mods == nil {
			return nil, errPrismChanged
		}
		defer mods.Close()
		if saved, err = commitPrism(home, dir, q.Instance, mods, row.actual, row.ID, target, nil); err != nil {
			return nil, err
		}
	default:
		return nil, errors.New("Unknown Prism change.")
	}
	return map[string]any{"backup": saved}, nil
}

// backupPrism saves only the affected file, outside the launcher folder.
func backupPrism(home, id string, folder *os.Root, name, token string) (string, error) {
	if err := os.MkdirAll(home, 0700); err != nil {
		return "", err
	}
	base, err := openPrismDir(home)
	if err != nil {
		return "", err
	}
	defer base.Close()
	stamp := time.Now().Format("20060102-150405") + "-" + rand.Text()[:10]
	current := base
	for _, part := range []string{"prism-backups", id, stamp} {
		if err := current.Mkdir(part, 0700); err != nil && !errors.Is(err, fs.ErrExist) {
			return "", err
		}
		next, err := openPrismChild(current, part)
		if err != nil {
			return "", err
		}
		defer next.Close()
		current = next
	}
	f, size, found, err := openPrismToken(folder, name, maxPrismJar)
	if err != nil {
		return "", err
	}
	defer f.Close()
	if found != token {
		return "", errPrismChanged
	}
	if err = writePrism(context.Background(), current, name, f, size); err != nil {
		return "", err
	}
	if found, err = prismToken(f, name); err != nil || found != token {
		return "", errPrismChanged
	}
	return stamp, nil
}

// commitPrism renames name to target, or replaces its content without a target.
func commitPrism(home, dir, id string, folder *os.Root, name, token, target string, content []byte) (string, error) {
	saved, err := backupPrism(home, id, folder, name, token)
	if err != nil {
		return "", err
	}
	temp := ""
	if target == "" {
		temp = ".harbor-" + rand.Text()
		defer folder.Remove(temp)
		if err = writePrismBytes(context.Background(), folder, temp, content); err != nil {
			return "", err
		}
	}
	// Check the launcher and the exact file again after the slow part.
	if err = prismBusy(dir); err != nil {
		return "", err
	}
	f, _, found, err := openPrismToken(folder, name, maxPrismJar)
	if err != nil {
		return "", err
	}
	f.Close()
	if found != token {
		return "", errPrismChanged
	}
	if target == "" {
		return saved, folder.Rename(temp, name)
	}
	// Linking first means an existing file is never overwritten.
	if err = folder.Link(name, target); err != nil {
		return "", err
	}
	if err = folder.Remove(name); err != nil {
		return "", errors.Join(err, folder.Remove(target))
	}
	return saved, nil
}

// ---- Copying a profile ----

// copyPrismForMods copies a Fabric profile and adds files to the copy. Keys are
// relative to minecraft/mods: "name.jar" or ".index/name.pw.toml". The caller
// verifies published checksums. The original profile is never changed.
func copyPrismForMods(id, name string, extras map[string][]byte) (string, error) {
	if len(extras) == 0 {
		return "", errors.New("Choose at least one mod to add.")
	}
	created, err := copyPrism(context.Background(), id, name, "", extras)
	return created, prismFailure(err)
}

func checkPrismExtras(extras map[string][]byte) (jars int, total int64, err error) {
	seen := map[string]bool{}
	for key, raw := range extras {
		fold := strings.ToLower(key)
		if seen[fold] {
			return 0, 0, errors.New("Two added files have the same name.")
		}
		seen[fold] = true
		total += int64(len(raw))
		if record, ok := strings.CutPrefix(key, ".index/"); ok {
			if !safePrismFile(record, prismRecord) || len(raw) == 0 || len(raw) > maxPrismRecord {
				return 0, 0, errors.New("A mod record has an unsupported name or size.")
			}
			file := prismRecordFields(raw)["filename"]
			if _, ok := extras[file]; !ok || !safePrismFile(file, prismJarName) {
				return 0, 0, errors.New("A mod record doesn’t match an added file.")
			}
			continue
		}
		if !safePrismFile(key, prismJarName) {
			return 0, 0, errors.New("Use simple, portable .jar filenames.")
		}
		if len(raw) == 0 || len(raw) > maxPrismJar {
			return 0, 0, errors.New("An added mod is empty or exceeds 256 MiB.")
		}
		jars++
	}
	return jars, total, nil
}

func prismNameFree(root *os.Root, name string) error {
	entries, err := fs.ReadDir(root.FS(), ".")
	if err != nil {
		return err
	}
	for _, entry := range entries {
		if strings.EqualFold(entry.Name(), name) {
			return errPrismTaken
		}
	}
	return nil
}

// copyPrismReplacing also leaves out the enabled JARs that extras replace.
// Updates also carry mod settings and game options. It returns how many of
// those items stayed behind.
func copyPrismReplacing(ctx context.Context, id, name, revision string, extras map[string][]byte, drop map[string]bool, packs prismPackSelection, copyMemory bool) (string, int, error) {
	if len(extras) == 0 || revision == "" {
		return "", 0, errors.New("Choose at least one update.")
	}
	update := &prismReplace{drop: drop, packs: packs, copyMemory: copyMemory}
	created, err := copyPrism(ctx, id, name, revision, extras, update)
	return created, update.skipped, prismFailure(err)
}

type prismReplace struct {
	copyMemory bool
	packs      prismPackSelection
	drop       map[string]bool
	skipped    int
}

// copyPrism builds the copy in a hidden folder and renames it when complete.
// An empty revision accepts the profile as it is now.
func copyPrism(ctx context.Context, id, name, revision string, extras map[string][]byte, update ...*prismReplace) (created string, err error) {
	if !prismNewName.MatchString(name) || strings.TrimSpace(name) != name || prismDevice.MatchString(name) {
		return "", errPrismName
	}
	jars, total, err := checkPrismExtras(extras)
	if err != nil {
		return "", err
	}
	prismMu.Lock()
	defer prismMu.Unlock()
	dir, root, instance, err := openPrismInstance(id)
	if err != nil {
		return "", err
	}
	defer root.Close()
	defer instance.Close()
	if err = prismBusy(dir); err != nil {
		return "", err
	}
	s, err := readPrismState(instance, id)
	if err != nil {
		return "", err
	}
	if revision != "" && s.revision != revision {
		return "", errPrismChanged
	}
	if kind := s.values["InstanceType"]; kind != "" && kind != "OneSix" {
		return "", errors.New("Choose an installed modern Minecraft instance.")
	}
	// Reviewed updates work with any single loader.
	if len(extras) > 0 && !s.profile.Fabric && (len(update) == 0 || manifestLoader(s.manifest) == "") {
		return "", errors.New("Adding mods supports Fabric profiles only.")
	}
	if s.linked > 0 {
		return "", errors.New("Some mods are links, unreadable or over 256 MiB. Fix them in Prism before copying.")
	}
	if err = prismCopyNameFree(root, name); err != nil {
		return "", err
	}
	if len(update) > 0 {
		// The revision check below still compares the untouched original.
		s.mods = slices.DeleteFunc(s.mods, func(m prismToolMod) bool { return m.Enabled && update[0].drop[strings.ToLower(m.File)] })
	}
	limit := maxPrismCopy
	if len(extras) > 0 {
		limit = maxPrismAdded
	}
	enabled := map[string]bool{}
	for _, m := range s.mods {
		if m.Enabled {
			enabled[strings.ToLower(m.File)] = true
			total += m.Size
		}
	}
	if len(enabled)+jars > limit || total > maxPrismTotal {
		return "", fmt.Errorf("The enabled mods exceed %d files or 1.5 GiB.", limit)
	}
	for key := range extras {
		if enabled[strings.ToLower(key)] {
			return "", errors.New("A filename is already in use. Check the selected mods.")
		}
	}
	if free, err := prismFree(dir); err != nil || free < uint64(total)+prismReserve {
		return "", errors.New("Free more space on this PC before copying.")
	}

	temp := ".harbor-copy-" + rand.Text()
	if err = root.Mkdir(temp, 0700); err != nil {
		return "", err
	}
	done := false
	defer func() {
		if !done && root.RemoveAll(temp) != nil {
			err = errors.Join(err, errors.New("An unfinished .harbor-copy folder remains in Prism’s instances folder."))
		}
	}()
	if err = stagePrism(ctx, root, temp, name, instance, s, enabled, extras, update...); err != nil {
		return "", err
	}
	// Windows can't rename a folder with open files. Antivirus may still be
	// reading new JARs, so retry briefly and repeat every check each time.
	for attempt := 0; ; attempt++ {
		if ctx.Err() != nil {
			return "", errors.New("This took too long and was cancelled.")
		}
		if err = prismBusy(dir); err != nil {
			return "", err
		}
		now, err := readPrismState(instance, id)
		if err != nil {
			return "", err
		}
		if now.revision != s.revision {
			return "", errPrismChanged
		}
		if err = prismCopyNameFree(root, name); err != nil {
			return "", err
		}
		if err = root.Rename(temp, name); err == nil {
			done = true
			return name, nil
		}
		if attempt == 20 {
			return "", err
		}
		time.Sleep(250 * time.Millisecond)
	}
}

// stagePrism closes every file in the new folder before it returns.
func stagePrism(ctx context.Context, root *os.Root, temp, name string, instance *os.Root, s prismState, enabled map[string]bool, extras map[string][]byte, update ...*prismReplace) error {
	stage, err := openPrismChild(root, temp)
	if err != nil {
		return err
	}
	defer stage.Close()
	if err = stage.MkdirAll("minecraft/mods/.index", 0700); err != nil {
		return err
	}
	target, err := stage.OpenRoot("minecraft/mods")
	if err != nil {
		return err
	}
	defer target.Close()
	source, _, err := openPrismMods(instance)
	if err != nil {
		return err
	}
	if source != nil {
		defer source.Close()
		for _, m := range s.mods {
			if !m.Enabled {
				continue
			}
			f, size, token, err := openPrismToken(source, m.actual, maxPrismJar)
			if err != nil {
				return err
			}
			if token != m.ID {
				err = errPrismChanged
			} else {
				err = writePrism(ctx, target, m.File, f, size)
			}
			if err == nil {
				if token, err = prismToken(f, m.actual); err == nil && token != m.ID {
					err = errPrismChanged
				}
			}
			f.Close()
			if err != nil {
				return err
			}
		}
		if err = copyPrismRecords(ctx, source, target, enabled); err != nil {
			return err
		}
	}
	if len(extras) > 0 {
		if err = extendPrism(ctx, target, s, extras); err != nil {
			return err
		}
	}
	if pack, err := openPrismChild(instance, "mrpack"); err == nil {
		defer pack.Close()
		raw, _, err := readPrismToken(pack, "modrinth.index.json", 4<<20)
		if err == nil {
			if err = stage.Mkdir("mrpack", 0700); err == nil {
				err = writePrismBytes(ctx, stage, "mrpack/modrinth.index.json", raw)
			}
		}
		if err != nil && !errors.Is(err, fs.ErrNotExist) {
			return err
		}
	} else if !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	// Before the two files that make this folder an instance, so an
	// interrupted copy is never mistaken for a finished one.
	if len(update) > 0 {
		if update[0].skipped, err = prismSettingsCopy(ctx, root, temp, instance); err != nil {
			return err
		}
		if len(update[0].packs) > 0 {
			if err = copyPrismPacks(ctx, instance, stage, update[0].packs); err != nil {
				return err
			}
		}
	}
	if err = writePrismBytes(ctx, stage, "mmc-pack.json", s.manifest); err != nil {
		return err
	}
	// Never inherit launch commands, Java paths, account references, notes, play
	// history or the old UUID.
	var id [16]byte
	rand.Read(id[:])
	id[6], id[8] = id[6]&0x0f|0x40, id[8]&0x3f|0x80
	config := "[General]\nConfigVersion=1.3\nInstanceType=OneSix\nname=" + name + "\nuuid=" + hex.EncodeToString(id[:]) + "\n"
	if len(update) > 0 && update[0].copyMemory {
		limits := social.ReviewMemory(s.values)
		if limits == nil {
			return errPrismChanged
		}
		config += limits.Settings()
	}
	for _, key := range prismPackKeys {
		value, ok := s.values[key]
		if ok && len(value) <= 256 && !strings.ContainsFunc(value, func(r rune) bool { return !unicode.IsPrint(r) }) {
			config += key + "=" + value + "\n"
		}
	}
	return writePrismBytes(ctx, stage, "instance.cfg", []byte(config))
}

func copyPrismRecords(ctx context.Context, source, target *os.Root, enabled map[string]bool) error {
	index, err := openPrismChild(source, ".index")
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	defer index.Close()
	entries, err := fs.ReadDir(index.FS(), ".")
	if err != nil {
		return err
	}
	if len(entries) > maxPrismRecords {
		return errors.New("Too many mod metadata files.")
	}
	for _, entry := range entries {
		if !strings.HasSuffix(entry.Name(), ".pw.toml") {
			continue
		}
		raw, _, err := readPrismToken(index, entry.Name(), maxPrismRecord)
		if err != nil || !enabled[strings.ToLower(prismRecordFields(raw)["filename"])] {
			continue
		}
		if err = writePrismBytes(ctx, target, ".index/"+entry.Name(), raw); err != nil {
			return err
		}
	}
	return nil
}

// extendPrism checks each added JAR inside the unpublished copy.
func extendPrism(ctx context.Context, target *os.Root, s prismState, extras map[string][]byte) error {
	if !s.profile.Fabric {
		return extendPrismLoader(ctx, target, s, extras)
	}
	installed, _, err := prismInstalled(ctx, target, s.mods, true)
	if err != nil {
		return err
	}
	keys := []string{}
	for key := range extras {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	for _, key := range keys {
		if err := writePrismBytes(ctx, target, key, extras[key]); err != nil {
			return err
		}
		if strings.HasPrefix(key, ".index/") {
			continue
		}
		var row prismMod
		if err := describeMod(target, &row, key); err != nil {
			return fmt.Errorf("%s: %w", key, err)
		}
		if err := checkFabricGame(target, key, s.profile.Minecraft); err != nil {
			return err
		}
		if installed[row.ID] {
			return errors.New("This selection duplicates an enabled mod. Turn off the older copy first.")
		}
		installed[row.ID] = true
	}
	return nil
}

// prismInstalled reads the Fabric IDs of enabled mods, plus their aliases.
func prismInstalled(ctx context.Context, mods *os.Root, rows []prismToolMod, copied bool) (ids, providers map[string]bool, err error) {
	ids, providers = map[string]bool{}, map[string]bool{}
	for _, m := range rows {
		if !m.Enabled {
			continue
		}
		if ctx.Err() != nil {
			return nil, nil, errors.New("This took too long and was cancelled.")
		}
		file := m.actual
		if copied {
			file = m.File
		}
		var row prismMod
		if err := describeMod(mods, &row, file); err != nil {
			return nil, nil, fmt.Errorf("Each enabled mod needs one readable Fabric descriptor. Check %s in Prism.", m.File)
		}
		ids[row.ID], providers[row.ID] = true, true
		for _, alias := range row.aliases {
			providers[alias] = true
		}
	}
	return ids, providers, nil
}

func checkFabricGame(root *os.Root, name, game string) error {
	bad := errors.New("This mod has no readable Fabric descriptor.")
	f, size, err := openPrism(root, name, maxPrismJar)
	if err != nil {
		return bad
	}
	defer f.Close()
	archive, err := zip.NewReader(f, size)
	if err != nil {
		return bad
	}
	for _, member := range archive.File {
		if member.Name != "fabric.mod.json" {
			continue
		}
		in, err := member.Open()
		if err != nil {
			return bad
		}
		defer in.Close()
		raw, err := io.ReadAll(io.LimitReader(in, 1<<20+1))
		if err != nil || len(raw) > 1<<20 {
			return bad
		}
		raw = bytes.TrimPrefix(raw, []byte("\xef\xbb\xbf"))
		for i, c := range raw {
			if c < 0x20 {
				raw[i] = ' '
			}
		}
		var meta struct{ Depends map[string]json.RawMessage }
		if json.Unmarshal(raw, &meta) != nil {
			return bad
		}
		if !fabricGameAllowed(meta.Depends["minecraft"], game) {
			return fmt.Errorf("This mod requires a different Minecraft version. Choose a file for %s.", game)
		}
		return nil
	}
	return bad
}

// fabricGameAllowed rejects only clear numeric mismatches. Fabric evaluates
// anything else when the game starts.
func fabricGameAllowed(raw json.RawMessage, game string) bool {
	var rules []string
	var one string
	if json.Unmarshal(raw, &one) == nil {
		rules = []string{one}
	} else if json.Unmarshal(raw, &rules) != nil {
		return true
	}
	numbers := func(text string) []int {
		var parts []int
		for _, part := range strings.Split(text, ".") {
			n, err := strconv.Atoi(part)
			if err != nil {
				return nil
			}
			parts = append(parts, n)
		}
		return parts
	}
	actual := numbers(game)
	if actual == nil || len(rules) == 0 {
		return true
	}
	mismatch := func(term string) bool {
		m := prismTerm.FindStringSubmatch(term)
		if m == nil {
			return false
		}
		want := numbers(m[2])
		if want == nil {
			return false
		}
		if m[3] != "" {
			return m[1] == "" && !slices.Equal(actual[:min(len(actual), len(want))], want)
		}
		pad := func(parts []int) []int { return append(slices.Clone(parts), make([]int, max(0, 4-len(parts)))...) }
		order := slices.Compare(pad(actual), pad(want))
		switch m[1] {
		case "<":
			return order >= 0
		case ">":
			return order <= 0
		case "<=":
			return order > 0
		case ">=":
			return order < 0
		}
		return order != 0
	}
	for _, rule := range rules {
		if !slices.ContainsFunc(strings.Fields(rule), mismatch) {
			return true
		}
	}
	return false
}

// ---- Mods from Downloads ----

type prismDownload struct {
	ID   string `json:"id"`
	File string `json:"file"`
	Size int64  `json:"size"`
}

func openPrismDownloads() (*os.Root, error) {
	dir, err := prismDownloads()
	if err != nil {
		return nil, errors.New("Could not find your Downloads folder.")
	}
	return openPrismDir(dir)
}

func findPrismDownloads(root *os.Root) ([]prismDownload, error) {
	return findPrismFiles(root, prismJarName, maxPrismJar)
}

func findPrismFiles(root *os.Root, pattern *regexp.Regexp, limit int64) ([]prismDownload, error) {
	entries, err := fs.ReadDir(root.FS(), ".")
	if err != nil {
		return nil, err
	}
	var found []fs.FileInfo
	for _, entry := range entries {
		if !safePrismFile(entry.Name(), pattern) {
			continue
		}
		if info, err := entry.Info(); err == nil && info.Mode().IsRegular() && info.Size() > 0 && info.Size() <= limit {
			found = append(found, info)
		}
	}
	sort.SliceStable(found, func(i, j int) bool { return found[i].ModTime().After(found[j].ModTime()) })
	files := []prismDownload{}
	for _, info := range found[:min(len(found), 100)] {
		if f, size, token, err := openPrismToken(root, info.Name(), limit); err == nil {
			f.Close()
			files = append(files, prismDownload{token, info.Name(), size})
		}
	}
	return files, nil
}

func listPrismDownloads() (any, error) {
	root, err := openPrismDownloads()
	if err != nil {
		return nil, err
	}
	defer root.Close()
	files, err := findPrismDownloads(root)
	return map[string]any{"files": files}, err
}

func readPrismDownload(ctx context.Context, root *os.Root, file, token string) ([]byte, error) {
	changed := errors.New("The file in Downloads changed. Choose it again.")
	f, size, found, err := openPrismToken(root, file, maxPrismJar)
	if err != nil || found != token {
		if f != nil {
			f.Close()
		}
		return nil, changed
	}
	defer f.Close()
	raw, err := io.ReadAll(io.LimitReader(prismReader{ctx, f}, size+1))
	if err != nil {
		return nil, err
	}
	if after, err := prismToken(f, file); err != nil || after != token || int64(len(raw)) != size {
		return nil, changed
	}
	return raw, nil
}

func reviewPrismDownload(ctx context.Context, q prismRequest) (any, error) {
	_, root, instance, err := openPrismInstance(q.Instance)
	if err != nil {
		return nil, err
	}
	defer root.Close()
	defer instance.Close()
	s, err := readPrismState(instance, q.Instance)
	if err != nil {
		return nil, err
	}
	if s.revision != q.Revision {
		return nil, errPrismChanged
	}
	if !s.profile.Fabric {
		return nil, errors.New("Adding mods supports Fabric profiles only.")
	}
	downloads, err := openPrismDownloads()
	if err != nil {
		return nil, err
	}
	defer downloads.Close()
	files, err := findPrismDownloads(downloads)
	if err != nil {
		return nil, err
	}
	at := slices.IndexFunc(files, func(f prismDownload) bool { return f.ID == q.File })
	if at < 0 {
		return nil, errors.New("Choose an available mod from Downloads.")
	}
	file := files[at]
	raw, err := readPrismDownload(ctx, downloads, file.File, file.ID)
	if err != nil {
		return nil, err
	}
	var row prismMod
	if err = describeMod(downloads, &row, file.File); err != nil {
		return nil, err
	}
	if err = checkFabricGame(downloads, file.File, s.profile.Minecraft); err != nil {
		return nil, err
	}
	ids, providers := map[string]bool{}, map[string]bool{}
	mods, _, err := openPrismMods(instance)
	if err != nil {
		return nil, err
	}
	if mods != nil {
		defer mods.Close()
		if ids, providers, err = prismInstalled(ctx, mods, s.mods, false); err != nil {
			return nil, err
		}
	}
	if ids[row.ID] {
		return nil, errors.New("This mod is already enabled in the profile.")
	}
	for _, m := range s.mods {
		if m.Enabled && strings.EqualFold(m.File, file.File) {
			return nil, errors.New("A filename is already in use. Check the selected mods.")
		}
	}
	needs := []string{}
	for _, dep := range row.depends {
		if dep != "minecraft" && dep != "java" && dep != "fabricloader" && !providers[dep] &&
			!(strings.HasPrefix(dep, "fabric-") && providers["fabric-api"]) {
			needs = append(needs, dep)
		}
	}
	sum := sha512.Sum512(raw)
	plan := prismPlan{q.Instance, s.revision, file.File, file.ID, hex.EncodeToString(sum[:]), time.Now().Add(10 * time.Minute)}
	key := rand.Text()
	prismPlans.Lock()
	defer prismPlans.Unlock()
	for old, row := range prismPlans.rows {
		if time.Now().After(row.expires) {
			delete(prismPlans.rows, old)
		}
	}
	if len(prismPlans.rows) >= 32 {
		clear(prismPlans.rows)
	}
	prismPlans.rows[key] = plan
	return map[string]any{"plan": key, "file": file.File, "size": file.Size, "id": row.ID, "name": row.Name,
		"version": row.Version, "side": row.Side, "needs": needs, "sha512": plan.sum,
		"message": "Local file. Check the author, version and required dependencies yourself before playing."}, nil
}

func addPrismDownload(ctx context.Context, q prismRequest) (any, error) {
	prismPlans.Lock()
	plan, ok := prismPlans.rows[q.Plan]
	delete(prismPlans.rows, q.Plan)
	prismPlans.Unlock()
	if !ok || plan.instance != q.Instance || time.Now().After(plan.expires) {
		return nil, errors.New("This selection expired or changed. Review it again.")
	}
	downloads, err := openPrismDownloads()
	if err != nil {
		return nil, err
	}
	defer downloads.Close()
	raw, err := readPrismDownload(ctx, downloads, plan.file, plan.token)
	if err != nil {
		return nil, err
	}
	if sum := sha512.Sum512(raw); hex.EncodeToString(sum[:]) != plan.sum {
		return nil, errors.New("The file in Downloads changed. Choose it again.")
	}
	id, err := copyPrism(ctx, plan.instance, q.Name, plan.revision, map[string][]byte{plan.file: raw})
	return map[string]any{"instance": id}, err
}

// ---- Prism Launcher and Windows ----

func launchPrism(ctx context.Context, home string, q prismRequest, restored *restoredWorld, quick bool) (any, error) {
	if !prismMu.TryLock() {
		return nil, errors.New("Wait for the current Prism operation to finish before playing.")
	}
	defer prismMu.Unlock()
	dir, root, instance, err := openPrismInstance(q.Instance)
	if err != nil {
		return nil, err
	}
	defer root.Close()
	defer instance.Close()
	s, err := readPrismState(instance, q.Instance)
	if err != nil {
		return nil, err
	}
	if s.revision != q.Revision || s.linked != 0 {
		return nil, errPrismChanged
	}
	var worlds map[string]string
	if !q.SkipBackup {
		if err := prismBusy(dir); err != nil {
			return nil, fmt.Errorf("Prism backup unavailable. %w", err)
		}
		saves, baseline, err := prismLiveWorlds(instance, true)
		var failures []string
		if err != nil {
			failures = append(failures, prismFailure(err).Error())
		}
		for name := range baseline {
			if err := prismWorldSnapshot(ctx, home, q.Instance, filepath.Join(saves, name), "start", func() error { return prismBusy(dir) }); err != nil {
				if ctx.Err() != nil {
					return nil, ctx.Err()
				}
				if busy := prismBusy(dir); busy != nil {
					return nil, busy
				}
				failures = append(failures, fmt.Sprintf("Could not copy %s. %s", name, prismFailure(err)))
			}
		}
		if len(failures) > 0 {
			message := strings.Join(failures[:min(3, len(failures))], " ")
			if len(failures) > 3 {
				message += fmt.Sprintf(" And %d more.", len(failures)-3)
			}
			return nil, fmt.Errorf("Prism backup unavailable. %s", message)
		}
		worlds = baseline
	} else if prismBusy(dir) == nil {
		// Skipping a pre-launch retry still permits after-play copies.
		_, worlds, _ = prismLiveWorlds(instance, false)
	}
	args := []string{"-l", q.Instance}
	if restored != nil {
		_, live, err := prismLiveWorlds(instance, true)
		if err != nil {
			return nil, err
		}
		current, err := readPrismState(instance, q.Instance)
		if err != nil || current.revision != q.Revision || current.linked != 0 ||
			!safePrismFile(restored.Folder, prismWorldName) || restored.token == "" ||
			worlds[restored.Folder] != restored.token || live[restored.Folder] != restored.token {
			return nil, errors.New("The restored world or profile changed. Review it in Prism before playing.")
		}
		if err := prismBusy(dir); err != nil {
			return nil, err
		}
		if quick {
			args = []string{"--launch", q.Instance, "--world", restored.Folder}
		}
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	// Backups can take minutes. Prism resolves IDs at launch, so pin the same
	// library and recheck the files against the user's original selection.
	liveDir, liveRoot, liveInstance, err := openPrismInstance(q.Instance)
	if err != nil {
		return nil, errPrismChanged
	}
	defer liveRoot.Close()
	defer liveInstance.Close()
	final, err := readPrismState(liveInstance, q.Instance)
	if err != nil || liveDir != dir || final.revision != q.Revision || final.linked != 0 {
		return nil, errPrismChanged
	}
	wait, err := prismStart(args...)
	if err != nil {
		return nil, err
	}
	if wait != nil {
		if q.SkipBackup && worlds == nil {
			go wait()
		} else {
			go finishPrismPlay(home, q.Instance, s.profile, worlds, wait)
		}
	}
	return map[string]any{"launched": true}, nil
}

// prismProgram only uses a fixed filename in standard install folders or in the
// folder recorded by Prism's own per-user installer.
func prismProgram() string {
	var folders []string
	if local, err := windows.KnownFolderPath(windows.FOLDERID_LocalAppData, 0); err == nil {
		folders = append(folders, filepath.Join(local, "Programs", "PrismLauncher"))
	}
	if programs, err := windows.KnownFolderPath(windows.FOLDERID_ProgramFiles, 0); err == nil {
		folders = append(folders, filepath.Join(programs, "PrismLauncher"), filepath.Join(programs, "Prism Launcher"))
	}
	if folder := social.PrismInstallFolder(); folder != "" {
		folders = append(folders, folder)
	}
	for _, folder := range folders {
		program := filepath.Join(folder, "prismlauncher.exe")
		if filepath.IsAbs(program) && len(filepath.VolumeName(program)) == 2 && regularFile(program) {
			return program
		}
	}
	return ""
}

// The instance ID is one argument to the launcher. No shell is involved.
func startPrism(args ...string) (func() error, error) {
	missing := errors.New("Install Prism Launcher for Windows to sign in and play on this PC.")
	program := prismProgram()
	if program == "" {
		return nil, missing
	}
	cmd := exec.Command(program, args...)
	cmd.Dir = filepath.Dir(program)
	if cmd.Start() != nil {
		return nil, missing
	}
	return cmd.Wait, nil
}

func prismFree(dir string) (uint64, error) {
	path, err := windows.UTF16PtrFromString(dir)
	if err != nil {
		return 0, err
	}
	var free uint64
	if ok, _, err := prismKernel.NewProc("GetDiskFreeSpaceExW").Call(uintptr(unsafe.Pointer(path)), uintptr(unsafe.Pointer(&free)), 0, 0); ok == 0 {
		return 0, err
	}
	return free, nil
}

// prismRunning blocks changes while Prism or one of its games is open, since
// Prism can write cached settings on exit. Unrelated Java programs are ignored.
func prismRunning(dir string) error { return prismProcessBusy(dir, false) }

func prismProcessBusy(dir string, allowLauncher bool) error {
	return prismProcessBusyForParent(dir, allowLauncher, 0)
}

// A zero parent scans the entire session. Integration tests can narrow the
// scan to their own child processes while a real player is in a game.
func prismProcessBusyForParent(dir string, allowLauncher bool, parent uint32) error {
	games, launcherOpen, complete := scanPrismGames(dir, parent)
	launcherOpen = launcherOpen && !allowLauncher
	switch {
	case len(games) > 0:
		return prismGamesOpen(games, launcherOpen)
	case launcherOpen:
		return errors.New("Close Prism Launcher before making changes.")
	case !complete:
		return errPrismUnchecked
	}
	return nil
}

// scanPrismGames lists this session's Prism games without changing them.
// It is incomplete when Windows withheld a process that could be a game.
func scanPrismGames(dir string, parent uint32) (games []prismGame, launcherOpen, complete bool) {
	snapshot, err := windows.CreateToolhelp32Snapshot(windows.TH32CS_SNAPPROCESS, 0)
	if err != nil {
		return nil, false, false
	}
	defer windows.CloseHandle(snapshot)
	session := func(pid uint32) (uint32, bool) {
		var id uint32
		ok, _, _ := prismKernel.NewProc("ProcessIdToSessionId").Call(uintptr(pid), uintptr(unsafe.Pointer(&id)))
		return id, ok != 0
	}
	own, known := session(uint32(os.Getpid()))
	unchecked := false
	entry := windows.ProcessEntry32{}
	entry.Size = uint32(unsafe.Sizeof(entry))
	for err = windows.Process32First(snapshot, &entry); err == nil; err = windows.Process32Next(snapshot, &entry) {
		if parent != 0 && entry.ParentProcessID != parent {
			continue
		}
		name := strings.ToLower(windows.UTF16ToString(entry.ExeFile[:]))
		launcher := strings.HasPrefix(name, "prismlauncher")
		if !launcher && name != "java.exe" && name != "javaw.exe" && name != "minecraft.exe" {
			continue
		}
		// Skip Windows services and other signed-in accounts.
		if id, ok := session(entry.ProcessID); known && ok && id != own {
			continue
		}
		if launcher {
			launcherOpen = true
			continue
		}
		command, running, err := prismCommand(entry.ProcessID)
		if !running {
			continue
		}
		if err != nil {
			unchecked = true
			continue
		}
		if prismGameCommand(command, dir) {
			age, memory := prismUsage(entry.ProcessID)
			game := prismGame{label: prismGameLabel(command, dir, name, entry.ProcessID), pid: entry.ProcessID, age: age, memory: memory,
				profile: prismGameProfile(command, dir), program: name}
			game.client = prismClientCommand(command, dir, game.profile, name)
			game.created, game.writes, game.counted = prismActivity(entry.ProcessID)
			games = append(games, game)
		}
	}
	if len(games) > 0 {
		markHiddenGames(games, prismVisibleWindows())
	}
	return games, launcherOpen, !unchecked && errors.Is(err, windows.ERROR_NO_MORE_FILES)
}

// prismGame describes one running game. Unknown readings stay zero.
type prismGame struct {
	label  string
	pid    uint32
	age    time.Duration
	memory uint64 // Committed bytes, including memory Windows has paged out.
	hidden bool   // Past startup with no visible window.
	shown  bool   // Has a visible window.

	profile string // Empty when the command line doesn't name one.
	program string
	client  bool   // Started through Prism's own game launcher.
	created int64  // Unix nanoseconds. With the PID, this identifies one process.
	writes  uint64 // Write operations so far.
	counted bool   // Both readings above are known.
}

// prismUsage reads the age and memory of a process without changing it.
func prismUsage(pid uint32) (age time.Duration, memory uint64) {
	process, err := windows.OpenProcess(windows.PROCESS_QUERY_LIMITED_INFORMATION, false, pid)
	if err != nil {
		return 0, 0
	}
	defer windows.CloseHandle(process)
	var created, exited, kernel, user windows.Filetime
	if windows.GetProcessTimes(process, &created, &exited, &kernel, &user) == nil {
		age = max(0, time.Since(time.Unix(0, created.Nanoseconds())))
	}
	// PROCESS_MEMORY_COUNTERS, with SIZE_T fields matching the architecture.
	var info struct {
		Size, Faults        uint32
		Peak, WorkingSet    uintptr
		Quota               [4]uintptr
		Committed, PeakUsed uintptr
	}
	info.Size = uint32(unsafe.Sizeof(info))
	if ok, _, _ := prismKernel.NewProc("K32GetProcessMemoryInfo").Call(uintptr(process), uintptr(unsafe.Pointer(&info)), uintptr(info.Size)); ok != 0 {
		memory = uint64(info.Committed)
	}
	return age, memory
}

// Windows never frees callbacks, so every check shares this one.
var prismWindowCallback = sync.OnceValue(func() uintptr {
	visible, owner := prismUser.NewProc("IsWindowVisible"), prismUser.NewProc("GetWindowThreadProcessId")
	return windows.NewCallback(func(hwnd, _ uintptr) uintptr {
		if ok, _, _ := visible.Call(hwnd); ok != 0 {
			var pid uint32
			owner.Call(hwnd, uintptr(unsafe.Pointer(&pid)))
			prismShown.pids[pid] = true
		}
		return 1
	})
})

// prismVisibleWindows lists processes with a visible window. Minimized windows
// count. It returns nil when unsure, including outside a normal desktop.
func prismVisibleWindows() map[uint32]bool {
	prismShown.Lock()
	defer prismShown.Unlock()
	prismShown.pids = map[uint32]bool{}
	if ok, _, _ := prismUser.NewProc("EnumWindows").Call(prismWindowCallback(), 0); ok == 0 || len(prismShown.pids) == 0 {
		return nil
	}
	return prismShown.pids
}

// markHiddenGames ignores new processes, which may not have opened a window yet.
func markHiddenGames(games []prismGame, visible map[uint32]bool) {
	for i := range games {
		games[i].shown = visible[games[i].pid]
		games[i].hidden = visible != nil && !visible[games[i].pid] && games[i].age >= prismStartup
	}
}

func (g prismGame) String() string {
	text := g.label
	if g.memory >= 100<<20 {
		text += fmt.Sprintf(" using %.1f GB of memory", float64(g.memory)/(1<<30))
	}
	if g.hidden {
		text += " with no visible window"
	}
	return text
}

// prismGamesOpen names the games because a closed window can leave Java running.
// A busy check never ends a process. It may still be saving a world.
func prismGamesOpen(games []prismGame, launcher bool) error {
	// List leftovers first, since the player can't find them on screen.
	games = slices.Clone(games)
	sort.SliceStable(games, func(i, j int) bool { return games[i].hidden && !games[j].hidden })
	var names []string
	for _, game := range games[:min(3, len(games))] {
		names = append(names, game.String())
	}
	list := strings.Join(names, ", ")
	if len(games) > 3 {
		list += fmt.Sprintf(" and %d more", len(games)-3)
	}
	message := "Minecraft is still running: " + list + ". "
	if !games[len(games)-1].hidden {
		message += "Save and quit any open game before switching packs or making changes. "
	}
	if games[0].hidden {
		message += "A game with no visible window may not have closed fully. Wait a minute in case it’s still saving, then choose “Find a stuck game” in Prism instances. "
	} else {
		message += "If its window is already closed, wait a minute for it to finish saving. "
	}
	message += "Forcing a game to close can lose unsaved progress."
	if launcher {
		message += " Then close Prism Launcher."
	}
	return errors.New(message)
}

// prismGameLabel shows the profile folder's name, never its path or the command line.
func prismGameLabel(command, dir, program string, pid uint32) string {
	profile := "Unknown profile"
	if id := prismGameProfile(command, dir); id != "" {
		profile = "“" + id + "”"
	}
	return fmt.Sprintf("%s (%s, PID %d)", profile, program, pid)
}

// prismGameProfile returns the profile folder in a command line, or nothing.
func prismGameProfile(command, dir string) string {
	command = strings.ReplaceAll(command, "/", `\`)
	folded, prefix := strings.ToLower(command), strings.ToLower(strings.TrimRight(strings.ReplaceAll(dir, "/", `\`), `\`)+`\`)
	if len(folded) != len(command) {
		command = folded // Lowercasing moved the offsets. Keep the name readable.
	}
	if at := strings.Index(folded, prefix); at >= 0 {
		if id, _, ok := strings.Cut(command[at+len(prefix):], `\`); ok && validPrismID(id) {
			return id
		}
	}
	return ""
}

func prismGameCommand(command, dir string) bool {
	fold := func(s string) string { return strings.ToLower(strings.ReplaceAll(s, "/", `\`)) }
	command = fold(command)
	return strings.Contains(command, "org.prismlauncher.") || strings.Contains(command, strings.TrimRight(fold(dir), `\`)+`\`)
}

// prismCommand reads a process command line through a documented-size query.
// It never reads or changes the memory of the other process.
func prismCommand(pid uint32) (command string, running bool, err error) {
	const queryLimited = windows.PROCESS_QUERY_LIMITED_INFORMATION
	process, err := windows.OpenProcess(queryLimited, false, pid)
	if errors.Is(err, windows.ERROR_INVALID_PARAMETER) {
		return "", false, nil // It closed after the snapshot.
	}
	if err != nil {
		return "", true, err
	}
	defer windows.CloseHandle(process)
	return prismHandleCommand(process)
}

func prismHandleCommand(process windows.Handle) (command string, running bool, err error) {
	const commandLine = 60
	type header struct {
		Length, Maximum uint16
		Buffer          uintptr
	}
	// A command line has at most 65,534 bytes. uint64 keeps the header aligned.
	buffer := make([]uint64, 8400)
	base := uintptr(unsafe.Pointer(&buffer[0]))
	var used uint32
	status, _, _ := prismNT.NewProc("NtQueryInformationProcess").Call(uintptr(process), commandLine,
		uintptr(unsafe.Pointer(&buffer[0])), uintptr(len(buffer)*8), uintptr(unsafe.Pointer(&used)))
	if int32(status) < 0 {
		var code uint32
		if windows.GetExitCodeProcess(process, &code) == nil && code != 259 {
			return "", false, nil
		}
		return "", true, errors.New("command line unavailable")
	}
	h := (*header)(unsafe.Pointer(&buffer[0]))
	size := uintptr(len(buffer) * 8)
	if h.Length == 0 {
		return "", true, errors.New("command line unavailable")
	}
	if h.Buffer < base || h.Buffer-base > size || uintptr(h.Length) > size-(h.Buffer-base) {
		return "", true, errors.New("command line unavailable")
	}
	start := (h.Buffer - base) / 2
	text := unsafe.Slice((*uint16)(unsafe.Pointer(&buffer[0])), len(buffer)*4)
	return windows.UTF16ToString(text[start : start+uintptr(h.Length)/2]), true, nil
}

var favouriteMu sync.Mutex

func prismFavourites(home, id string, enabled *bool) ([]string, error) {
	favouriteMu.Lock()
	defer favouriteMu.Unlock()
	file := filepath.Join(home, "prism-favourites.json")
	ids := []string{}
	info, err := os.Lstat(file)
	if !errors.Is(err, fs.ErrNotExist) {
		invalid := errors.New("Unable to read saved Prism favourites.")
		if err != nil || !info.Mode().IsRegular() || info.Size() > 512<<10 {
			return nil, invalid
		}
		b, e := os.ReadFile(file)
		if e != nil || json.Unmarshal(b, &ids) != nil || ids == nil || len(ids) > 256 {
			return nil, invalid
		}
	}
	if enabled == nil {
		return ids, nil
	}
	i := slices.Index(ids, id)
	if *enabled && i < 0 {
		if len(ids) >= 256 {
			return nil, errors.New("Remove a favourite before adding another.")
		}
		ids = append(ids, id)
	} else if !*enabled && i >= 0 {
		ids = slices.Delete(ids, i, i+1)
	}
	return ids, writeValheim(file, ids)
}
