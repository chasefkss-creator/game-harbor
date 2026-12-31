package social

import (
	"context"
	"crypto/rand"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"gameharbor/windows/internal/launcher"
)

type DirectStatus struct {
	State, Note, Version, Host, Player, Approval string
	InviteID                                     string `json:",omitempty"`
}

type directJob struct {
	mu      sync.Mutex
	status  DirectStatus
	invite  Invite
	dest    string
	owner   string
	cancel  context.CancelFunc
	granted chan struct{}
}

func (j *directJob) snapshot() DirectStatus {
	j.mu.Lock()
	defer j.mu.Unlock()
	return j.status
}
func (j *directJob) confirm(ctx context.Context, name string) error {
	j.mu.Lock()
	if ctx.Err() != nil {
		j.mu.Unlock()
		return ctx.Err()
	}
	j.status.State, j.status.Player, j.status.Approval = "ready", name, rand.Text()
	j.status.Note = "Confirm your Minecraft player within 90 seconds."
	j.mu.Unlock()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-j.granted:
		return ctx.Err()
	}
}
func (j *directJob) approve(key string) error {
	j.mu.Lock()
	defer j.mu.Unlock()
	if j.status.State != "ready" || key == "" || key != j.status.Approval {
		return denied
	}
	j.status.State, j.status.Approval, j.status.Note = "starting", "", "Starting Minecraft…"
	close(j.granted)
	return nil
}
func (j *directJob) stop() {
	j.mu.Lock()
	defer j.mu.Unlock()
	if j.status.State == "ready" || j.status.State == "preparing" {
		j.cancel()
		j.status = DirectStatus{InviteID: j.invite.ID, State: "stopping", Note: "Cancelling…"}
	}
}

func (j *directJob) run(ctx context.Context, r launcher.PlayRequest) {
	defer j.cancel()
	r.Confirm = j.confirm
	r.Status = func(note string) {
		j.mu.Lock()
		defer j.mu.Unlock()
		if j.status.State == "starting" {
			j.status.State = "running"
		}
		j.status.Note = note
	}
	err := launcher.Play(ctx, r)
	j.mu.Lock()
	defer j.mu.Unlock()
	ran := j.status.State == "running"
	j.status = DirectStatus{State: "done", Note: "Minecraft closed."}
	switch {
	case !ran && errors.Is(ctx.Err(), context.Canceled):
		j.status.Note = "Launch cancelled."
	case errors.Is(err, context.DeadlineExceeded) || (!ran && ctx.Err() != nil):
		j.status.Note = "Launch timed out. Sign in again when ready."
	case err != nil:
		j.status.Note = err.Error()
	}
}

func (c *Client) directAction(q Request, s *Screen) error {
	if c.Companion || !launcher.Enabled() {
		return denied
	}
	j := c.direct
	switch q.Op {
	case "cancelDirect":
		if j != nil && q.ID == j.invite.ID {
			j.stop()
		}
		return nil
	case "confirmDirect":
		if j == nil {
			return denied
		}
		if j.owner != "" && j.owner != s.owner {
			j.stop()
			return denied
		}
		if j.invite.ID != "" {
			i, d, e := c.localGame(s, j.invite.ID)
			if e != nil || i != j.invite || d != j.dest {
				j.stop()
				return errors.New("The invitation changed. Check it again before playing.")
			}
		}
		return j.approve(q.Key)
	case "startDirect":
		if q.ID != "" && s.PackJob != nil && s.PackJob.ID == q.ID && (s.PackJob.State == "installing" || s.PackJob.State == "ready") {
			return errors.New("Finish the current Prism install first.")
		}
		if j != nil && j.snapshot().State != "done" {
			return errors.New("Finish the current Minecraft launch first.")
		}
	default:
		return denied
	}
	if c.choice.active() && c.choice.owner != s.owner {
		return denied
	}
	if c.choice.replies != nil || c.choice.approval != "" {
		return errors.New("Finish choosing your Minecraft player in Profile first.")
	}
	r := launcher.PlayRequest{Version: q.Name, ExpectedUUID: c.choice.player.UUID}
	j = &directJob{granted: make(chan struct{})}
	if c.choice.active() {
		j.owner = c.choice.owner
	}
	if q.ID != "" {
		i, d, e := c.localGame(s, q.ID)
		if e != nil {
			return e
		}
		if i.CustomDigest != "" {
			return errors.New("Use Prism for this custom pack.")
		}
		target, e := profileRequirement(i, s.PackJob)
		if e != nil {
			return e
		}
		j.invite, j.dest, j.owner = i, d, s.owner
		r.Version, r.Server = target.game, d
		switch {
		case target.loader == "vanilla" && i.Room.Pack == "Vanilla" && !strings.HasPrefix(i.Room.Session, "GT1.") && !strings.HasPrefix(i.Room.Session, "GP1."):
		case target.loader == "fabric" && target.digest != "" && c.pack != nil && c.pack.invite == i && s.PackJob.State == "review":
			p := c.pack
			p.mu.Lock()
			info := p.info
			p.mu.Unlock()
			if info == nil || info.Loader != "fabric" || info.LoaderVersion != target.version || info.Digest != target.digest || q.Key != target.digest {
				return denied
			}
			r.Fabric = target.version
			r.MemoryGB = q.MemoryGB
			home := c.Home
			r.Install = func(ctx context.Context) (string, error) {
				base, err := os.UserConfigDir()
				if err != nil || !filepath.IsAbs(base) {
					return "", invalidPack
				}
				dir := filepath.Join(base, "GameHarbor", "packs")
				if err = os.MkdirAll(dir, 0700); err != nil {
					return "", err
				}
				if st, err := os.Lstat(dir); err != nil || !st.IsDir() {
					return "", invalidPack
				}
				id, err := installPackWithRetry(ctx, packHTTP(ctx), dir, target.game, info, nil, home, true)
				if retryDiskFull(err) {
					return "", launcher.ErrPackSpace
				}
				if err != nil {
					return "", err
				}
				return filepath.Join(dir, id, "minecraft"), nil
			}
		default:
			return errors.New("Use Prism for this pack or loader.")
		}
	}
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Minute)
	j.cancel = cancel
	j.status = DirectStatus{InviteID: j.invite.ID, State: "preparing", Version: r.Version, Host: j.invite.From, Note: "Opening Microsoft sign-in…"}
	c.direct = j
	go j.run(ctx, r)
	return nil
}

// A restarted service temporarily blanks the LAN address until the host polls.
// Only preparation can wait for reconnection. Confirm always checks localGame.
func (j *directJob) reconnecting(s *Screen) bool {
	if j.invite.Room.Relay || j.invite.To != s.Me.Name {
		return false
	}
	suspended := j.invite
	suspended.Room.Address = ""
	for _, i := range s.Invites {
		if i == suspended {
			return true
		}
	}
	return false
}
