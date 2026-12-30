package main

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	_ "embed"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
	"unsafe"

	"gameharbor/windows/internal/minecraft"
	"golang.org/x/sys/windows"
)

//go:embed backups.js
var backupsJS string

const (
	pinSuffix     = ".pinned"
	unsureSuffix  = ".unsure"
	sessionMarker = "harbor-open"
	maxPinned     = minecraft.MaxPinned
	driveFolder   = "Game Harbor Backups"
	driveRecord   = "harbor-copy.json"
)

var errPinned = fmt.Errorf("Each world can keep up to %d saves forever. Stop keeping another one first.", maxPinned)

// A crash or a power cut leaves this marker behind. A clean stop removes it.
func openSession(dir string)             { _ = os.WriteFile(filepath.Join(dir, sessionMarker), []byte("1"), 0600) }
func closeSession(dir string)            { os.Remove(filepath.Join(dir, sessionMarker)) }
func interruptedSession(dir string) bool { return regularFile(filepath.Join(dir, sessionMarker)) }

// The page gets the same shape for every game. Names and folders for an action
// are always looked up again here, never taken from the page.
type savedCopy struct {
	ID     string `json:"id"`
	At     int64  `json:"at"`
	Bytes  int64  `json:"bytes"`
	Kind   string `json:"kind"` // good, start, manual, unsure or old
	Pinned bool   `json:"pinned"`
	Fixed  bool   `json:"fixed"` // Clean-up never applies to it.
	path   string
}
type savedWorld struct {
	Game      string      `json:"game"`
	ID        string      `json:"id"`
	Name      string      `json:"name"`
	Status    string      `json:"status"` // running, crashed, gone or empty
	LastGood  int64       `json:"lastGood"`
	Instance  string      `json:"instance,omitempty"`
	CanBackup bool        `json:"canBackup,omitempty"`
	Copies    []savedCopy `json:"copies"`
	Retention *int        `json:"retention,omitempty"`
	roomDir   string
	profile   any
}

func (w *savedWorld) finish() {
	slices.SortStableFunc(w.Copies, func(a, b savedCopy) int { return int(b.At - a.At) })
	for _, c := range w.Copies {
		if c.Kind != "start" && c.Kind != "unsure" && c.Kind != "after" {
			w.LastGood = c.At
			break
		}
	}
	if w.Copies == nil {
		w.Copies = []savedCopy{}
	}
}

var errGone = errors.New("That saved copy is no longer available. Refresh the list and choose again.")

func (w savedWorld) find(id string) (savedCopy, error) {
	for _, c := range w.Copies {
		if c.ID == id {
			return c, nil
		}
	}
	return savedCopy{}, errGone
}

var localData = func() (string, error) {
	return windows.KnownFolderPath(windows.FOLDERID_LocalAppData, 0)
}

// A finished copy never changes, so its size is worked out once.
var copySizes sync.Map

func copySize(path string) int64 {
	if size, ok := copySizes.Load(path); ok {
		return size.(int64)
	}
	var total int64
	err := filepath.WalkDir(path, func(_ string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		info, err := d.Info()
		if err == nil {
			total += info.Size()
		}
		return err
	})
	if err == nil {
		copySizes.Store(path, total)
	}
	return total
}

// A world keeps its pack for life, so one label fits all of its copies.
func savedPackLabel(p minecraft.Pack) string {
	if p.Name == "Vanilla" {
		return "Vanilla " + p.Game
	}
	return p.Name
}

// packNote says what a restore brings back beside the world. Only bundled packs
// save their settings, and copies made before that hold just the world.
func packNote(b minecraft.Backup) string {
	switch {
	case !b.World.Pack.BundledServer():
		return ""
	case b.PackSettings:
		return " It uses " + b.World.Pack.Name + " with the pack settings saved in this copy."
	}
	return " It uses " + b.World.Pack.Name + " with the pack’s default settings, because this copy has none saved."
}

func (a *app) savedMinecraft() ([]savedWorld, error) {
	library, problem := minecraft.Library(a.home)
	backups, err := minecraft.Backups(a.home)
	problem = errors.Join(problem, err)
	running := ""
	if !a.minecraftIdle() && !a.trialActive() {
		running = a.world.ID
	}
	var worlds []savedWorld
	index := map[string]int{}
	for _, w := range library {
		item := savedWorld{Game: "minecraft", ID: w.ID, Name: w.Name, Instance: savedPackLabel(w.Pack)}
		if w.ID == running {
			item.Status = "running"
		} else if w.Interrupted(a.home) {
			item.Status = "crashed"
		}
		index[w.ID] = len(worlds)
		worlds = append(worlds, item)
	}
	for _, b := range backups {
		i, ok := index[b.World.ID]
		if !ok {
			i = len(worlds)
			index[b.World.ID] = i
			worlds = append(worlds, savedWorld{Game: "minecraft", ID: b.World.ID, Name: b.World.Name, Status: "gone", Instance: savedPackLabel(b.World.Pack)})
		}
		_, path, err := minecraft.BackupFiles(a.home, b.ID)
		if err != nil {
			continue
		}
		kind := b.Kind
		if kind == "" {
			kind = "old"
		}
		worlds[i].Copies = append(worlds[i].Copies, savedCopy{ID: b.ID, At: b.At.UnixMilli(), Bytes: copySize(path), Kind: kind, Pinned: b.Pinned,
			Fixed: b.Kind != minecraft.BackupGood && b.Kind != minecraft.BackupStart, path: path})
	}
	return worlds, problem
}

