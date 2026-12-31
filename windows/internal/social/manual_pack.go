package social

import (
	"context"
	"crypto/rand"
	"errors"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"time"

	"gameharbor.local/pack-helper/packcheck"
	"gameharbor/windows/internal/customsync"
)

// Some authors only allow downloads from their project page. Game Harbor shows
// that page, then checks the file a person saved. It never requests the file.
const manualDirectory = "manual-mods-v1"

var (
	manualMissing = errors.New("A manual download is missing or changed. Review the pack and choose the file again.")
	manualNoMatch = errors.New("No file matches the approved size and SHA-512. Download the exact file from the project page, then try again.")
	manualConsent = errors.New("Confirm that you downloaded the manual files from their project pages and trust them.")
	manualStorage = errors.New("Could not save the verified file. Check your free disk space and try again.")
)

// ManualStatus is for this device's page only.
type ManualStatus struct {
	ID        string // SHA-512 of the approved bytes
	Page      string
	Size      int64
	Ready     bool
	Publisher bool // confirmed with CurseForge using this device's key
}

// openManualStore refuses links, so a verified copy always stays under home.
func openManualStore(home string, create bool) *os.Root {
	dir := filepath.Join(home, manualDirectory)
	if !directStore(home) {
		return nil
	}
	if create {
		if err := os.Mkdir(dir, 0700); err != nil && !os.IsExist(err) {
			return nil
		}
	}
	st, err := os.Lstat(dir)
	if err != nil || !st.IsDir() || runtime.GOOS != "windows" && st.Mode().Perm()&0077 != 0 {
		return nil
	}
	root, err := os.OpenRoot(dir)
	if err != nil {
		return nil
	}
	if opened, err := root.Stat("."); err != nil || !os.SameFile(st, opened) {
		root.Close()
		return nil
	}
	return root
}

// manualReady hashes every stored copy again. A name alone proves nothing.
func manualReady(ctx context.Context, home, instances string, info *packcheck.ReviewInfo) []ManualStatus {
	var out []ManualStatus
	store := openManualStore(home, false)
	if store != nil {
		defer store.Close()
	}
	var profiles *os.Root
	if filepath.IsAbs(instances) {
		if root, err := os.OpenRoot(instances); err == nil {
			profiles = root
			defer root.Close()
		}
	}
	prior := priorSources(readPriorInstalls(home))
	for i := range info.Manual {
		m := &info.Manual[i]
		e := &m.Entry
		s := ManualStatus{ID: e.Hashes.SHA512, Page: m.Page, Size: e.Size}
		s.Ready = store != nil && copyPackLocal(ctx, store, retryBlob(e), e, io.Discard) ||
			profiles != nil && slices.ContainsFunc(prior[e.Hashes.SHA512], func(name string) bool { return copyPackLocal(ctx, profiles, name, e, io.Discard) })
		out = append(out, s)
	}
	return out
}

