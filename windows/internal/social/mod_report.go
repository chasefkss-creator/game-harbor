package social

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"time"

	"gameharbor.local/pack-helper/packcheck"
	"gameharbor/windows/internal/customsync"
)

// ModIssue is local to the host. Names and provider pages must never enter a
// community request, invitation or guest manifest.
type ModIssue struct{ Name, Reason, Page string }
type modReport struct {
	manual       bool // every manual file is an exact CurseForge release
	needsProfile bool
	note         string
	issues       []ModIssue
}

func (r *modReport) Error() string { return r.note }

func summarizeMods(report customsync.Report) *modReport {
	r := &modReport{note: "These server files need attention before automatic setup."}
	eligible, hasManual := true, false
	for _, o := range report.Outcomes {
		if o.State == customsync.StateVerified || o.State == customsync.StateServerOnly {
			continue
		}
		switch {
		case o.State == customsync.StateManual && o.Source == "curseforge":
			hasManual = true
		case o.MissingDependency:
			r.needsProfile = true
		default:
			eligible = false
		}
		r.issues = append(r.issues, ModIssue{o.File.Name, o.Reason, o.Page})
	}
	if len(r.issues) == 0 {
		r.note = "No individual file needs attention. Check the pack dependencies and run the full check again."
	}
	r.manual = eligible && hasManual && !report.Incomplete
	if r.manual && r.needsProfile {
		r.note = "Choose a working client profile to include the missing dependencies. Each player will download the CurseForge mods by hand."
	} else if r.manual {
		r.note = "These mods can’t be downloaded for your friends. You can share the pack and ask each player to download them from the project pages."
	}
	if report.Incomplete {
		r.note = "The CurseForge check was incomplete. Retry before relying on these results."
	}
	return r
}

func (c *Client) syncCurseKey() (string, error) {
	if c.CurseKey != nil {
		if key := c.CurseKey(); customsync.ValidCurseKey(key) {
			return key, nil
		}
	}
	return "", errors.New("Save an approved CurseForge API key under Mod sources first.")
}

// prepareManual follows a check that found only exact CurseForge releases. It
// repeats every check, and its result still needs the host's approval to share.
// With a listed Prism profile, the host first picks additions and settings.
func (c *Client) prepareManual(rooms []Room, session, profile string, supported bool) error {
	j := c.syncHost
	if c.Companion || j == nil || j.shared || j.status.State != "failed" || !j.status.CanManual || j.status.ManualNeedsProfile && profile == "" || j.room.Session != session {
		return denied
	}
	if !supported {
		return errors.New("Update the community service to send packs with manual downloads.")
	}
	key, err := c.syncCurseKey()
	if err != nil {
		return err
	}
	for _, r := range rooms {
		if !j.matches(r) || r.Address == "" || !customRoom(r) {
			continue
		}
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
		c.clearScan()
		j = &hostScan{room: r, profile: profile, status: SyncStatus{Session: session, State: "checking"}, cancel: cancel, done: make(chan scanResult, 1)}
		c.syncHost = j
		go func() {
			defer cancel()
			if profile != "" {
				j.done <- scanWithProfile(ctx, r, profile, key)
				return
			}
			client := &http.Client{Timeout: 45 * time.Second}
			p, err := customsync.PrepareManualFor(ctx, client, r.modsDir, r.Version, r.Loader, r.LoaderVersion, key)
			j.done <- scanResult{pack: p, err: err}
		}()
		return nil
	}
	return denied
}

// manualIssues lists hand downloads on the host's own screen.
func manualIssues(files []packcheck.ManualFile) []ModIssue {
	var out []ModIssue
	for _, m := range files {
		out = append(out, ModIssue{Name: strings.TrimPrefix(m.Entry.Path, "mods/"), Page: m.Page})
	}
	return out
}

// requireManualOnly withdraws an approval that an older service would reject.
// It runs before the approval is shown. A shared pack was already accepted.
func (j *hostScan) requireManualOnly(v View) {
	if v.Me.Name == "" || v.SyncManualOnly || j.shared || !customsync.ManualOnly(j.manifest) {
		return
	}
	j.status = SyncStatus{Session: j.room.Session, State: "failed", Note: "Update the community service to share a pack where every mod is a manual download."}
	j.manifest, j.digest, j.review = "", "", nil
}

// Diagnostics never count as an approved pack. They run only on a failed
// scan, using the local supervisor's directory and the user's provider choice.
func (c *Client) inspectFailed(rooms []Room, session string, withCurse bool) error {
	j := c.syncHost
	if c.Companion || j == nil || j.shared || j.status.State != "failed" || j.room.Session != session {
		return denied
	}
	for _, r := range rooms {
		if !j.matches(r) || r.Address == "" {
			continue
		}
		var key string
		if withCurse {
			var err error
			if key, err = c.syncCurseKey(); err != nil {
				return err
			}
		}
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
		c.clearScan()
		j = &hostScan{room: r, status: SyncStatus{Session: session, State: "checking"}, cancel: cancel, done: make(chan scanResult, 1)}
		c.syncHost = j
		go func() {
			defer cancel()
			report, err := customsync.Inspect(ctx, &http.Client{Timeout: 45 * time.Second}, r.modsDir, r.Version, r.Loader, key)
			if err == nil {
				err = summarizeMods(report)
			}
			j.done <- scanResult{err: err}
		}()
		return nil
	}
	return denied
}