func (a *app) savedDedicated(game DedicatedGame) ([]savedWorld, error) {
	dedicatedMu.Lock()
	rooms, err := dedicatedRooms(a.home, game)
	running := ""
	if s := dedicatedRuns[game]; s != nil && s.cancel != nil {
		running = s.ID
	}
	dedicatedMu.Unlock()
	if err != nil {
		return nil, err
	}
	local, err := localData()
	if err != nil {
		return nil, err
	}
	var worlds []savedWorld
	var problem error
	for _, room := range rooms {
		item := savedWorld{Game: string(game), ID: room.ID, Name: room.Name, profile: room}
		// Reading a room must not create its folder.
		dir := filepath.Join(local, "GameHarborWorlds", string(game), room.ID)
		if directPath(dir) {
			copies, err := dedicatedCopies(a.home, local, room)
			if err != nil {
				problem = errors.New("Could not read the saves of " + room.Name + ". Its files are still on this PC.")
			} else {
				keep := dedicatedRetention(dir)
				item.Retention, item.roomDir = &keep, dir
			}
			for _, c := range copies {
				kind := "manual"
				if c.auto {
					kind = "good"
				}
				item.Copies = append(item.Copies, savedCopy{ID: c.Key, At: c.when.UnixMilli(), Bytes: copySize(c.src), Kind: kind, Pinned: c.pinned, Fixed: c.fixed, path: c.src})
			}
			if room.ID == running {
				item.Status = "running"
			} else if prior, next, err := roomSnapshot(local, room); err == nil {
				if choices, err := recoveryChoices(game, prior, next); errors.Is(err, errStillRunning) {
					item.Status = "running"
				} else if err != nil || len(choices) > 0 {
					item.Status = "crashed"
				}
			}
		}
		worlds = append(worlds, item)
	}
	return worlds, problem
}

var valheimMade = regexp.MustCompile("^[0-9]{8}-[0-9]{6}")

func (a *app) savedValheim() ([]savedWorld, error) {
	root := filepath.Join(a.home, "Valheim")
	dirs, err := os.ReadDir(root)
	if err != nil && !os.IsNotExist(err) {
		return nil, err
	}
	running := ""
	if state := valheimStatus(root); state.ID != "" && !strings.HasPrefix(state.Status, "Stopped") && !strings.HasPrefix(state.Status, "Could") {
		running = state.ID
	}
	var worlds []savedWorld
	for _, d := range dirs {
		if !d.IsDir() || !vhID.MatchString(d.Name()) {
			continue
		}
		dir := filepath.Join(root, d.Name())
		p, err := valheimReadProfile(dir, d.Name())
		if err != nil {
			continue
		}
		item := savedWorld{Game: "valheim", ID: p.ID, Name: p.Name, profile: p}
		if p.ID == running {
			item.Status = "running"
		} else if interruptedSession(dir) {
			item.Status = "crashed"
		}
		for _, stamp := range valheimBackups(a.home, p.ID) {
			path := filepath.Join(a.home, "Backups", "valheim", p.ID, stamp)
			made, err := time.ParseInLocation("20060102-150405", valheimMade.FindString(stamp), time.Local)
			if err != nil {
				continue
			}
			kind := "manual"
			switch {
			case regularFile(path + ".auto"):
				kind = "good"
			case regularFile(path + ".start"):
				kind = "start"
			case regularFile(path + unsureSuffix):
				kind = "unsure"
			}
			item.Copies = append(item.Copies, savedCopy{ID: stamp, At: made.UnixMilli(), Bytes: copySize(path), Kind: kind,
				Pinned: regularFile(path + pinSuffix), Fixed: kind == "manual" || kind == "unsure", path: path})
		}
		worlds = append(worlds, item)
	}
	return worlds, nil
}

func (a *app) savedTerraria() ([]savedWorld, error) {
	root := filepath.Join(a.home, "Terraria")
	dirs, err := os.ReadDir(root)
	if err != nil && !os.IsNotExist(err) {
		return nil, err
	}
	terra.Lock()
	running := ""
	if terra.current.Active {
		running = terra.current.ID
	}
	terra.Unlock()
	var worlds []savedWorld
	for _, d := range dirs {
		dir := filepath.Join(root, d.Name())
		p, ok := terraProfile(dir)
		if !d.IsDir() || !idRE.MatchString(d.Name()) || !ok || p.Modded {
			continue
		}
		item := savedWorld{Game: "terraria", ID: p.ID, Name: p.Name, profile: p}
		if p.ID == running {
			item.Status = "running"
		} else if interruptedSession(dir) {
			item.Status = "crashed"
		}
		for _, file := range terraBackups(dir) {
			part := terraSnapshot.FindStringSubmatch(file)
			made, _ := strconv.ParseInt(part[2], 10, 64)
			path := filepath.Join(dir, "snapshots", file)
			kind := part[1]
			if kind == "auto" {
				kind = "good"
			} else if kind == "manual" && regularFile(path+unsureSuffix) {
				kind = "unsure"
			}
			item.Copies = append(item.Copies, savedCopy{ID: file, At: made / 1e6, Bytes: copySize(path), Kind: kind,
				Pinned: regularFile(path + pinSuffix), Fixed: part[1] == "manual", path: path})
		}
		worlds = append(worlds, item)
	}
	return worlds, nil
}

func (a *app) savedWorlds(game string) ([]savedWorld, error) {
	var worlds []savedWorld
	var err error
	switch game {
	case "minecraft":
		worlds, err = a.savedMinecraft()
	case "prism":
		worlds, err = a.savedPrism()
	case "valheim":
		worlds, err = a.savedValheim()
	case "terraria":
		worlds, err = a.savedTerraria()
	case "zomboid", "palworld":
		worlds, err = a.savedDedicated(DedicatedGame(game))
	default:
		return nil, errInvalid
	}
	for i := range worlds {
		worlds[i].finish()
	}
	return worlds, err
}

