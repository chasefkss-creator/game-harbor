package minecraft

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"sync"
	"time"
)

const (
	trialLimit   = time.Hour
	trialAddress = "127.0.0.1"
	trialRecord  = "harbor-trial.json"
	backupRecord = "harbor-backup.json"
	backupPin    = "harbor-pinned"
	packFolder   = "pack-settings"
	openMarker   = "harbor-open"
	keepBackups  = 6
	// MaxPinned limits the backups of one world that clean-up must never touch.
	MaxPinned = 10
)

// Kinds of backup. Those made before kinds existed have none. Only good and
// start are made automatically, and only those are ever cleaned up.
const (
	BackupGood   = "good"   // After the server loaded the world and shut down cleanly.
	BackupStart  = "start"  // What was on disk before a start, in case it ends badly.
	BackupManual = "manual" // Made by hand.
	BackupUnsure = "unsure" // Made by hand after a session that did not end cleanly.
)

// Backup is a separate, complete copy of a stopped world.
type Backup struct {
	ID    string
	World World
	At    time.Time
	Kind  string `json:",omitempty"`
	// Listing identifies the saved files, so an unchanged world is not copied twice.
	Listing string `json:",omitempty"`
	// PackSettings is set when a bundled pack's own settings were saved too.
	PackSettings bool `json:",omitempty"`
	Pinned       bool `json:"-"`
}

// Trial describes a disposable copy. ReadySeconds covers Java launch through
// the player list check, and excludes downloads.
type Trial struct {
	ID, Name, Source string
	Pack             Pack
	At               time.Time
	ReadySeconds     *float64
}

// TrialRoot keeps trial copies out of the normal world library.
func TrialRoot(root string) string  { return filepath.Join(root, "trials") }
func backupRoot(root string) string { return filepath.Join(root, "backups") }

func newID() (string, error) {
	var id [8]byte
	if _, err := rand.Read(id[:]); err != nil {
		return "", err
	}
	return hex.EncodeToString(id[:]), nil
}

func copySave(source, target string) error {
	return filepath.WalkDir(source, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(source, path)
		if err != nil {
			return err
		}
		dest := filepath.Join(target, rel)
		if d.IsDir() {
			return os.Mkdir(dest, 0700)
		}
		if !d.Type().IsRegular() {
			return errors.New("World copies require ordinary files.")
		}
		if d.Name() == "session.lock" {
			return nil
		}
		in, err := os.Open(path)
		if err != nil {
			return err
		}
		defer in.Close()
		out, err := os.OpenFile(dest, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
		if err != nil {
			return err
		}
		_, err = io.Copy(out, in)
		if err == nil {
			err = out.Sync()
		}
		return errors.Join(err, out.Close())
	})
}

func hasSave(dir string) bool {
	info, err := os.Lstat(filepath.Join(dir, "world", "level.dat"))
	return err == nil && info.Mode().IsRegular()
}

func readRecord(path string, value any) error {
	info, err := os.Lstat(path)
	if err != nil {
		return err
	}
	if !info.Mode().IsRegular() || info.Size() > 1<<20 {
		return errors.New("Unexpected record file.")
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	return json.Unmarshal(raw, value)
}

// saveListing covers the name, size and time of every file. It is quick even
// for a large world, and any save by the server changes it.
func saveListing(dir string) (string, error) {
	sum := sha256.New()
	err := filepath.WalkDir(dir, func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() || d.Name() == "session.lock" {
			return err
		}
		info, err := d.Info()
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(dir, path)
		fmt.Fprintf(sum, "%q %d %d\n", rel, info.Size(), info.ModTime().UnixNano())
		return err
	})
	return hex.EncodeToString(sum.Sum(nil)), err
}

// Interrupted reports whether the last session did not shut down cleanly.
func (w World) Interrupted(root string) bool {
	_, err := os.Lstat(filepath.Join(w.directory(root), openMarker))
	return err == nil
}

// BackupWorld makes a backup by hand. Clean-up never removes these.
func BackupWorld(root string, w World) (Backup, error) {
	if err := w.validate(); err != nil {
		return Backup{}, err
	}
	source := w.directory(root)
	if !hasSave(source) {
		return Backup{}, errors.New("Start and save this world first.")
	}
	lock, err := os.OpenFile(filepath.Join(source, "harbor.lock"), os.O_CREATE|os.O_RDWR, 0600)
	if err != nil {
		return Backup{}, err
	}
	defer lock.Close()
	if lockFile(lock) != nil {
		return Backup{}, errors.New("Stop this world before backing it up.")
	}
	if err = serverStopped(source); err != nil {
		return Backup{}, err
	}
	kind := BackupManual
	if w.Interrupted(root) {
		kind = BackupUnsure
	}
	return saveBackup(root, w, kind)
}

