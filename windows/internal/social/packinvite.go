package social

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/netip"
	"regexp"
	"sync"
	"time"

	"gameharbor.local/pack-helper/packcheck"
)

// Session is an opaque identifier to existing community servers (64 characters).
// Retain a per-run nonce, the two public Modrinth IDs and 144 bits of the
// publisher's digest. Always verify the entire SHA-512 from Modrinth locally.
// Custom GH2 files, local paths, mod lists and credentials never travel here.
var sessionPin = regexp.MustCompile("^GP1[.][a-zA-Z0-9_-]{16}[.]([a-zA-Z0-9]{8})([a-zA-Z0-9]{8})[.]([a-zA-Z0-9_-]{24})$")

func PackSession(session, version, code string) string {
	project, release, digest := packcheck.InvitePin(code, version)
	if session == "" || digest == nil {
		return session
	}
	nonce := sha256.Sum256([]byte(session))
	enc := base64.RawURLEncoding.EncodeToString
	return "GP1." + enc(nonce[:12]) + "." + project + release + "." + enc(digest)
}

// PackProgress belongs only to this device. The service never receives
// profile paths, launcher settings, or the decision to install.
type PackProgress struct {
	Check                                                                   *packCheck `json:",omitempty"`
	Saved                                                                   int        `json:",omitempty"`
	DirectDigest                                                            string     `json:",omitempty"`
	Approval                                                                string     `json:",omitempty"`
	Paths                                                                   []string   `json:",omitempty"`
	receipt                                                                 string     // Local archive fingerprint. Never accepted from the caller.
	Previous                                                                string
	ManualURL                                                               string
	NeedPrism                                                               bool
	ID, State, Title, Version, Loader, LoaderVersion, Fabric, Note, Profile string
	Done, Total                                                             int
	Bytes                                                                   int64
}
type localPack struct {
	pair   *technicPair
	invite Invite
	player string // Set only by this device when approving Install & join.
	cancel context.CancelFunc
	mu     sync.Mutex
	status PackProgress
	info   *packcheck.ReviewInfo
	// Poll once more to revalidate this recipient and session before launching.
	finished time.Time
	done     chan struct{}
}

type packTransport struct {
	ctx  context.Context
	base http.RoundTripper
}

func (p packTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	// Preserve the shorter of the per-file and overall timeouts.
	if req.URL.Scheme != "https" || req.URL.User != nil || (req.URL.Host != "api.modrinth.com" && req.URL.Host != "cdn.modrinth.com") {
		return nil, denied
	}
	ctx, cancel := context.WithCancel(req.Context())
	stop := context.AfterFunc(p.ctx, cancel)
	// Several large files can share a slow home connection. Bound idle
	// reads instead of imposing the same short total deadline on every file.
	idle := time.AfterFunc(90*time.Second, cancel)
	cleanup := func() { idle.Stop(); stop(); cancel() }
	res, err := p.base.RoundTrip(req.Clone(ctx))
	if err != nil {
		cleanup()
		return nil, err
	}
	res.Body = &packBody{res.Body, cleanup, idle}
	return res, nil
}

type packBody struct {
	io.ReadCloser
	cleanup func()
	idle    *time.Timer
}

