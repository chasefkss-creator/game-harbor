package social

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"time"

	"gameharbor/windows/internal/customsync"
)

var (
	profileGone   = errors.New("That Prism profile is unavailable or no longer matches this server. Choose another profile and check again.")
	reviewExpired = errors.New("The mods changed or this review expired. Check the mods again.")
)

// hostSyncOp actions stay on this PC. The community only sees a normal poll.
func hostSyncOp(op string) bool {
	return op == "prepareSync" || op == "cancelSync" || op == "syncProfiles" || op == "selectSync"
}

// syncProfiles reuses the normal Prism list and keeps exact matches only.
func syncProfiles(r Room) ([]Installation, error) {
	list, err := compareRun(func() (ModComparison, error) { return ComparePrism("") })
	if err != nil {
		return nil, err
	}
	return slices.DeleteFunc(list.Profiles, func(p Installation) bool {
		return p.Version != r.Version || p.Loader != r.Loader || p.LoaderVersion != r.LoaderVersion
	}), nil
}

// syncProfileMods turns a listed opaque ID into its local mods folder. The page
// can never supply a path, and Scan rejects links on the way to the folder.
func syncProfileMods(id string, r Room) (dir, label string, err error) {
	profiles, err := syncProfiles(r)
	if err != nil {
		return "", "", err
	}
	i := slices.IndexFunc(profiles, func(p Installation) bool { return id != "" && p.ID == id })
	if i < 0 {
		return "", "", profileGone
	}
	stores := []string{managedPrismHome()}
	if runtime.GOOS == "linux" {
		if home, e := os.UserHomeDir(); e == nil {
			stores = append(stores, filepath.Join(home, ".var/app/org.prismlauncher.PrismLauncher/data/PrismLauncher"))
		}
	}
	for _, base := range stores {
		for _, store := range PrismLibraries(base) {
			if !directStore(store) {
				continue
			}
			entries, _ := os.ReadDir(store)
			for _, entry := range entries {
				instance := filepath.Join(store, entry.Name())
				key := sha256.Sum256([]byte(instance))
				if fmt.Sprintf("prism-%x", key[:16]) == id {
					dir, err = instanceMods(instance)
					return dir, profiles[i].Pack, err
				}
			}
		}
	}
	return "", "", profileGone
}

func instanceMods(instance string) (string, error) {
	root, err := os.OpenRoot(instance)
	if err != nil {
		return "", profileGone
	}
	defer root.Close()
	base, err := gameFolder(root)
	if err != nil {
		return "", err
	}
	if base == nil {
		return "", errors.New("This Prism profile has no Minecraft folder yet. Launch it once, then check again.")
	}
	base.Close()
	name := "minecraft"
	if _, err := root.Lstat(name); err != nil {
		name = ".minecraft"
	}
	return filepath.Join(instance, name, "mods"), nil
}

func scanWithProfile(ctx context.Context, r Room, id, key string) scanResult {
	dir, label, err := syncProfileMods(id, r)
	if err != nil {
		return scanResult{err: err}
	}
	var review *customsync.ProfileReview
	if key == "" {
		review, err = customsync.PrepareProfileFor(ctx, packHTTP(ctx), r.modsDir, dir, r.Version, r.Loader, r.LoaderVersion)
	} else {
		// Keep packHTTP restricted to Modrinth. Only this explicit provider
		// check may contact the CurseForge API.
		client := &http.Client{Timeout: 45 * time.Second}
		review, err = customsync.PrepareManualProfileFor(ctx, client, r.modsDir, dir, r.Version, r.Loader, r.LoaderVersion, key)
	}
	return scanResult{err: err, review: review, profileDir: dir, label: label}
}

func restoreProfile(ctx context.Context, r Room, rec scanReceipt) (*customsync.ProfileStamp, error) {
	if len(rec.Added) == 0 {
		return nil, nil
	}
	dir, _, err := syncProfileMods(rec.Profile, r)
	if err != nil {
		return nil, err
	}
	return customsync.RestoreProfileFor(ctx, dir, r.Version, r.Loader, r.LoaderVersion, rec.Manifest, rec.Added)
}

// A shared invitation is closed from the invitation itself, never by a cancel.
func (j *hostScan) cancelable() bool {
	return j != nil && !j.shared && (j.status.State == "checking" || j.status.State == "review" || j.review != nil)
}

func (j *hostScan) staleNote() string {
	switch j.status.State {
	case "additions":
		if !j.review.Current() {
			return "The server or Prism profile mods changed. Check them again."
		}
	case "review":
		if !j.stamp.Current() {
			return "The server mods changed. Check them again and send a fresh invitation."
		}
		if !j.client.Current() {
			return "A mod you added from your Prism profile changed. Check the mods again and send a fresh invitation."
		}
	}
	return ""
}

// selectAdditions is the explicit review step. It only creates the approval
// needed for an invitation. It sends nothing.
func (c *Client) selectAdditions(rooms []Room, q Request) error {
	j := c.syncHost
	if c.Companion || j == nil || j.status.State != "additions" || q.SyncApproval == "" || j.status.Approval != q.SyncApproval {
		return reviewExpired
	}
	i := slices.IndexFunc(rooms, j.matches)
	if i < 0 {
		return reviewExpired
	}
	r := rooms[i]
	// The profile's own Minecraft or loader version may have changed too.
	if dir, _, err := syncProfileMods(j.profile, r); err != nil {
		return err
	} else if dir != j.profileDir {
		return profileGone
	}
	pack, client, err := j.review.SelectWithConfigs(q.SyncAdditions, q.SyncConfigs)
	if err != nil {
		return err
	}
	digest, err := customsync.DigestFor(r.Version, r.Loader, r.LoaderVersion, pack.Manifest)
	if err != nil {
		return err
	}
	j.manifest, j.digest, j.stamp, j.client = pack.Manifest, digest, pack.Snapshot, client
	j.status = SyncStatus{State: "review", Session: r.Session, Profile: j.status.Profile, Required: pack.Required, Optional: pack.Optional, ServerOnly: pack.ServerOnly, Added: len(client.Added()), Configs: customsync.ManifestConfigs(pack.Manifest), Manual: manualIssues(pack.Manual), Editable: true, Approval: secret()}
	return nil
}