// saveBackup publishes a backup only after every file has been copied. The
// caller holds the world's lock, and no server has the world open.
func saveBackup(root string, w World, kind string) (Backup, error) {
	source := w.directory(root)
	id, err := newID()
	if err != nil {
		return Backup{}, err
	}
	listing, err := saveListing(filepath.Join(source, "world"))
	if err != nil {
		return Backup{}, err
	}
	options := w.Settings(root)
	w.Options = &options
	b := Backup{ID: id, World: w, At: time.Now().UTC(), Kind: kind, Listing: listing}
	parent := backupRoot(root)
	if err = os.MkdirAll(parent, 0700); err != nil {
		return Backup{}, err
	}
	temp, err := os.MkdirTemp(parent, ".backup-")
	if err != nil {
		return Backup{}, err
	}
	defer os.RemoveAll(temp)
	if err = copySave(filepath.Join(source, "world"), filepath.Join(temp, "world")); err != nil {
		return Backup{}, err
	}
	settings := filepath.Join(temp, packFolder)
	b.PackSettings, err = copyPackSettings(w.Pack, source, settings)
	if errors.Is(err, errPackLink) {
		// A linked settings folder must not stop the world itself from being saved.
		b.PackSettings, err = false, os.RemoveAll(settings)
	}
	if err != nil {
		return Backup{}, err
	}
	data, err := json.Marshal(b)
	if err != nil {
		return Backup{}, err
	}
	if err = writeText(temp, backupRecord, string(data)); err != nil {
		return Backup{}, err
	}
	if err = os.Rename(temp, filepath.Join(parent, "backup-"+id)); err != nil {
		return Backup{}, err
	}
	return b, nil
}

var backupMu sync.Mutex

// autoBackup copies a changed world and then cleans up older automatic copies.
// Each kind keeps its own six, so failed starts cannot push out good saves.
func autoBackup(root string, w World, kind string) error {
	if !hasSave(w.directory(root)) {
		return nil // Nothing saved yet.
	}
	listing, err := saveListing(filepath.Join(w.directory(root), "world"))
	if err != nil {
		return err
	}
	backupMu.Lock() // A pin must not land between choosing an old copy and removing it.
	defer backupMu.Unlock()
	made, _ := Backups(root) // An unreadable backup must not stop new ones.
	made = slices.DeleteFunc(made, func(b Backup) bool { return b.World.ID != w.ID })
	same := len(made) > 0 && made[0].Listing == listing
	if same && (kind != BackupGood || made[0].Kind == BackupGood || made[0].Kind == BackupManual) {
		return nil
	}
	// Any other kind was made by hand, so it stays as it is and a good copy joins it.
	if same && made[0].Kind == BackupStart {
		// The server loaded it and shut down cleanly, so it is a good save after all.
		made[0].Kind = BackupGood
		data, err := json.Marshal(made[0])
		if err != nil {
			return err
		}
		return writeText(filepath.Join(backupRoot(root), "backup-"+made[0].ID), backupRecord, string(data))
	}
	if _, err = saveBackup(root, w, kind); err != nil {
		return err
	}
	kept := 1
	for _, b := range made {
		if b.Kind != kind || b.Pinned {
			continue
		}
		if kept++; kept > keepBackups {
			removeBackup(root, b.ID)
		}
	}
	return nil
}

// removeBackup hides the copy first, so a half-removed one is never offered.
func removeBackup(root, id string) {
	old := filepath.Join(backupRoot(root), "backup-"+id)
	gone := filepath.Join(backupRoot(root), ".removed-"+id)
	if os.Rename(old, gone) == nil {
		os.RemoveAll(gone)
	}
}

// PinBackup keeps a backup out of clean-up, or returns it to normal.
func PinBackup(root, id string, on bool) error {
	backupMu.Lock()
	defer backupMu.Unlock()
	b, dir, err := loadBackup(root, id)
	if err != nil {
		return err
	}
	if !on {
		if err = os.Remove(filepath.Join(dir, backupPin)); os.IsNotExist(err) {
			return nil
		}
		return err
	}
	all, _ := Backups(root)
	pinned := 0
	for _, other := range all {
		if other.World.ID == b.World.ID && other.Pinned && other.ID != id {
			pinned++
		}
	}
	if pinned >= MaxPinned {
		return fmt.Errorf("Each world can keep up to %d saves forever. Stop keeping another one first.", MaxPinned)
	}
	return os.WriteFile(filepath.Join(dir, backupPin), nil, 0600)
}

