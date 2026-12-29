package minecraft

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"
)

const (
	trialLimit   = time.Hour
	trialAddress = "127.0.0.1"
	trialRecord  = "harbor-trial.json"
	backupRecord = "harbor-backup.json"
)

// Backup is a separate, complete copy of a stopped world.
type Backup struct {
	ID    string
	World World
	At    time.Time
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

// BackupWorld publishes a backup only after every file has been copied.
// Existing backups are never replaced or pruned.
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
	id, err := newID()
	if err != nil {
		return Backup{}, err
	}
	options := w.Settings(root)
	w.Options = &options
	b := Backup{ID: id, World: w, At: time.Now().UTC()}
	data, err := json.Marshal(b)
	if err != nil {
		return Backup{}, err
	}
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
	if err = writeText(temp, backupRecord, string(data)); err != nil {
		return Backup{}, err
	}
	if err = os.Rename(temp, filepath.Join(parent, "backup-"+id)); err != nil {
		return Backup{}, err
	}
	return b, nil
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
	w := b.World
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
	if err = copySave(filepath.Join(source, "world"), filepath.Join(temp, "world")); err != nil {
		return World{}, err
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