type backupsRequest struct {
	Template, Version                      string
	Game, World, Copy, Name, Drive, Folder string
	Pinned, Confirm, Quick                 bool
	Retention                              int
}

func (a *app) findCopy(q backupsRequest) (savedWorld, savedCopy, error) {
	worlds, err := a.savedWorlds(q.Game)
	for _, w := range worlds {
		if w.ID == q.World {
			c, err := w.find(q.Copy)
			return w, c, err
		}
	}
	if err == nil {
		err = errors.New("That world is no longer available. Refresh the list and choose again.")
	}
	return savedWorld{}, savedCopy{}, err
}

// Copying a large world can take minutes, so one job runs beside the dashboard.
type backupJob struct {
	Restored *restoredWorld `json:"restored,omitempty"`
	ID       int            `json:"id"`
	Busy     bool           `json:"busy"`
	Message  string         `json:"message"`
	Error    string         `json:"error"`
	Done     int64          `json:"done"`
	Total    int64          `json:"total"`
}

var backupWork struct {
	sync.Mutex
	backupJob
	done chan struct{}
	stop context.CancelFunc
}

func setRestoredWorld(target *restoredWorld) {
	backupWork.Lock()
	defer backupWork.Unlock()
	backupWork.Restored = target
}

func currentJob() backupJob {
	backupWork.Lock()
	defer backupWork.Unlock()
	return backupWork.backupJob
}

func startJob(message string, total int64, work func(context.Context, func(int64)) (string, error)) error {
	backupWork.Lock()
	defer backupWork.Unlock()
	if backupWork.Busy {
		return errors.New("Wait for the current copy to finish.")
	}
	ctx, stop := context.WithCancel(context.Background())
	done := make(chan struct{})
	backupWork.backupJob = backupJob{ID: backupWork.ID + 1, Busy: true, Message: message, Total: total}
	backupWork.done, backupWork.stop = done, stop
	go func() {
		defer close(done)
		defer stop()
		result, err := work(ctx, func(n int64) {
			backupWork.Lock()
			defer backupWork.Unlock()
			backupWork.Done += n
		})
		backupWork.Lock()
		defer backupWork.Unlock()
		backupWork.Busy = false
		backupWork.Message = result
		if err != nil {
			backupWork.Message, backupWork.Error = "", err.Error()
		}
	}()
	return nil
}

func started(err error) (any, error) {
	if err != nil {
		return nil, err
	}
	return currentJob(), nil
}

// stopBackups ends a copy when the app closes. Unfinished copies are removed.
func stopBackups() {
	backupWork.Lock()
	done, stop := backupWork.done, backupWork.stop
	backupWork.Unlock()
	if done != nil {
		stop()
		<-done
	}
}

