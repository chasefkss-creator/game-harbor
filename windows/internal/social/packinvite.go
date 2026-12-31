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
	"gameharbor/windows/internal/customsync"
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
	Configs                                                                 []customsync.ClientConfig `json:",omitempty"`
	Check                                                                   *packCheck                `json:",omitempty"`
	Saved                                                                   int                       `json:",omitempty"`
	DirectDigest                                                            string                    `json:",omitempty"`
	Approval                                                                string                    `json:",omitempty"`
	Paths                                                                   []string                  `json:",omitempty"`
	Custom                                                                  bool                      `json:",omitempty"`
	receipt                                                                 string                    // Local archive fingerprint. Never accepted from the caller.
	Previous                                                                string
	ManualURL                                                               string
	NeedPrism                                                               bool
	ID, State, Title, Version, Loader, LoaderVersion, Fabric, Note, Profile string
	Done, Total                                                             int
	Bytes                                                                   int64

	// Custom packs only. Reuse counts files verified in earlier profiles.
	UpdateKey  string       `json:",omitempty"` // local UI identity across manual checks, never an approval
	Updates    []packUpdate `json:",omitempty"`
	ReuseBytes int64        `json:",omitempty"`
	Reuse      int          `json:",omitempty"`

	// Files this person downloads by hand. ManualKey allows checking one of
	// them. Approval stays empty until all of them are verified.
	Manual     []ManualStatus `json:",omitempty"`
	ManualKey  string         `json:",omitempty"`
	ManualNote string         `json:",omitempty"`
	// The desktop app can save a CurseForge key for an optional extra check.
	CurseAvailable bool `json:",omitempty"`
}
type localPack struct {
	carry  *updateExtras
	pair   *technicPair
	invite Invite
	scope  string // Groups this host's earlier installs. Never sent or shown.
	player string // Set only by this device when approving Install & join.
	cancel context.CancelFunc
	mu     sync.Mutex
	status PackProgress
	info   *packcheck.ReviewInfo
	stamp  customProfileStamp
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
		if i.CustomDigest != "" && i.Until <= time.Now().Unix() {
			return Invite{}, "", errors.New("This invitation expired. Ask the host for a new one.")
		}
		if i.guest {
			return i, i.Room.Address, nil // checked against the trusted service's answer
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
func validCustomInvite(i Invite) bool {
	return packHashFormat.MatchString(i.CustomDigest) && customRoom(i.Room)
}

func (p *localPack) review(ctx context.Context, pin []string, manifest, home, dir string) {
	i := p.invite
	var info *packcheck.ReviewInfo
	var e error
	if i.CustomDigest != "" && dir != "" && !customPrismFolder(dir) {
		e = customPrismFolderError
	} else if i.CustomDigest != "" {
		info, e = customsync.ReviewFor(ctx, packHTTP(ctx), i.Room.Version, i.Room.Loader, i.Room.LoaderVersion, manifest, i.CustomDigest)
		if e == nil && (info == nil || info.Digest != i.CustomDigest || info.Loader != i.Room.Loader || info.LoaderVersion != i.Room.LoaderVersion) {
			e = invalidPack
		}
	} else {
		digest, _ := base64.RawURLEncoding.DecodeString(pin[3])
		info, e = packcheck.Review(packHTTP(ctx), pin[1], pin[2], i.Room.Version, digest)
	}
	var local PackProgress
	if e == nil {
		e = reviewLocalPack(ctx, home, dir, p.invite.Room.Version, info, &local)
	}
	if e == nil && i.CustomDigest != "" && (local.Check == nil || !local.Check.Matches) {
		reviewUpdates(ctx, home, dir, p.scope, i.Room.Version, info, &local)
	}
	var manual []ManualStatus
	if e == nil && len(info.Manual) > 0 {
		manual = manualReady(ctx, home, dir, info)
		for n := range manual {
			// A matching profile already holds every file.
			manual[n].Ready = manual[n].Ready || local.Check != nil && local.Check.Matches
		}
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	if ctx.Err() != nil {
		return
	}
	if e != nil {
		p.status.State = "failed"
		p.status.Note = e.Error()
		if i.CustomDigest == "" && errors.Is(e, packcheck.ManualImport) {
			p.status.State = "manual"
			p.status.ManualURL = "https://modrinth.com/modpack/" + pin[1] + "/version/" + pin[2]
		}
		return
	}
	p.info = info
	if i.CustomDigest != "" {
		p.status.Configs = customsync.ManifestConfigs(manifest)
	}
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
		if i.CustomDigest != "" {
			p.status.Paths = append(p.status.Paths, f.Path)
		}
	}
	for _, m := range info.Manual {
		p.status.Total++
		p.status.Bytes += m.Entry.Size
		p.status.Paths = append(p.status.Paths, m.Entry.Path)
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
	p.status.Updates, p.status.Reuse, p.status.ReuseBytes = local.Updates, local.Reuse, local.ReuseBytes
	if len(manual) > 0 && len(local.Updates) > 0 {
		p.status.UpdateKey = secret()
	}
	p.status.Manual = manual
	p.offerManual()
	p.status.State = "review"
}
func (p *localPack) install(ctx context.Context, dir, home string) {
	var prior map[string][]string
	if p.invite.CustomDigest != "" {
		prior = priorSources(readPriorInstalls(home))
	}
	id, e := installPackFrom(ctx, packHTTP(ctx), dir, p.invite.Room.Version, p.info, func(done, total int) {
		p.mu.Lock()
		p.status.Done = done
		p.status.Total = total
		p.mu.Unlock()
	}, home, false, prior, p.carry)
	var stamp customProfileStamp
	if e == nil && p.invite.CustomDigest != "" {
		stamp, e = p.verifyCustomProfile(ctx, dir, id)
		if e == nil && ctx.Err() == nil {
			// Losing this record only costs a later comparison, never the install.
			_ = rememberInstall(home, p.scope, id, p.invite.Room.Version, p.info)
			// Expire abandoned copies. Other jobs may still need recent files.
			if len(p.info.Manual) > 0 {
				if store := openManualStore(home, false); store != nil {
					pruneManual(store, nil)
					store.Close()
				}
			}
		}
	}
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
	p.stamp = stamp
	p.status.Profile = id
	p.status.State = "ready"
	p.finished = time.Now()
}
func (p *localPack) manualFiles() bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.info != nil && len(p.info.Manual) > 0
}
func localPackOp(op string) bool {
	return op == "reviewPack" || op == "installPack" || op == "cancelPack" || op == "supplyPack"
}
func (c *Client) syncPack(request Request, s *Screen, asked time.Time) error {
	return c.syncPackWithPrism(request, s, asked, prismLocation)
}

func (c *Client) syncPackWithPrism(request Request, s *Screen, asked time.Time, locate func() (string, string)) error {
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
		custom := i.CustomDigest != ""
		if custom {
			if !validCustomInvite(i) || request.Op == "reviewPack" && s.CustomManifest == "" {
				return errors.New("The custom pack is unavailable or incomplete. Ask the host for a new invitation.")
			}
		} else if pin == nil && (paired == "" || c.Technic == nil) {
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
			c.pack = &localPack{invite: i, scope: installScope(s, i), cancel: cancel, status: PackProgress{ID: i.ID, State: "checking", Custom: custom}}
			if paired != "" {
				c.pack.pair = newTechnicPair(paired, c.Technic)
				go c.pack.reviewTechnic(ctx)
			} else {
				_, dir := locate()
				go c.pack.review(ctx, pin, s.CustomManifest, c.Home, dir)
			}
		case "supplyPack":
			p := c.pack
			if p == nil || p.invite != i || !custom {
				return denied
			}
			key := ""
			if request.UseCurse && c.CurseKey != nil {
				key = c.CurseKey()
			}
			folder := c.downloads
			if folder == "" {
				folder = downloadsFolder()
			}
			if err := p.beginSupply(request, c.Home, folder, key); err != nil {
				return err
			}
		case "installPack":
			p := c.pack
			if p == nil || p.invite != i {
				return denied
			}
			if p.manualFiles() && !request.ManualOK {
				return manualConsent
			}
			player, err := prismPlayer(request.PrismPlayer)
			if err != nil {
				return err
			}
			exe, dir := locate()
			if exe == "" {
				return errors.New("Install Prism Launcher and open it once to sign in, then try again.")
			}
			if custom && !customPrismFolder(dir) {
				return customPrismFolderError
			}
			p.mu.Lock()
			if p.status.State != "review" || p.info == nil && p.pair == nil || p.status.Approval == "" || request.Key != p.status.Approval {
				p.mu.Unlock()
				return denied
			}
			carry, err := chooseExtras(p.status.Updates, request.Carry)
			if err != nil {
				p.mu.Unlock()
				return err
			}
			p.carry = carry
			p.cancel()
			ctx, cancel := context.WithCancel(context.Background())
			p.cancel = cancel
			p.player = player
			p.status.State = "installing"
			p.status.Approval, p.status.ManualKey = "", ""
			p.status.Updates = nil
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
		// On a service restart a relay keeps its loopback address while the
		// host reconfirms its session and custom mod digest.
		waitingForHost := p.status.Custom && p.invite.Room.Relay && s.Links[p.invite.ID] == linkOffline
		if p.status.State == "ready" && asked.After(p.finished) && !waitingForHost {
			p.status.State = "installed"
			p.status.Note = "Pack installed. Use Play in Prism when you are ready."
			if p.pair != nil || p.status.Custom {
				p.status.Note = "Your profile is ready. Check the matching pack again to join."
			}
			if time.Since(p.finished) < 30*time.Second {
				s.PackJob = &p.status
				exe, dir := locate()
				if err := c.playPrism(Request{Op: "launchPack", ID: p.invite.ID, Name: p.status.Profile, PrismPlayer: p.player}, s, exe, dir); err != nil {
					p.status.Note = "Installed. " + err.Error()
				} else {
					p.status.Note = "Pack installed. Keep Game Harbor open while you play."
				}
			}
		}
		status := p.status
		if status.State == "review" {
			exe, _ := locate()
			status.NeedPrism = exe == ""
			status.CurseAvailable = len(status.Manual) > 0 && c.CurseKey != nil
		}
		s.PackJob = &status
	}
	return nil
}