// saveManual copies one chosen file while checking its size and both hashes.
func saveManual(ctx context.Context, store *os.Root, source string, e *packcheck.Entry) error {
	st, err := os.Lstat(source)
	if err != nil || !st.Mode().IsRegular() || st.Size() != e.Size {
		return manualNoMatch
	}
	src, err := os.Open(source)
	if err != nil {
		return manualNoMatch
	}
	defer src.Close()
	if opened, err := src.Stat(); err != nil || !os.SameFile(st, opened) {
		return manualNoMatch
	}
	temp := rand.Text() + ".part"
	dst, err := store.OpenFile(temp, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err != nil {
		return manualStorage
	}
	defer store.Remove(temp)
	err = verifyPackStream(ctx, e, src, dst)
	if closed := dst.Close(); err == nil && closed != nil {
		return manualStorage
	}
	if err != nil {
		var disk *os.PathError
		if ctx.Err() != nil {
			return ctx.Err()
		} else if errors.As(err, &disk) {
			return manualStorage
		}
		return manualNoMatch
	}
	if store.Rename(temp, retryBlob(e)) != nil {
		return manualStorage
	}
	return nil
}

// pruneManual expires abandoned copies without invalidating another active job.
// Verification jobs last at most five minutes, so recent .part files stay put.
func pruneManual(store *os.Root, keep []packcheck.ManualFile) {
	dir, err := store.Open(".")
	if err != nil {
		return
	}
	names, _ := dir.Readdirnames(2000)
	dir.Close()
	for _, name := range names {
		if slices.ContainsFunc(keep, func(m packcheck.ManualFile) bool { return retryBlob(&m.Entry) == name }) {
			continue
		}
		if !(strings.HasSuffix(name, ".blob") || strings.HasSuffix(name, ".part")) {
			continue
		}
		st, err := store.Lstat(name)
		if err == nil && st.Mode().IsRegular() && time.Since(st.ModTime()) > 24*time.Hour {
			removeRetryFile(store, name)
		}
	}
}

func downloadsFolder() string {
	home, err := os.UserHomeDir()
	if err != nil {
		return ""
	}
	if runtime.GOOS != "windows" {
		if raw, err := os.ReadFile(filepath.Join(home, ".config", "user-dirs.dirs")); err == nil {
			dir := strings.Replace(prismField(raw, "XDG_DOWNLOAD_DIR"), "$HOME", home, 1)
			if filepath.IsAbs(dir) {
				return dir
			}
		}
	}
	return filepath.Join(home, "Downloads")
}

// findManual looks only at the folder's own files with the exact size.
func findManual(ctx context.Context, store *os.Root, folder string, e *packcheck.Entry) error {
	if !filepath.IsAbs(folder) {
		return errors.New("Could not find your Downloads folder. Enter the file’s full path instead.")
	}
	dir, err := os.Open(folder)
	if err != nil {
		return errors.New("Could not open your Downloads folder. Enter the file’s full path instead.")
	}
	entries, _ := dir.ReadDir(20000)
	dir.Close()
	for _, d := range entries {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if !d.Type().IsRegular() || !strings.HasSuffix(strings.ToLower(d.Name()), ".jar") {
			continue
		}
		if st, err := d.Info(); err != nil || st.Size() != e.Size {
			continue
		}
		if err := saveManual(ctx, store, filepath.Join(folder, d.Name()), e); err != manualNoMatch {
			return err
		}
	}
	return manualNoMatch
}

// beginSupply checks one file the person asked for. A path comes only from this
// device's page and is only read. Nothing installs until a separate approval.
func (p *localPack) beginSupply(q Request, home, folder, key string) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.status.State != "review" || p.info == nil || p.status.ManualKey == "" || q.Key != p.status.ManualKey {
		return denied
	}
	n := slices.IndexFunc(p.info.Manual, func(m packcheck.ManualFile) bool { return m.Entry.Hashes.SHA512 == q.Name })
	if n < 0 && !(q.UseCurse && q.Name == "") {
		return denied
	}
	chosen := strings.Trim(strings.TrimSpace(q.Text), `"`)
	if chosen != "" && (!filepath.IsAbs(chosen) || runtime.GOOS == "windows" && len(filepath.VolumeName(chosen)) != 2) {
		return errors.New("Enter the full path of a file on this PC.")
	}
	if q.UseCurse && key == "" {
		return errors.New("Save an approved CurseForge API key under Mod sources first.")
	}
	p.cancel()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
	done := make(chan struct{})
	p.cancel, p.done = cancel, done
	p.status.State, p.status.ManualKey, p.status.ManualNote = "checking", "", ""
	info, invite := p.info, p.invite
	go func() {
		defer close(done)
		defer cancel()
		var err error
		if q.UseCurse {
			err = customsync.VerifyManual(ctx, &http.Client{Timeout: 45 * time.Second}, key, invite.Room.Version, invite.Room.Loader, info.Manual)
		}
		if err == nil && n >= 0 {
			e := &info.Manual[n].Entry
			if store := openManualStore(home, true); store == nil {
				err = manualStorage
			} else {
				pruneManual(store, info.Manual)
				if chosen != "" {
					err = saveManual(ctx, store, chosen, e)
				} else {
					err = findManual(ctx, store, folder, e)
				}
				store.Close()
			}
		}
		p.mu.Lock()
		defer p.mu.Unlock()
		if errors.Is(ctx.Err(), context.Canceled) {
			return
		}
		// Screens keep the earlier slice, so always replace it.
		files := slices.Clone(p.status.Manual)
		for i := range files {
			files[i].Publisher = files[i].Publisher || q.UseCurse && err == nil
			files[i].Ready = files[i].Ready || i == n && err == nil
		}
		p.status.State, p.status.Manual = "review", files
		if err != nil {
			p.status.ManualNote = err.Error()
		}
		p.offerManual()
	}()
	return nil
}

// offerManual gives an install approval only once every file is present.
func (p *localPack) offerManual() {
	if len(p.status.Manual) == 0 {
		return
	}
	p.status.Approval, p.status.ManualKey = "", rand.Text()
	if !slices.ContainsFunc(p.status.Manual, func(m ManualStatus) bool { return !m.Ready }) {
		p.status.Approval = rand.Text()
	}
}

// stageManual never falls back to a download.
func stageManual(ctx context.Context, home string, stage, root *os.Root, candidates []string, name string, e *packcheck.Entry) (err error) {
	dst, err := stage.OpenFile(name, os.O_RDWR|os.O_CREATE|os.O_EXCL, 0600)
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, dst.Close()) }()
	try := func(from *os.Root, source string) (bool, error) {
		if copyPackLocal(ctx, from, source, e, dst) {
			return true, nil
		}
		if err := ctx.Err(); err != nil {
			return false, err
		}
		if err := dst.Truncate(0); err != nil {
			return false, err
		}
		_, err := dst.Seek(0, io.SeekStart)
		return false, err
	}
	for _, source := range candidates {
		if ok, err := try(root, source); ok || err != nil {
			return err
		}
	}
	if store := openManualStore(home, false); store != nil {
		defer store.Close()
		if ok, err := try(store, retryBlob(e)); ok || err != nil {
			return err
		}
	}
	return manualMissing
}

// Quilt rebuilds its transform cache on launch. Harbor cannot match that cache
// to published files, so it is removed before a profile is checked and reused.
var quiltCaches = []string{"minecraft/.cache/quilt_loader", "minecraft/.quilt"}

func quiltPlan(plan packPlan) bool {
	return strings.Contains(string(plan["mmc-pack.json"].data), `"org.quiltmc.quilt-loader"`)
}
