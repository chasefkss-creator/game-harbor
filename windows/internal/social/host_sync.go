package social

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"gameharbor.local/pack-helper/packcheck"
	"gameharbor/windows/internal/customsync"
)

func customRoom(r Room) bool {
	return r.Game == "Minecraft" && r.Session != "" && !strings.HasPrefix(r.Session, "GP1.") && !strings.HasPrefix(r.Session, "GT1.") && r.Pack != "Vanilla" && packcheck.CustomLoader(r.Version, r.Loader, r.LoaderVersion)
}

// An older service rejects other loaders only after the host has reviewed the
// pack. Check before scanning, and never send hashes for an unusable invitation.
func (v View) syncs(rooms []Room, session string) bool {
	for _, r := range rooms {
		if r.Session != session {
			continue
		}
		if r.Loader != "fabric" && !slices.Contains(v.SyncLoaders, r.Loader) {
			return false
		}
		// Services predating version 2 accept Fabric from 1.20.5 and
		// only the NeoForge 21.1 line. The loader list alone is ambiguous.
		if v.SyncPolicyVersion < 2 && (r.Loader == "fabric" && slices.Contains([]string{"1.20.1", "1.20.2", "1.20.3", "1.20.4"}, r.Version) ||
			r.Loader == "neoforge" && r.Version != "1.21.1") {
			return false
		}
	}
	return v.SupportsSync
}

// SetCustomMods binds a local directory, never a path from the invitation.
func (r *Room) SetCustomMods(dir string) {
	if customRoom(*r) && filepath.IsAbs(dir) {
		r.modsDir = dir
		r.CustomSync = true
	}
}

type SyncStatus struct {
	Configs                        []customsync.ClientConfig `json:",omitempty"`
	Editable                       bool                      `json:",omitempty"`
	Issues                         []ModIssue                `json:",omitempty"`
	CurseAvailable                 bool                      `json:",omitempty"`
	Restoring                      bool                      `json:",omitempty"`
	Session, State, Approval, Note string
	Required, Optional, ServerOnly int
	// Local host screen only. Added counts reviewed mods from the profile.
	Profile   string                  `json:",omitempty"`
	Additions []customsync.ProfileMod `json:",omitempty"`
	Added     int                     `json:",omitempty"`
	// CanManual offers a pack with manual downloads. Manual lists them for the
	// host's approval and is restored with the local receipt.
	ManualNeedsProfile bool       `json:",omitempty"`
	CanManual          bool       `json:",omitempty"`
	Manual             []ModIssue `json:",omitempty"`
}
type hostScan struct {
	profile, profileDir string // chosen Prism profile, never sent
	review              *customsync.ProfileReview
	client              *customsync.ProfileStamp
	shared              bool
	room                Room
	status              SyncStatus
	cancel              context.CancelFunc
	done                chan scanResult
	manifest, digest    string
	stamp               *customsync.Snapshot
}
type scanResult struct {
	pack customsync.Export
	err  error

	review            *customsync.ProfileReview
	client            *customsync.ProfileStamp
	profileDir, label string
}

func (j *hostScan) matches(r Room) bool {
	return r.CustomSync && j.room.modsDir == r.modsDir && j.room.Session == r.Session && j.room.Version == r.Version && j.room.Loader == r.Loader && j.room.LoaderVersion == r.LoaderVersion
}
func (c *Client) clearScan() {
	if j := c.syncHost; j != nil {
		j.cancel()
		c.syncHost = nil
	}
}

// An empty profile keeps the original server-only check.
func (c *Client) beginScan(rooms []Room, session, profile string, withCurse bool) error {
	if c.Companion || withCurse && profile == "" {
		return denied
	}
	for _, r := range rooms {
		if !r.CustomSync || r.modsDir == "" || !customRoom(r) || r.Session != session || r.Address == "" {
			continue
		}
		if j := c.syncHost; j != nil && (j.shared || j.status.State != "failed") {
			return errors.New("Already checking or sharing this pack.")
		}
		var key string
		if withCurse {
			var err error
			if key, err = c.syncCurseKey(); err != nil {
				return err
			}
		}
		c.clearScan()
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
		j := &hostScan{room: r, profile: profile, status: SyncStatus{Session: session, State: "checking"}, cancel: cancel, done: make(chan scanResult, 1)}
		c.syncHost = j
		go func() {
			defer cancel()
			if profile != "" {
				j.done <- scanWithProfile(ctx, r, profile, key)
				return
			}
			p, e := customsync.PrepareFor(ctx, packHTTP(ctx), r.modsDir, r.Version, r.Loader, r.LoaderVersion)
			j.done <- scanResult{pack: p, err: e}
		}()
		return nil
	}
	return errors.New("Start a supported custom server before checking mods.")
}