// BackupFiles returns one backup and the folder that holds its world.
func BackupFiles(root, id string) (Backup, string, error) {
	b, dir, err := loadBackup(root, id)
	return b, filepath.Join(dir, "world"), err
}

func loadBackup(root, id string) (Backup, string, error) {
	var b Backup
	if !idPattern.MatchString(id) {
		return b, "", errors.New("Choose a backup.")
	}
	dir := filepath.Join(backupRoot(root), "backup-"+id)
	info, err := os.Lstat(dir)
	if err != nil || !info.IsDir() || !hasSave(dir) ||
		readRecord(filepath.Join(dir, backupRecord), &b) != nil || b.ID != id || b.World.validate() != nil {
		return Backup{}, "", errors.New("This backup is unavailable.")
	}
	_, err = os.Lstat(filepath.Join(dir, backupPin))
	b.Pinned = err == nil
	return b, dir, nil
}

// Backups lists readable backups, newest first.
func Backups(root string) ([]Backup, error) {
	result := []Backup{}
	entries, err := os.ReadDir(backupRoot(root))
	if os.IsNotExist(err) {
		return result, nil
	}
	if err != nil {
		return result, err
	}
	skipped := 0
	for _, entry := range entries {
		id, ok := strings.CutPrefix(entry.Name(), "backup-")
		if !ok {
			continue
		}
		if b, _, err := loadBackup(root, id); err == nil {
			result = append(result, b)
		} else {
			skipped++
		}
	}
	sort.Slice(result, func(i, j int) bool { return result[i].At.After(result[j].At) })
	if skipped > 0 {
		return result, fmt.Errorf("Could not read %d backup(s). Their files are still on this PC.", skipped)
	}
	return result, nil
}

// RestoreBackup always creates a new world with a new ID.
func RestoreBackup(root, id, name string) (World, error) {
	b, source, err := loadBackup(root, id)
	if err != nil {
		return World{}, err
	}
	settings := ""
	if b.PackSettings {
		settings = filepath.Join(source, packFolder)
	}
	return placeWorld(root, b.World, filepath.Join(source, "world"), settings, name)
}

// PlaceWorld copies a saved world folder into the library under a new ID.
func PlaceWorld(root string, w World, source, name string) (World, error) {
	return placeWorld(root, w, source, "", name)
}

// placeWorld also puts saved pack settings back when settings is not empty.
func placeWorld(root string, w World, source, settings, name string) (World, error) {
	info, err := os.Lstat(filepath.Join(source, "level.dat"))
	if err != nil || !info.Mode().IsRegular() {
		return World{}, errors.New("This copy has no complete Minecraft world.")
	}
	w.Name, w.Anyone = strings.TrimSpace(name), false
	if w.ID, err = newID(); err != nil {
		return World{}, err
	}
	if err = w.validate(); err != nil {
		return World{}, err
	}
	data, err := json.Marshal(w)
	if err != nil {
		return World{}, err
	}
	temp, err := os.MkdirTemp(root, ".restore-")
	if err != nil {
		return World{}, err
	}
	defer os.RemoveAll(temp)
	if err = copySave(source, filepath.Join(temp, "world")); err != nil {
		return World{}, err
	}
	if settings != "" {
		saved, err := copyPackSettings(w.Pack, settings, temp)
		if err != nil {
			return World{}, err
		}
		if !saved {
			return World{}, errors.New("The pack settings in this backup are missing or damaged, so it was not used. Try another one.")
		}
	}
	if err = writeText(temp, "harbor-world.json", string(data)); err != nil {
		return World{}, err
	}
	if err = os.Rename(temp, w.directory(root)); err != nil {
		return World{}, err
	}
	return w, nil
}