func (a *app) backups(operation, payload string) (any, error) {
	var q backupsRequest
	if payload != "" && json.Unmarshal([]byte(payload), &q) != nil {
		return nil, errInvalid
	}
	switch operation {
	case "list":
		worlds, warnings := []savedWorld{}, []string{}
		for _, game := range []string{"minecraft", "prism", "valheim", "zomboid", "palworld", "terraria"} {
			found, err := a.savedWorlds(game)
			if err != nil {
				warnings = append(warnings, err.Error())
			}
			worlds = append(worlds, found...)
		}
		return map[string]any{"worlds": worlds, "warnings": warnings, "job": currentJob()}, nil
	case "job":
		return currentJob(), nil
	case "drives":
		return driveCopies(a.home), nil
	case "play":
		target := currentJob().Restored
		if target == nil || !q.Confirm || q.World != target.ID {
			return nil, errors.New("Confirm the restored world before playing.")
		}
		return started(startJob("Backing up worlds before play…", 0, func(ctx context.Context, _ func(int64)) (string, error) {
			setRestoredWorld(target)
			request := prismRequest{Instance: target.Instance, Revision: target.revision, Confirm: true}
			_, err := launchPrism(ctx, a.home, request, target, q.Quick)
			return "Launch requested from Prism. If Minecraft shows the menu, choose Singleplayer and the folder “" + target.Folder + "”.", prismFailure(err)
		}))
	case "manual":
		if q.Game != "prism" {
			return nil, errInvalid
		}
		worlds, err := a.savedPrism()
		if err != nil {
			return nil, err
		}
		for _, w := range worlds {
			if w.ID == q.World && w.CanBackup {
				return started(startJob("Backing up "+w.Name+"…", 0, func(ctx context.Context, _ func(int64)) (string, error) {
					return "Saved a copy of " + w.Name + ".", prismFailure(manualPrismWorld(ctx, a.home, w.profile.(prismWorldProfile)))
				}))
			}
		}
		return nil, errGone
	case "retention":
		if (q.Game != "zomboid" && q.Game != "palworld") || !validRetention(q.Retention) {
			return nil, errInvalid
		}
		worlds, err := a.savedDedicated(DedicatedGame(q.Game))
		for _, w := range worlds {
			if w.ID == q.World && w.roomDir != "" {
				keptMu.Lock()
				defer keptMu.Unlock()
				return nil, writeValheim(filepath.Join(w.roomDir, "retention.json"), q.Retention)
			}
		}
		if err != nil {
			return nil, err
		}
		return nil, errGone
	case "pin":
		w, c, err := a.findCopy(q)
		if err != nil {
			return nil, err
		}
		return nil, a.pinCopy(w, c, q.Pinned)
	case "serverPlan", "serverCopy":
		if q.Game != "prism" {
			return nil, errInvalid
		}
		_, c, err := a.findCopy(q)
		if err != nil {
			return nil, err
		}
		version, err := serverSaveVersion(c.path)
		if err != nil {
			return nil, err
		}
		choices := []map[string]string{}
		packs := map[string]minecraft.Pack{}
		add := func(id, label string, p minecraft.Pack) {
			packs[id] = p
			choices = append(choices, map[string]string{"id": id, "label": label})
		}
		if _, ok := minecraft.FindRelease(version); ok && version != "1.16.5" {
			add("vanilla", "Vanilla · no gameplay mods", minecraft.Vanilla(version))
		}
		library, err := minecraft.Library(a.home)
		if err != nil {
			return nil, err
		}
		for _, w := range library {
			if w.Pack.Game == version && w.Pack.Name != "Vanilla" {
				add(w.ID, w.Pack.Name+" · from "+w.Name, w.Pack)
			}
		}
		if operation == "serverPlan" {
			return map[string]any{"version": version, "choices": choices}, nil
		}
		pack, ok := packs[q.Template]
		name := strings.TrimSpace(q.Name)
		if !ok || !q.Confirm || version != q.Version || !minecraft.ValidWorldTitle(name) {
			return nil, errors.New("Review the matching server settings and name again.")
		}
		return started(startJob("Copying to a new server…", 0, func(ctx context.Context, _ func(int64)) (string, error) {
			return a.serverCopy(ctx, c, pack, name)
		}))
	case "verify":
		if q.Game != "prism" {
			return nil, errInvalid
		}
		w, c, err := a.findCopy(q)
		if err != nil {
			return nil, err
		}
		return started(startJob("Checking "+w.Name+"…", c.Bytes, func(ctx context.Context, progress func(int64)) (string, error) {
			return verifyPrismWorld(ctx, c.path, c.path, progress)
		}))
	case "restore":
		w, c, err := a.findCopy(q)
		if err != nil {
			return nil, err
		}
		return started(startJob("Restoring "+w.Name+"…", 0, func(ctx context.Context, _ func(int64)) (string, error) {
			note := ""
			if w.Game == "minecraft" {
				if b, _, err := minecraft.BackupFiles(a.home, c.ID); err == nil {
					note = packNote(b)
				}
			}
			name, err := a.restoreCopyWithContext(ctx, w, c, q.Name)
			if err == nil && w.Game == "prism" {
				setRestoredWorld(restoredPrismWorld(w.profile.(prismWorldProfile).Instance, name))
			}
			return "Restored as " + name + ". The original world was not changed." + note, err
		}))
	case "export":
		w, c, err := a.findCopy(q)
		if err != nil {
			return nil, err
		}
		target, err := findDrive(a.home, q.Drive)
		if err != nil {
			return nil, err
		}
		return started(startJob("Saving "+w.Name+" to "+target.Label+"…", c.Bytes, func(ctx context.Context, progress func(int64)) (string, error) {
			note := ""
			if w.Game == "minecraft" {
				if b, _, err := minecraft.BackupFiles(a.home, c.ID); err == nil && b.PackSettings {
					note = " It holds the world and pack version. Changed pack settings stay on this PC."
				}
			}
			return "Saved " + w.Name + " to " + target.Label + "." + note, a.exportCopy(ctx, w, c, target, progress)
		}))
	case "check":
		dir, record, err := openDriveCopy(a.home, q.Drive, q.Folder)
		if err != nil {
			return nil, err
		}
		return started(startJob("Checking "+record.World+"…", record.Bytes, func(ctx context.Context, progress func(int64)) (string, error) {
			return checkCopy(ctx, dir, record, progress)
		}))
	case "import":
		dir, record, err := openDriveCopy(a.home, q.Drive, q.Folder)
		if err != nil {
			return nil, err
		}
		return started(startJob("Bringing back "+record.World+"…", record.Bytes, func(ctx context.Context, progress func(int64)) (string, error) {
			name, err := a.importCopy(ctx, dir, record, q.Name, progress)
			if err == nil && record.Game == "prism" {
				var profile prismWorldProfile
				if json.Unmarshal(record.Profile, &profile) == nil {
					setRestoredWorld(restoredPrismWorld(profile.Instance, name))
				}
			}
			return "Brought back as " + name + ". The copy on your drive was not changed.", err
		}))
	}
	return nil, errors.New("Unsupported backup action.")
}