func (b *packBody) Read(dst []byte) (int, error) {
	n, err := b.ReadCloser.Read(dst)
	if n > 0 {
		b.idle.Reset(90 * time.Second)
	}
	return n, err
}
func (b *packBody) Close() error { defer b.cleanup(); return b.ReadCloser.Close() }
func packHTTP(ctx context.Context) *http.Client {
	return &http.Client{Transport: packTransport{ctx, http.DefaultTransport}, Timeout: 45 * time.Minute, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
}

func (c *Client) dropPack() {
	if c.pack != nil {
		c.pack.cancel()
		if c.pack.done != nil {
			select {
			case <-c.pack.done:
			case <-time.After(3 * time.Second):
			}
		}
		c.pack = nil
	}
}
func (c *Client) localGame(s *Screen, id string) (Invite, string, error) {
	for _, i := range s.Invites {
		if i.ID != id || !i.Accepted || i.To != s.Me.Name || i.Recipient == "" || i.Room.Game != "Minecraft" {
			continue
		}
		if i.Room.Relay {
			if b := c.streams[id]; b != nil && b.listener != nil {
				return i, b.listener.Addr().String(), nil
			}
			return Invite{}, "", errors.New("Accept the invitation on this computer first.")
		}
		addr, err := netip.ParseAddrPort(i.Room.Address)
		if err == nil && addr.Addr().Is4() && addr.Addr().IsPrivate() && addr.Port() != 0 {
			return i, addr.String(), nil
		}
		return Invite{}, "", errors.New("Ask for a Game Harbor relay invitation or use the server address manually.")
	}
	return Invite{}, "", errors.New("The invitation closed or was accepted on another device.")
}
func (p *localPack) review(ctx context.Context, pin []string, home string) {
	digest, _ := base64.RawURLEncoding.DecodeString(pin[3])
	info, e := packcheck.Review(packHTTP(ctx), pin[1], pin[2], p.invite.Room.Version, digest)
	var local PackProgress
	if e == nil {
		_, dir := prismLocation()
		e = reviewLocalPack(ctx, home, dir, p.invite.Room.Version, info, &local)
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	if ctx.Err() != nil {
		return
	}
	if e != nil {
		p.status.State = "failed"
		p.status.Note = e.Error()
		if errors.Is(e, packcheck.ManualImport) {
			p.status.State = "manual"
			p.status.ManualURL = "https://modrinth.com/modpack/" + pin[1] + "/version/" + pin[2]
		}
		return
	}
	p.info = info
	p.status.Title = info.Title
	p.status.Version = info.Version
	p.status.receipt = info.Digest
	p.status.Loader = info.Loader
	p.status.LoaderVersion = info.LoaderVersion
	p.status.Fabric = info.Fabric
	p.status.Note = info.Omissions
	optional := 0
	for _, f := range info.Files {
		if f.Env["client"] == "unsupported" {
			continue
		}
		if f.Env["client"] == "optional" {
			optional++
			continue
		}
		p.status.Total++
		p.status.Bytes += f.Size
	}
	if optional != 0 {
		p.status.Note += fmt.Sprintf(" Optional files skipped: %d.", optional)
	}
	if p.status.Total == 0 {
		p.status.State = "failed"
		p.status.Note = "This release has no required client files. Ask the host which client pack to use."
		return
	}
	p.status.Previous, p.status.Check = local.Previous, local.Check
	p.status.Saved, p.status.Approval = local.Saved, local.Approval
	p.status.State = "review"
}
func (p *localPack) install(ctx context.Context, dir, home string) {
	id, e := installClientPackWithRetry(ctx, packHTTP(ctx), dir, p.invite.Room.Version, p.info, func(done, total int) {
		p.mu.Lock()
		p.status.Done = done
		p.status.Total = total
		p.mu.Unlock()
	}, home)
	p.mu.Lock()
	defer p.mu.Unlock()
	if ctx.Err() != nil {
		return
	}
	if e != nil {
		p.status.State = "failed"
		p.status.Note = e.Error()
		if p.status.Done > 0 {
			p.status.Note += " Choose Try again to review the pack. Game Harbor rechecks saved downloads before reusing them."
		}
		return
	}
	p.status.Profile = id
	p.status.State = "ready"
	p.finished = time.Now()
}
func localPackOp(op string) bool {
	return op == "reviewPack" || op == "installPack" || op == "cancelPack"
}
func (c *Client) syncPack(request Request, s *Screen, asked time.Time) error {
	if p := c.pack; p != nil {
		i, _, err := c.localGame(s, p.invite.ID)
		if err != nil || i != p.invite {
			c.dropPack()
		}
	}
	if localPackOp(request.Op) {
		i, _, e := c.localGame(s, request.ID)
		if e != nil {
			return e
		}
		pin := sessionPin.FindStringSubmatch(i.Room.Session)
		paired := verifiedTechnic(i.Room)
		if pin == nil && (paired == "" || c.Technic == nil) {
			return errors.New("The host needs to select a published pack before inviting you.")
		}
		switch request.Op {
		case "cancelPack":
			if j := c.direct; j != nil && j.invite == i {
				j.stop()
			}
			if c.pack != nil && c.pack.invite == i {
				c.dropPack()
			}
			return nil
		case "reviewPack":
			if p := c.pack; p != nil {
				p.mu.Lock()
				active := p.status.State == "installing" || p.status.State == "checking" || p.status.State == "ready"
				p.mu.Unlock()
				if active {
					return errors.New("Another modpack is in progress. Wait for it or cancel it first.")
				}
			}
			c.dropPack()
			ctx, cancel := context.WithCancel(context.Background())
			c.pack = &localPack{invite: i, cancel: cancel, status: PackProgress{ID: i.ID, State: "checking"}}
			if paired != "" {
				c.pack.pair = newTechnicPair(paired, c.Technic)
				go c.pack.reviewTechnic(ctx)
			} else {
				go c.pack.review(ctx, pin, c.Home)
			}
		case "installPack":
			p := c.pack
			if p == nil || p.invite != i {
				return denied
			}
			player, err := prismPlayer(request.PrismPlayer)
			if err != nil {
				return err
			}
			exe, dir := prismLocation()
			if exe == "" {
				return errors.New("Install Prism Launcher and open it once to sign in, then try again.")
			}
			p.mu.Lock()
			if p.status.State != "review" || p.info == nil && p.pair == nil || p.status.Approval == "" || request.Key != p.status.Approval {
				p.mu.Unlock()
				return denied
			}
			p.cancel()
			ctx, cancel := context.WithCancel(context.Background())
			p.cancel = cancel
			p.player = player
			p.status.State = "installing"
			p.mu.Unlock()
			done := make(chan struct{})
			p.done = done
			home := c.Home
			go func() {
				defer close(done)
				if p.pair != nil {
					p.installTechnic(ctx, dir)
				} else {
					p.install(ctx, dir, home)
				}
			}()
		}
	}
	if p := c.pack; p != nil {
		p.mu.Lock()
		defer p.mu.Unlock()
		// Only a community response requested after the final file check
		// can authorize launching. The original approval may be stale.
		if p.status.State == "ready" && asked.After(p.finished) {
			p.status.State = "installed"
			p.status.Note = "Pack installed. Use Play in Prism when you are ready."
			if p.pair != nil {
				p.status.Note = "Your profile is ready. Check the matching pack again to join."
			}
			if time.Since(p.finished) < 30*time.Second {
				s.PackJob = &p.status
				if err := c.playLocal(Request{Op: "launchPack", ID: p.invite.ID, Name: p.status.Profile, PrismPlayer: p.player}, s); err != nil {
					p.status.Note = "Installed. " + err.Error()
				} else {
					p.status.Note = "Pack installed. Keep Game Harbor open while you play."
				}
			}
		}
		status := p.status
		if status.State == "review" {
			exe, _ := prismLocation()
			status.NeedPrism = exe == ""
		}
		s.PackJob = &status
	}
	return nil
}