// CreateTrial copies w, selects the pack and moves the copy to TrialRoot.
func CreateTrial(root string, w World, p Pack) (World, error) {
	if err := p.validate(); err != nil {
		return World{}, err
	}
	if p.Game != w.Pack.Game {
		return World{}, errors.New("Choose a pack for the exact Minecraft version of this save.")
	}
	if (w.Pack.BundledServer() || p.BundledServer()) && w.Pack.Name != p.Name {
		return World{}, fmt.Errorf("This world needs %s. Another pack would remove its blocks and items.", w.Pack.Name)
	}
	if !hasSave(w.directory(root)) {
		return World{}, errors.New("Start and save this world first.")
	}
	title := []rune("Trial · " + w.Name)
	if len(title) > 60 {
		title = title[:60]
	}
	if err := os.MkdirAll(TrialRoot(root), 0700); err != nil {
		return World{}, err
	}
	trial, err := CopyWorld(root, w, string(title))
	if err != nil {
		return World{}, err
	}
	staged := trial.directory(root) // Created above, so it is safe to remove on failure.
	options := *trial.Options
	options.Hours = 1
	trial.Options, trial.Pack = &options, p
	data, err := json.Marshal(Trial{ID: trial.ID, Name: w.Name, Source: w.ID, Pack: p, At: time.Now().UTC()})
	if err == nil {
		// Try the pack with the settings this world is really played with.
		_, err = copyPackSettings(p, w.directory(root), staged)
	}
	if err == nil {
		err = trial.Store(root)
	}
	if err == nil {
		err = writeText(staged, trialRecord, string(data))
	}
	if err == nil {
		err = os.Rename(staged, trial.directory(TrialRoot(root)))
	}
	if err != nil {
		os.RemoveAll(staged)
		return World{}, err
	}
	return trial, nil
}

// Trials lists trial results, newest first.
func Trials(root string) ([]Trial, error) {
	result := []Trial{}
	entries, err := os.ReadDir(TrialRoot(root))
	if os.IsNotExist(err) {
		return result, nil
	}
	if err != nil {
		return result, err
	}
	for _, entry := range entries {
		id, ok := strings.CutPrefix(entry.Name(), "world-")
		if !ok || !entry.IsDir() || !idPattern.MatchString(id) {
			continue
		}
		var t Trial
		if readRecord(filepath.Join(TrialRoot(root), entry.Name(), trialRecord), &t) == nil && t.ID == id {
			result = append(result, t)
		}
	}
	sort.Slice(result, func(i, j int) bool { return result[i].At.After(result[j].At) })
	return result, nil
}

// StartTrial accepts only copies in TrialRoot and always binds to loopback.
// A ready trial reports the state "trial", which is never offered to friends.
func (h *Host) StartTrial(root string, w World, java string, port int) error {
	if err := w.validate(); err != nil {
		return err
	}
	if w.Anyone || len(w.Players) < 1 || len(w.Players) > 12 {
		return errors.New("Enter 1 to 12 Minecraft Java player names.")
	}
	for _, name := range w.Players {
		if !playerName.MatchString(name) {
			return errors.New("Enter the exact Minecraft Java player names.")
		}
	}
	if !filepath.IsAbs(root) || java != "" && !filepath.IsAbs(java) || port < 1024 || port > 65535 {
		return errors.New("Check your local trial folder, Java path and port.")
	}
	trials := TrialRoot(root)
	dir := w.directory(trials)
	var record Trial
	if readRecord(filepath.Join(dir, trialRecord), &record) != nil || record.ID != w.ID {
		return errors.New("Create a separate trial copy first.")
	}
	options := w.Settings(trials)
	options.Hours = 1
	w.Options = &options

	h.mu.Lock()
	defer h.mu.Unlock()
	if h.current != nil {
		return errors.New("Game Harbor already has a Minecraft server open.")
	}
	ctx, cancel := context.WithCancel(context.Background())
	run := &session{cancel: cancel, done: make(chan struct{})}
	h.current = run
	h.status = Status{Version: w.Pack.Game, State: "preparing", Message: "Checking the trial copy and server download…"}
	go h.watchTrial(run, dir, record)
	go h.run(ctx, run, Launch{World: w, DataDirectory: trials, javaHome: root, Java: java, Address: trialAddress, Port: port, Name: w.Name, Players: w.Players})
	return nil
}

func (h *Host) watchTrial(run *session, dir string, record Trial) {
	poll := time.NewTicker(50 * time.Millisecond)
	defer poll.Stop()
	var launched time.Time
	for {
		select {
		case <-run.done:
			return
		case <-poll.C:
		}
		h.mu.Lock()
		if h.current != run {
			h.mu.Unlock()
			return
		}
		ready := false
		if run.stdin != nil && launched.IsZero() {
			launched = time.Now()
		}
		if h.status.State == "running" {
			h.status.State = "trial"
			h.status.Message = "Join from Minecraft on this PC. The trial stops one hour after launch."
			ready = true
		}
		// Also end a trial that never becomes ready.
		if !launched.IsZero() && time.Since(launched) >= trialLimit {
			h.stopLocked(run)
		}
		h.mu.Unlock()
		if ready {
			seconds := time.Since(launched).Seconds()
			record.ReadySeconds = &seconds
			if data, err := json.Marshal(record); err == nil {
				// A missing measurement must not interrupt play.
				_ = writeText(dir, trialRecord, string(data))
			}
		}
	}
}