func (c *Client) checkScan(rooms []Room) {
	j := c.syncHost
	for _, r := range rooms {
		if !j.matches(r) {
			continue
		}
		if j.status.State == "checking" {
			select {
			case result := <-j.done:
				p := result.pack
				if result.err != nil {
					j.status.State = "failed"
					j.status.Note = result.err.Error()
					if report, ok := result.err.(*modReport); ok {
						j.status.Issues, j.status.CanManual = report.issues, report.manual
						j.status.ManualNeedsProfile = report.manual && report.needsProfile
					}
					return
				}
				if result.review != nil {
					j.review, j.profileDir = result.review, result.profileDir
					j.status = SyncStatus{State: "additions", Session: r.Session, Profile: result.label, Additions: result.review.Mods(), Configs: result.review.Configs(), Approval: secret()}
					break
				}
				digest, err := customsync.DigestFor(r.Version, r.Loader, r.LoaderVersion, p.Manifest)
				if err != nil {
					c.clearScan()
					return
				}
				j.manifest, j.digest, j.stamp, j.client = p.Manifest, digest, p.Snapshot, result.client
				j.status = SyncStatus{State: "review", Session: r.Session, Required: p.Required, Optional: p.Optional, ServerOnly: p.ServerOnly, Added: len(result.client.Added()), Configs: customsync.ManifestConfigs(p.Manifest), Approval: secret()}
				j.status.Manual = manualIssues(p.Manual)
			default:
				return
			}
		}
		if note := j.staleNote(); note != "" {
			j.status = SyncStatus{Session: r.Session, State: "failed", Note: note}
			j.manifest, j.digest = "", ""
		}
		return
	}
	c.clearScan()
}

// Keep a short-lived local receipt to resume existing invitations after a
// companion restart. No token, path, approval or server-only file list is saved.
type scanReceipt struct {
	Binding, Inventory, Manifest   string
	Required, Optional, ServerOnly int
	Until                          int64
	// The opaque local profile ID and its additions' places in Manifest.
	Profile string `json:",omitempty"`
	Added   []int  `json:",omitempty"`
}

func scanBinding(l login, r Room) string {
	parts := []string{l.Pin, l.Token, r.Session, r.Version, r.LoaderVersion, r.modsDir}
	if r.Loader != "fabric" { // earlier Fabric receipts have no family
		parts = append(parts, r.Loader)
	}
	return hash(strings.Join(parts, "\x00"))
}
func (c *Client) saveScan(j *hostScan, l login) error {
	receipt := scanReceipt{Binding: scanBinding(l, j.room), Inventory: j.stamp.Inventory(), Manifest: j.manifest, Required: j.status.Required, Optional: j.status.Optional, ServerOnly: j.status.ServerOnly, Until: time.Now().Unix() + 86400}
	if added := j.client.Added(); len(added) > 0 {
		receipt.Profile, receipt.Added = j.profile, added
	}
	if save(filepath.Join(c.Home, "custom-invite.json"), receipt) != nil {
		return errors.New("Could not save the local mod check. Check the free space and try again.")
	}
	return nil
}
func (c *Client) restoreScan(rooms []Room, l login) {
	for _, r := range rooms {
		if !r.CustomSync || r.modsDir == "" || !customRoom(r) {
			continue
		}
		name := filepath.Join(c.Home, "custom-invite.json")
		st, e := os.Lstat(name)
		if e != nil || !st.Mode().IsRegular() || st.Size() > customsync.MaxManifest+4096 {
			return
		}
		raw, e := os.ReadFile(name)
		var rec scanReceipt
		if e != nil || json.Unmarshal(raw, &rec) != nil || rec.Binding != scanBinding(l, r) || time.Now().Unix() >= rec.Until {
			continue
		}
		manual, e := customsync.RestoreManual(r.Version, r.Loader, r.LoaderVersion, rec.Manifest)
		if e != nil {
			return
		}
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
		j := &hostScan{room: r, shared: true, profile: rec.Profile, status: SyncStatus{Restoring: true, Session: r.Session, State: "checking"}, cancel: cancel, done: make(chan scanResult, 1)}
		c.syncHost = j
		go func() {
			defer cancel()
			stamp, err := customsync.Restore(ctx, r.modsDir, rec.Inventory)
			var client *customsync.ProfileStamp
			if err == nil {
				client, err = restoreProfile(ctx, r, rec)
			}
			j.done <- scanResult{pack: customsync.Export{Manifest: rec.Manifest, Manual: manual, Snapshot: stamp, Required: rec.Required, Optional: rec.Optional, ServerOnly: rec.ServerOnly}, client: client, err: err}
		}()
		return
	}
}

// Only an authenticated view can settle an invite whose reply was lost.
// A live guest share holds its own lock independent of the friend receipt.
func (c *Client) reconcileSync(v View) {
	j := c.syncHost
	if j == nil || !j.shared || v.Me.Name == "" {
		return
	}
	for _, i := range v.Invites {
		if i.Source != "" && i.Room.Session == j.room.Session && i.CustomDigest != "" &&
			(j.status.State == "checking" || i.CustomDigest == j.digest) {
			return
		}
	}
	j.shared = false
	if c.Home != "" {
		_ = os.Remove(filepath.Join(c.Home, "custom-invite.json"))
	}
}

func (c *Client) guestUsesScan() bool {
	return c.sharing != nil && c.sharing.pack != "" && c.syncHost != nil && c.sharing.pack == c.syncHost.digest
}
