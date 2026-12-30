package social

import (
	"context"
	"errors"
	"time"

	"gameharbor/windows/internal/launcher"
)

// A private, session-only launch preference. It grants no community privilege.
// Under Client.mu, only the browser sign-in worker writes to replies.
type playerChoice struct {
	owner    string
	player   launcher.LinkProfile
	pending  launcher.LinkProfile
	approval string
	until    time.Time
	cancel   context.CancelFunc
	replies  chan playerReply
	note     string
}
type playerReply struct {
	ready   time.Time
	profile launcher.LinkProfile
	err     error
}
type PlayerReview struct {
	Name, Candidate, Approval, Note string
	Checking                        bool
}

func (p *playerChoice) active() bool {
	return p.player.UUID != "" || p.replies != nil || p.approval != ""
}

func (p *playerChoice) discard() {
	if p.cancel != nil {
		p.cancel()
	}
	*p = playerChoice{}
}
func (p *playerChoice) review(owner string, now time.Time) *PlayerReview {
	if owner != p.owner {
		p.discard()
	}
	if owner == "" {
		return nil
	}
	select {
	case reply := <-p.replies:
		p.cancel()
		p.cancel = nil
		p.replies = nil
		if errors.Is(reply.err, context.DeadlineExceeded) {
			p.note = "Microsoft sign-in timed out. Try again."
		} else if reply.err != nil {
			p.note = reply.err.Error()
		} else {
			p.pending = reply.profile
			p.approval = secret()
			p.until = reply.ready.Add(90 * time.Second)
			p.note = "Confirm this player within 90 seconds."
		}
	default:
	}
	if p.approval != "" && !now.Before(p.until) {
		p.discard()
		p.note = "The confirmation expired. Sign in again."
		p.owner = owner
	}
	return &PlayerReview{Name: p.player.Name, Candidate: p.pending.Name, Approval: p.approval, Note: p.note, Checking: p.replies != nil}
}
func (c *Client) choosePlayer(q Request, s *Screen, signIn func(context.Context) (launcher.LinkProfile, error)) error {
	p := &c.choice
	// Drop another account's choice and cancel its sign-in before any refusal.
	// Handle skips its own review when this returns an error.
	p.review(s.owner, time.Now())
	if s.owner == "" || s.Me.Name == "" || c.Companion {
		return denied
	}
	if c.direct != nil && c.direct.snapshot().State != "done" {
		return errors.New("Finish the current Minecraft launch first.")
	}
	switch q.Op {
	case "reviewPlayer":
		if p.replies != nil || p.approval != "" || p.player.UUID != "" {
			return denied
		}
		ctx, cancel := context.WithTimeout(context.Background(), 6*time.Minute)
		ch := make(chan playerReply, 1)
		*p = playerChoice{owner: s.owner, cancel: cancel, replies: ch, note: "Sign in to Microsoft in your browser."}
		go func() {
			defer cancel()
			profile, err := signIn(ctx)
			ch <- playerReply{ready: time.Now(), profile: profile, err: err}
		}()
	case "confirmPlayer":
		if q.Key == "" || p.approval != q.Key || p.pending.UUID == "" || p.pending.Name == "" || !time.Now().Before(p.until) {
			return denied
		}
		*p = playerChoice{owner: s.owner, player: p.pending}
	default:
		return denied
	}
	return nil
}