func (a *app) pinCopy(w savedWorld, c savedCopy, on bool) error {
	if c.Fixed {
		return errors.New("This copy is always kept.")
	}
	switch w.Game {
	case "minecraft":
		return minecraft.PinBackup(a.home, c.ID, on)
	case "zomboid", "palworld":
		return pinDedicated(filepath.Dir(filepath.Dir(c.path)), filepath.Base(c.path), on)
	}
	if w.Game == "prism" {
		if !prismMu.TryLock() {
			return errors.New("Wait for the Prism copy to finish.")
		}
		defer prismMu.Unlock()
		if !directPath(c.path) {
			return errGone
		}
		if on {
			pinned := 0
			for _, copy := range w.Copies {
				if copy.ID != c.ID && regularFile(copy.path+pinSuffix) {
					pinned++
				}
			}
			if pinned >= maxPinned {
				return errPinned
			}
			marker := c.path + pinSuffix
			if regularFile(marker) {
				return nil
			}
			f, err := os.OpenFile(marker, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
			if err != nil {
				return prismFailure(err)
			}
			_, err = f.WriteString("1")
			return errors.Join(prismFailure(err), prismFailure(f.Close()))
		}
	}
	if !on {
		if err := os.Remove(c.path + pinSuffix); err != nil && !os.IsNotExist(err) {
			return err
		}
		return nil
	}
	pinned := 0
	for _, other := range w.Copies {
		if other.Pinned && other.ID != c.ID {
			pinned++
		}
	}
	if pinned >= maxPinned {
		return errPinned
	}
	if w.Game == "terraria" { // Held while it cleans up.
		terra.Lock()
		defer terra.Unlock()
	}
	if err := os.WriteFile(c.path+pinSuffix, []byte("1"), 0600); err != nil {
		return err
	}
	if !directPath(c.path) { // Cleaned up a moment ago.
		os.Remove(c.path + pinSuffix)
		return errGone
	}
	return nil
}

func (a *app) restoreCopyWithContext(ctx context.Context, w savedWorld, c savedCopy, name string) (string, error) {
	send := func(value any) string { raw, _ := json.Marshal(value); return string(raw) }
	var err error
	switch w.Game {
	case "minecraft":
		_, err = minecraft.RestoreBackup(a.home, c.ID, name)
	case "prism":
		err = prismFailure(restorePrismWorld(ctx, c.path, w.profile.(prismWorldProfile), strings.TrimSpace(name)))
	case "zomboid", "palworld":
		_, err = handleDedicated(a.home, "restore", send(map[string]any{"ID": w.ID, "Game": w.Game, "Name": name, "Backup": c.ID}))
	case "valheim":
		_, err = handleValheim(a.home, "restore", send(valheimRequest{Profile: w.profile.(valheimProfile), Backup: c.ID, CopyName: name}))
	case "terraria":
		_, err = a.terraria("restore", send(terrariaRequest{Profile: w.profile.(terrariaProfile), Backup: c.ID, CopyName: name}))
	default:
		err = errInvalid
	}
	return strings.TrimSpace(name), err
}

type drive struct {
	ID    string `json:"id"`
	Label string `json:"label"`
	Free  int64  `json:"free"`
	root  string
}

// physicalDisk identifies the disk behind a drive letter, or -1. Two letters can
// be partitions of one disk, which would fail together.
func physicalDisk(letter string) int {
	path, _ := windows.UTF16PtrFromString(`\\.\` + letter)
	disk, err := windows.CreateFile(path, 0, windows.FILE_SHARE_READ|windows.FILE_SHARE_WRITE, nil, windows.OPEN_EXISTING, 0, 0)
	if err != nil {
		return -1
	}
	defer windows.CloseHandle(disk)
	var number struct{ Type, Number, Partition uint32 }
	var size uint32
	const storageDeviceNumber = 0x2D1080 // IOCTL_STORAGE_GET_DEVICE_NUMBER
	if windows.DeviceIoControl(disk, storageDeviceNumber, nil, 0, (*byte)(unsafe.Pointer(&number)), uint32(unsafe.Sizeof(number)), &size, nil) != nil {
		return -1
	}
	return int(number.Number)
}

// Only drives other than the one that holds Game Harbor. A copy on the same
// drive would be lost along with the original. Replaced in tests.
var listDrives = func(home string) []drive {
	mask, err := windows.GetLogicalDrives()
	if err != nil {
		return nil
	}
	own := physicalDisk(filepath.VolumeName(home))
	var result []drive
	for i := range 26 {
		if mask&(1<<i) == 0 {
			continue
		}
		root := string(rune('A'+i)) + `:\`
		if strings.EqualFold(filepath.VolumeName(home), root[:2]) {
			continue
		}
		path, _ := windows.UTF16PtrFromString(root)
		if kind := windows.GetDriveType(path); kind != windows.DRIVE_FIXED && kind != windows.DRIVE_REMOVABLE {
			continue
		}
		if disk := physicalDisk(root[:2]); disk >= 0 && disk == own {
			continue
		}
		var free, total, all uint64
		if windows.GetDiskFreeSpaceEx(path, &free, &total, &all) != nil {
			continue // An empty card reader.
		}
		var name [windows.MAX_PATH + 1]uint16
		var flags uint32
		if windows.GetVolumeInformation(path, &name[0], uint32(len(name)), nil, nil, &flags, nil, 0) != nil || flags&windows.FILE_READ_ONLY_VOLUME != 0 {
			continue
		}
		label := windows.UTF16ToString(name[:])
		if label == "" {
			label = "Drive"
		}
		result = append(result, drive{ID: root[:2], Label: label + " (" + root[:2] + ")", Free: int64(free), root: root})
	}
	return result
}

func findDrive(home, id string) (drive, error) {
	for _, d := range listDrives(home) {
		if d.ID == id {
			return d, nil
		}
	}
	return drive{}, errors.New("That drive is not connected. Plug it in and refresh.")
}

type driveFile struct {
	Size int64
	Hash string
}

// driveCopy describes one world on another drive. It holds no passwords.
type driveCopy struct {
	Format                 int
	App, Game, World, Kind string
	At, Bytes              int64
	Profile                json.RawMessage
	Files                  map[string]driveFile
}

func readDriveCopy(dir string) (driveCopy, error) {
	var record driveCopy
	file := filepath.Join(dir, driveRecord)
	info, err := os.Lstat(file)
	if err != nil || !info.Mode().IsRegular() || info.Size() > 64<<20 {
		return record, errInvalid
	}
	raw, err := os.ReadFile(file)
	if err != nil || json.Unmarshal(raw, &record) != nil || record.Format != 1 || len(record.Files) == 0 {
		return record, errInvalid
	}
	return record, nil
}

func driveCopies(home string) any {
	type row struct {
		Drive  string `json:"drive"`
		Folder string `json:"folder"`
		Game   string `json:"game"`
		World  string `json:"world"`
		Kind   string `json:"kind"`
		At     int64  `json:"at"`
		Bytes  int64  `json:"bytes"`
		Usable bool   `json:"usable"`
	}
	drives, copies, unreadable := listDrives(home), []row{}, 0
	if drives == nil {
		drives = []drive{}
	}
	for _, d := range drives {
		entries, _ := os.ReadDir(filepath.Join(d.root, driveFolder))
		for _, entry := range entries {
			if !entry.IsDir() || strings.HasPrefix(entry.Name(), ".") {
				continue
			}
			if r, err := readDriveCopy(filepath.Join(d.root, driveFolder, entry.Name())); err == nil {
				copies = append(copies, row{d.ID, entry.Name(), r.Game, r.World, r.Kind, r.At, r.Bytes, r.App == "windows"})
			} else {
				unreadable++
			}
		}
	}
	slices.SortStableFunc(copies, func(a, b row) int { return int(b.At - a.At) })
	return map[string]any{"drives": drives, "copies": copies, "unreadable": unreadable}
}

func openDriveCopy(home, id, folder string) (string, driveCopy, error) {
	d, err := findDrive(home, id)
	if err != nil {
		return "", driveCopy{}, err
	}
	if folder == "" || strings.HasPrefix(folder, ".") || !filepath.IsLocal(folder) || filepath.Base(folder) != folder {
		return "", driveCopy{}, errInvalid
	}
	dir := filepath.Join(d.root, driveFolder, folder)
	record, err := readDriveCopy(dir)
	if err != nil {
		return "", record, errors.New("This copy cannot be read. Check the drive and refresh.")
	}
	if record.App != "windows" {
		return "", record, errors.New("This copy was made by Game Harbor on Linux. Bring it back there.")
	}
	return dir, record, nil
}

// copyChecked copies one file and returns its size and hash.
func copyChecked(ctx context.Context, in io.Reader, target string, progress func(int64)) (driveFile, error) {
	out, err := os.OpenFile(target, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if err != nil {
		return driveFile{}, err
	}
	file, err := hashCopy(ctx, in, out, progress)
	if err == nil {
		err = out.Sync()
	}
	return file, errors.Join(err, out.Close())
}

func hashCopy(ctx context.Context, in io.Reader, out io.Writer, progress func(int64)) (driveFile, error) {
	hash := sha256.New()
	var size int64
	buffer := make([]byte, 1<<20)
	for {
		if err := ctx.Err(); err != nil {
			return driveFile{}, err
		}
		n, err := in.Read(buffer)
		hash.Write(buffer[:n])
		if _, e := out.Write(buffer[:n]); e != nil {
			return driveFile{}, e
		}
		size += int64(n)
		progress(int64(n))
		if err == io.EOF {
			return driveFile{size, hex.EncodeToString(hash.Sum(nil))}, nil
		}
		if err != nil {
			return driveFile{}, err
		}
	}
}

// Game Harbor writes these again at every start, or the game does not need them.
// They can hold passwords, addresses and chat, so they stay on this PC.
const (
	leaveOut = iota + 1
	cleanSettings
)

var secretSetting = regexp.MustCompile(`(?im)^([ \t]*[a-z0-9_]*(?:password|token)[a-z0-9_]*[ \t]*=)[^\r\n]*`)

func private(game, rel string) int {
	parts := strings.Split(strings.ToLower(filepath.ToSlash(rel)), "/")
	switch {
	case game != "zomboid" && game != "palworld":
	case parts[0] == "logs" || parts[0] == "crashes" || game == "palworld" && parts[0] == "config",
		game == "zomboid" && len(parts) == 1 && strings.HasSuffix(parts[0], ".txt"):
		return leaveOut
	case game == "zomboid" && parts[0] == "server" && strings.HasSuffix(rel, ".ini"):
		return cleanSettings
	}
	return 0
}

var plainName = regexp.MustCompile("[^A-Za-z0-9 _-]+")

func (a *app) exportCopy(ctx context.Context, w savedWorld, c savedCopy, d drive, progress func(int64)) error {
	if d.Free < c.Bytes+64<<20 {
		return errors.New("There is not enough free space on " + d.Label + ".")
	}
	var profile any
	switch p := w.profile.(type) {
	case HostRoom:
		p.Admin, p.Password = "", ""
		profile = p
	case valheimProfile, terrariaProfile, prismWorldProfile:
		profile = p
	default:
		b, _, err := minecraft.BackupFiles(a.home, c.ID)
		if err != nil {
			return err
		}
		b.World.Players = nil
		profile = b.World
	}
	raw, err := json.Marshal(profile)
	if err != nil {
		return err
	}
	fail := func(err error) error {
		if ctx.Err() != nil {
			return errors.New("The copy was cancelled.")
		}
		return errors.New("Could not finish the copy on " + d.Label + ". Check that it is connected and has free space.")
	}
	parent := filepath.Join(d.root, driveFolder)
	if err = os.Mkdir(parent, 0700); err != nil && !os.IsExist(err) || !directPath(parent) {
		return fail(err)
	}
	stage, err := os.MkdirTemp(parent, ".partial-")
	if err != nil {
		return fail(err)
	}
	defer os.RemoveAll(stage)
	record := driveCopy{Format: 1, App: "windows", Game: w.Game, World: w.Name, Kind: c.Kind, At: c.At, Profile: raw, Files: map[string]driveFile{}}
	data := filepath.Join(stage, "data")
	if err = os.Mkdir(data, 0700); err != nil {
		return fail(err)
	}
	var seen int64
	save := func(source, rel string) error {
		in, err := os.Open(source)
		if err != nil {
			return err
		}
		defer in.Close()
		info, err := in.Stat()
		if err != nil {
			return err
		}
		seen += info.Size()
		var body io.Reader = in
		switch private(w.Game, rel) {
		case leaveOut:
			return nil
		case cleanSettings:
			raw, err := io.ReadAll(in)
			if err != nil {
				return err
			}
			body = bytes.NewReader(secretSetting.ReplaceAll(raw, []byte("$1")))
		}
		file, err := copyChecked(ctx, body, filepath.Join(data, rel), progress)
		record.Files[filepath.ToSlash(rel)] = file
		record.Bytes += file.Size
		return err
	}
	if w.Game == "terraria" {
		err = save(c.path, "harbor.wld")
	} else {
		err = filepath.WalkDir(c.path, func(path string, e fs.DirEntry, err error) error {
			if err != nil {
				return err
			}
			rel, err := filepath.Rel(c.path, path)
			if err != nil || rel == "." {
				return err
			}
			if w.Game == "prism" && !directPath(path) {
				return errPrismLink
			}
			if e.IsDir() {
				return os.Mkdir(filepath.Join(data, rel), 0700)
			}
			if !e.Type().IsRegular() {
				return errInvalid
			}
			return save(path, rel)
		})
	}
	if err != nil {
		return fail(err)
	}
	if seen != c.Bytes || len(record.Files) == 0 {
		return errGone // Clean-up removed it while it was being read.
	}
	if w.Game == "prism" {
		// Compare staged bytes with the local checksum before publishing.
		if _, err := verifyPrismWorld(ctx, c.path, data, nil); err != nil {
			return err
		}
	}
	if err = writeValheim(filepath.Join(stage, driveRecord), record); err != nil {
		return fail(err)
	}
	name := strings.TrimSpace(plainName.ReplaceAllString(w.Name, " "))
	name = fmt.Sprintf("%s %s %s %s", w.Game, name, time.UnixMilli(c.At).Format("2006-01-02 1504"), rand.Text()[:6])
	if err = os.Rename(stage, filepath.Join(parent, strings.Join(strings.Fields(name), " "))); err != nil {
		return fail(err)
	}
	return nil
}

var (
	errDamaged    = errors.New("This copy is damaged or incomplete, so it was not used. Try another one.")
	errUnsafeFile = errors.New("This copy lists an unsafe file, so it was not used.")
	errSettings   = errors.New("The settings in this copy cannot be read, so it was not used.")
)

// importSpace is the free space on the drive that holds path. Replaced in tests.
var importSpace = func(path string) (int64, error) {
	name, err := windows.UTF16PtrFromString(path)
	if err != nil {
		return 0, err
	}
	var free uint64
	err = windows.GetDiskFreeSpaceEx(name, &free, nil, nil)
	return int64(free), err
}

// openReadyCopy finds missing, resized or unsafe files and unreadable server
// settings before anything is copied. The root refuses links and junctions that
// lead out of the copy.
func openReadyCopy(dir string, record driveCopy) (*os.Root, error) {
	data := filepath.Join(dir, "data")
	if !directPath(data) {
		return nil, errDamaged
	}
	root, err := os.OpenRoot(data)
	if err != nil {
		return nil, errDamaged
	}
	if err = readyCopy(root, data, record); err != nil {
		root.Close()
		return nil, err
	}
	return root, nil
}

func readyCopy(root *os.Root, data string, record driveCopy) error {
	var total int64
	for rel, want := range record.Files {
		local, err := filepath.Localize(rel)
		if err != nil {
			return errUnsafeFile
		}
		info, err := root.Lstat(local)
		if err != nil || !directPath(filepath.Join(data, local)) || !info.Mode().IsRegular() || info.Size() != want.Size {
			return errDamaged
		}
		total += info.Size()
	}
	if total != record.Bytes {
		return errDamaged
	}
	switch record.Game {
	case "minecraft":
		if _, ok := record.Files["level.dat"]; !ok {
			return errDamaged
		}
		var w minecraft.World
		if json.Unmarshal(record.Profile, &w) != nil || w.Options != nil && w.Options.Validate() != nil {
			return errSettings
		}
		if _, ok := w.Pack.Release(); !ok {
			return errors.New("This build of Game Harbor does not have the Minecraft version in this copy. Update it and try again.")
		}
	case "prism", "zomboid", "palworld", "valheim", "terraria":
	default:
		return errSettings
	}
	return nil
}

// checkCopy reads a whole copy and compares it with its record. It writes nothing.
func checkCopy(ctx context.Context, dir string, record driveCopy, progress func(int64)) (string, error) {
	root, err := openReadyCopy(dir, record)
	if err != nil {
		return "", err
	}
	defer root.Close()
	for rel, want := range record.Files {
		local, err := filepath.Localize(rel)
		if err != nil {
			return "", errUnsafeFile
		}
		in, err := root.Open(local)
		if err != nil {
			return "", errDamaged
		}
		got, err := hashCopy(ctx, in, io.Discard, progress)
		in.Close()
		if ctx.Err() != nil {
			return "", errors.New("The check was cancelled.")
		}
		if err != nil {
			return "", errors.New("Could not read this copy. Check the drive and try again.")
		}
		if got != want {
			return "", errDamaged
		}
	}
	settings := ""
	if record.Game == "minecraft" {
		settings = " and the server settings can be read"
	}
	return "Check passed. Every file matches its saved checksum" + settings + ". No world was created.", nil
}

// importCopy checks every file against the record before a world is created.
func (a *app) importCopy(ctx context.Context, dir string, record driveCopy, name string, progress func(int64)) (string, error) {
	name = strings.TrimSpace(name)
	if record.Game == "minecraft" && !minecraft.ValidWorldTitle(name) {
		return name, errors.New("Give this server a name of 1–60 characters without & or backslashes.")
	}
	root, err := openReadyCopy(dir, record)
	if err != nil {
		return name, err
	}
	defer root.Close()
	need := record.Bytes + 64<<20
	if record.Game == "minecraft" { // Copied once more before the checked files are removed.
		need += record.Bytes
	}
	if free, err := importSpace(a.home); err == nil && free < need {
		return name, errors.New("There is not enough free space on this PC to bring this world back.")
	}
	stage, err := os.MkdirTemp(a.home, ".import-")
	if err != nil {
		return name, err
	}
	defer os.RemoveAll(stage)
	for rel, want := range record.Files {
		local, err := filepath.Localize(rel)
		if err != nil {
			return name, errUnsafeFile
		}
		target := filepath.Join(stage, local)
		if err = os.MkdirAll(filepath.Dir(target), 0700); err != nil {
			return name, err
		}
		in, err := root.Open(local)
		if err != nil {
			return name, errDamaged
		}
		got, err := copyChecked(ctx, in, target, progress)
		in.Close()
		if err != nil {
			return name, errors.New("Could not copy the world to this PC. Check the drive and free disk space.")
		}
		if got != want {
			return name, errDamaged
		}
	}
	bad := errSettings
	switch record.Game {
	case "minecraft":
		var w minecraft.World
		if json.Unmarshal(record.Profile, &w) != nil {
			return name, bad
		}
		_, err = minecraft.PlaceWorld(a.home, w, stage, name)
	case "prism":
		var p prismWorldProfile
		if json.Unmarshal(record.Profile, &p) != nil || !validPrismID(p.Instance) {
			return name, bad
		}
		err = prismFailure(restorePrismWorld(ctx, stage, p, name))
	case "zomboid", "palworld":
		var room HostRoom
		if json.Unmarshal(record.Profile, &room) != nil || string(room.Game) != record.Game {
			return name, bad
		}
		local, e := localData()
		if e != nil {
			return name, e
		}
		room.Name = name
		err = addDedicated(a.home, local, stage, room)
	case "valheim":
		var p valheimProfile
		if json.Unmarshal(record.Profile, &p) != nil || !validValheim(p) {
			return name, bad
		}
		if !vhName.MatchString(name) {
			return name, errors.New("Choose a name of 1 to 40 letters, numbers or spaces.")
		}
		if err = os.MkdirAll(filepath.Join(a.home, "Valheim"), 0700); err == nil {
			_, err = placeValheim(a.home, p, stage, name)
		}
	case "terraria":
		var p terrariaProfile
		if json.Unmarshal(record.Profile, &p) != nil {
			return name, bad
		}
		err = a.placeTerraria(p, filepath.Join(stage, "harbor.wld"), name)
	default:
		err = bad
	}
	return name, err
}

func (a *app) placeTerraria(p terrariaProfile, source, name string) error {
	var id [16]byte
	if _, err := rand.Read(id[:]); err != nil {
		return err
	}
	p.ID, p.Name, p.PendingCreation = hex.EncodeToString(id[:]), name, false
	if !p.valid() || p.Modded {
		return errors.New("Choose a name of 1 to 40 letters, numbers or spaces.")
	}
	if !terraWorldFile(source) {
		return errors.New("This copy has no complete Terraria world.")
	}
	root := filepath.Join(a.home, "Terraria")
	if err := os.MkdirAll(root, 0700); err != nil {
		return err
	}
	stage, err := os.MkdirTemp(root, ".restore-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(stage)
	in, err := os.Open(source)
	if err != nil {
		return err
	}
	defer in.Close()
	if _, err = copyChecked(context.Background(), in, filepath.Join(stage, "harbor.wld"), func(int64) {}); err != nil {
		return err
	}
	if err = writeValheim(filepath.Join(stage, "profile.json"), p); err != nil {
		return err
	}
	return os.Rename(stage, filepath.Join(root, p.ID))
}

var serverSaveRelease = regexp.MustCompile(`^[0-9]+([.][0-9]+){1,2}$`)

func serverSaveVersion(path string) (string, error) {
	dir, err := openPrismDir(path)
	if err != nil {
		return "", prismFailure(err)
	}
	defer dir.Close()
	data, _, err := readPrismToken(dir, "level.dat", 2<<20)
	if err != nil {
		return "", prismFailure(err)
	}
	version := prismLevelField(data, true)
	if !serverSaveRelease.MatchString(version) {
		return "", errors.New("Could not read a release version from level.dat. Save the world in its original version and back it up again.")
	}
	return version, nil
}

func (a *app) serverCopy(ctx context.Context, c savedCopy, p minecraft.Pack, name string) (string, error) {
	free, err := prismFree(a.home)
	if err != nil {
		return "", err
	}
	if c.Bytes < 0 || uint64(c.Bytes) > free/2 || free-2*uint64(c.Bytes) < 64<<20 {
		return "", errors.New("There is not enough free space to copy this world.")
	}
	temp, err := os.MkdirTemp(a.home, ".import-")
	if err != nil {
		return "", err
	}
	defer os.RemoveAll(temp)
	err = func() error {
		prismMu.Lock()
		defer prismMu.Unlock()
		expected, e := expectedPrismChecksum(c.path)
		if e != nil {
			return e
		}
		if expected == "" {
			return errors.New("Make a fresh backup with a checksum first.")
		}
		return publishPrismWorld(ctx, c.path, temp, "save", func() error { return ctx.Err() }, prismWorldInventory{})
	}()
	if err != nil {
		return "", prismFailure(err)
	}
	path := filepath.Join(temp, "save")
	version, err := serverSaveVersion(path)
	if err != nil || version != p.Game {
		return "", errors.New("The world version changed. Review the copy again.")
	}
	options := minecraft.Defaults()
	if err = ctx.Err(); err != nil {
		return "", err
	}
	if _, err = minecraft.PlaceWorld(a.home, minecraft.World{Pack: p, Options: &options}, path, name); err != nil {
		return "", err
	}
	return "Created " + name + " for Minecraft " + version + ". Open Servers and choose this saved world to start it. Your singleplayer save is unchanged.", nil
}
