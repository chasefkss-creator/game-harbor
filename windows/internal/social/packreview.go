package social

import (
	"context"
	"crypto/rand"
	"io"
	"os"
	"path"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"gameharbor.local/pack-helper/packcheck"
)

// These summaries are only for the local invitation card. Neither a previous
// review nor a count of saved files grants permission to reuse anything.
type packCheck struct {
	Matches     bool
	Differences int
	Details     []string
}

func (r *packCheck) difference(kind, name string) error {
	if r == nil {
		return invalidPack // Ordinary installs stop at the first discrepancy.
	}
	r.Differences++
	if len(r.Details) < 12 {
		file := path.Base(name)
		if !valid(file, 220) {
			file = "Unrecognized file"
		}
		r.Details = append(r.Details, kind+" · "+file)
	}
	return nil
}

func checkPrismPack(ctx context.Context, instances, id string, plan packPlan) *packCheck {
	report := &packCheck{}
	if !filepath.IsAbs(instances) || !filepath.IsLocal(id) || path.Base(id) != id || strings.Contains(id, "\\") || id == "." {
		return report
	}
	root, err := os.OpenRoot(instances)
	if err != nil {
		return report
	}
	defer root.Close()
	if st, err := root.Lstat(id); err != nil || !st.IsDir() {
		return report
	}
	dir, err := root.OpenRoot(id)
	if err != nil {
		return report
	}
	defer dir.Close()
	report.Matches = inspectPack(ctx, dir, plan, false, report) && ctx.Err() == nil
	return report
}

// A review must never create, prune or update the retry cache. Read only
// complete payloads, using the same published hashes as the staging pass.
func savedPackFiles(ctx context.Context, home, instances string, plan packPlan) int {
	cache := filepath.Join(home, retryDirectory)
	if !directStore(cache) || !filepath.IsAbs(instances) {
		return 0
	}
	if rel, err := filepath.Rel(instances, cache); err == nil && filepath.IsLocal(rel) {
		return 0
	}
	dir, err := os.OpenRoot(cache)
	if err != nil {
		return 0
	}
	defer dir.Close()
	if st, err := dir.Stat("."); err != nil || runtime.GOOS != "windows" && st.Mode().Perm()&0077 != 0 {
		return 0
	}
	saved := 0
	for _, f := range plan {
		if ctx.Err() != nil {
			break
		}
		if f.remote != nil {
			if key := retryBlob(f.remote); key != "" && copyPackLocal(ctx, dir, key, f.remote, io.Discard) {
				saved++
			}
		}
	}
	return saved
}

func reviewLocalPack(ctx context.Context, home, instances, game string, info *packcheck.ReviewInfo, status *PackProgress) error {
	plan, err := planClientPack(game, info)
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(ctx, 90*time.Second)
	defer cancel()
	status.Previous = previousProfile(instances, info.Digest)
	if status.Previous != "" {
		status.Check = checkPrismPack(ctx, instances, status.Previous, plan)
	}
	if status.Check == nil || !status.Check.Matches {
		status.Saved = savedPackFiles(ctx, home, instances, plan)
	}
	status.Approval = rand.Text()
	return nil
}

// Manual Prism selection can happen long after review. Recheck asynchronously
// so hashing never blocks invitation revocation, cancellation or client polls.
// Only a fresh poll may launch the verified profile, just as after an install.
func (p *localPack) checkSelection(instances, id, player string, s *Screen) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.info == nil || p.info.Digest != p.status.receipt || (p.status.State != "review" && p.status.State != "installed") {
		return denied
	}
	p.cancel()
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	p.cancel, p.done = cancel, done
	p.status.State, p.status.Profile, p.status.Done = "checking", "", 0
	p.status.Approval = ""
	status := p.status
	s.PackJob = &status
	go func() {
		defer close(done)
		defer cancel()
		plan, err := planClientPack(p.invite.Room.Version, p.info)
		var report *packCheck
		if err == nil {
			report = checkPrismPack(ctx, instances, id, plan)
		}
		p.mu.Lock()
		defer p.mu.Unlock()
		if ctx.Err() != nil {
			return
		}
		if err != nil {
			p.status.State, p.status.Note = "failed", err.Error()
			return
		}
		p.status.Previous, p.status.Check = id, report
		if !report.Matches {
			p.status.State, p.status.Approval = "review", rand.Text()
			p.status.Note = "This profile could not be verified. Nothing was launched. " + p.info.Omissions
			return
		}
		p.player, p.status.Profile, p.status.State = player, id, "ready"
		p.finished = time.Now()
	}()
	return nil
}
