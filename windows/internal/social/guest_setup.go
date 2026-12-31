package social

import (
	"context"
	"errors"
	"net"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"
)

// A guest link holds a temporary address, a game version and a token. It is
// only ever sent to the built-in community, which decides what it leads to.
var guestLinkFormat = regexp.MustCompile(`^https://boof\.life/play/#v3/([a-z2-7]{26}\.play\.boof\.life)/([0-9]{1,3}(?:\.[0-9]{1,3}){1,2})/([a-z2-7]{26})$`)

var (
	guestInvalid = errors.New("This guest link doesn’t match the host’s server. Nothing was installed. Ask the host for a new one.")
	guestOld     = errors.New("Mod setup from guest links isn’t available yet. Ask the host for the mod list and use the server address.")
)

const (
	guestRecheck = 5 * time.Second
	guestPlayer  = "guest" // names nobody: this device has no account here
)

type guestLink struct{ host, version, token string }

func parseGuestLink(text string) (guestLink, error) {
	m := guestLinkFormat.FindStringSubmatch(strings.TrimSpace(text))
	if m == nil {
		return guestLink{}, errors.New("Paste the complete boof.life/play/ link, including the part after #.")
	}
	return guestLink{m[1], m[2], m[3]}, nil
}

// makeGuestLink returns "" unless a guest's app would accept the result.
func makeGuestLink(address, version, token string) string {
	host, _ := splitGuestAddress(address)
	link := "https://boof.life/play/#v3/" + host + "/" + version + "/" + token
	if _, err := parseGuestLink(link); err != nil {
		return ""
	}
	return link
}

func splitGuestAddress(address string) (host, port string) {
	if h, p, err := net.SplitHostPort(address); err == nil {
		return h, p
	}
	return address, "25565"
}

// GuestStatus describes the pasted link to this device's own page.
type GuestStatus struct {
	ReviewID                                string // local only, binds controls to this review across browser tabs
	State, Note                             string // open, unsure or ended
	Address, Version, Loader, LoaderVersion string
	Until                                   int64
}

// guestSetup runs the friend pack review and install for a pasted link. It is
// separate from the signed-in account, whose polls know nothing of this share.
type guestSetup struct {
	mu     sync.Mutex
	link   guestLink
	invite Invite
	status GuestStatus
	tried  time.Time
	run    *Client                 // holds only the pack and the launch
	locate func() (string, string) // tests only
}

func GuestPackOp(op string) bool {
	switch op {
	case "openGuestPack", "statusGuestPack", "reviewGuestPack", "installGuestPack", "supplyGuestPack", "cancelGuestPack", "closeGuestPack":
		return true
	}
	return false
}

func (g *guestSetup) drop() {
	if g.run != nil {
		g.run.dropPack()
		g.run = nil
	}
	g.link, g.invite = guestLink{}, Invite{}
}
func (g *guestSetup) close() {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.drop()
	g.status = GuestStatus{}
}
func (g *guestSetup) end(err error) {
	g.drop()
	g.status = GuestStatus{ReviewID: g.status.ReviewID, State: "ended", Note: err.Error() + " Files already on this PC stay there."}
}
func (g *guestSetup) packState() string {
	if g.run == nil || g.run.pack == nil {
		return ""
	}
	p := g.run.pack
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.status.State
}
func (g *guestSetup) screen() Screen {
	status := g.status
	return Screen{Guest: &status}
}

func (c *Client) guestService() (login, error) {
	code := c.guestCommunity
	if code == "" {
		code = PublicCommunity
	}
	l, err := parse(code)
	l.Token = "" // a guest never identifies an account
	return l, err
}

// guestLinksFor reports whether links from this login lead back to its service.
func (c *Client) guestLinksFor(l login) bool {
	service, err := c.guestService()
	return err == nil && l.Pin == service.Pin
}

func (c *Client) askGuestPack(link guestLink, text string) (*GuestPack, Invite, error) {
	l, err := c.guestService()
	if err != nil {
		return nil, Invite{}, err
	}
	v, err := l.ask(context.Background(), Request{Op: "guestPack", Name: link.host, Key: link.token, Text: text})
	if err != nil {
		switch err.Error() {
		case guestEnded.Error():
			err = guestEnded
		case expired.Error(), denied.Error(): // the service predates guest links
			err = guestOld
		}
		return nil, Invite{}, err
	}
	if v.GuestPack == nil {
		return nil, Invite{}, guestOld
	}
	i, err := link.invite(v.GuestPack)
	return v.GuestPack, i, err
}

// invite turns the service's answer into the form that friend packs use. The
// link must agree with it, but can never replace any of it.
func (g guestLink) invite(p *GuestPack) (Invite, error) {
	host, port := splitGuestAddress(p.Address)
	n, err := strconv.ParseUint(port, 10, 16)
	i := Invite{guest: true, ID: "guest-link", From: "host", To: guestPlayer, Recipient: "here", Accepted: true, Until: p.Until, CustomDigest: p.Digest,
		Room: Room{Game: "Minecraft", Session: "guest", Pack: "Custom", Version: p.Version, Loader: p.Loader, LoaderVersion: p.LoaderVersion, Address: net.JoinHostPort(host, port)}}
	if err != nil || n == 0 || host != g.host || p.Version != g.version || !validCustomInvite(i) {
		return Invite{}, guestInvalid
	}
	if p.Until <= time.Now().Unix() {
		return Invite{}, guestEnded
	}
	return i, nil
}

// DesktopGuest requires browser controls to identify the exact local review.
// A second tab can open an invite without gaining control of an earlier one.
func (c *Client) DesktopGuest(q Request) (Screen, error) {
	if !GuestPackOp(q.Op) || q.Op != "openGuestPack" && q.ID == "" {
		return Screen{}, denied
	}
	return c.handleGuestPack(q)
}

// handleGuestPack holds only its own lock, so a slow lookup never delays chat.
func (c *Client) handleGuestPack(q Request) (Screen, error) {
	if c.Companion {
		return Screen{}, errors.New("Open this link in Game Harbor on your gaming PC.")
	}
	g := &c.guest
	g.mu.Lock()
	defer g.mu.Unlock()
	if q.Op != "openGuestPack" && q.ID != "" && q.ID != g.status.ReviewID {
		return Screen{Guest: &GuestStatus{State: "ended", Note: "Another window changed the invitation. Reopen the link to review it again."}}, nil
	}
	switch q.Op {
	case "closeGuestPack":
		g.drop()
		g.status = GuestStatus{}
		return g.screen(), nil
	case "openGuestPack":
		link, err := parseGuestLink(q.Text)
		if err != nil {
			return Screen{}, err
		}
		// Pasting the same link again returns to a setup in progress.
		if g.run == nil || g.link != link {
			switch g.packState() {
			case "checking", "installing", "ready":
				return Screen{}, errors.New("Another guest setup is in progress. Wait for it to finish or cancel it before reviewing a different link.")
			}
			_, i, err := c.askGuestPack(link, guestCheckOnly)
			if err != nil {
				return Screen{}, err
			}
			g.drop()
			g.link, g.invite, g.tried = link, i, time.Now()
			g.run = &Client{Home: c.Home, CurseKey: c.CurseKey, downloads: c.downloads}
			g.status = GuestStatus{ReviewID: secret(), State: "open", Address: i.Room.Address, Version: i.Room.Version, Loader: i.Room.Loader, LoaderVersion: i.Room.LoaderVersion, Until: i.Until}
		}
		q = Request{Op: "statusGuestPack"}
	}
	if g.run == nil {
		if q.Op == "statusGuestPack" {
			return g.screen(), nil
		}
		return Screen{}, guestEnded
	}

	local := Request{Op: "poll", ID: g.invite.ID}
	text, approve := guestCheckOnly, false
	switch q.Op {
	case "reviewGuestPack":
		local.Op, text, approve = "reviewPack", "", true
	case "installGuestPack":
		local.Op, local.Key, local.PrismPlayer, local.Carry, approve = "installPack", q.Key, q.PrismPlayer, q.Carry, true
		local.ManualOK = q.ManualOK
	case "supplyGuestPack":
		local.Op, local.Key, local.Name, local.Text, local.UseCurse = "supplyPack", q.Key, q.Name, q.Text, q.UseCurse
	case "cancelGuestPack":
		local.Op = "cancelPack"
	}
	s := Screen{View: View{Me: Person{Name: guestPlayer}, Invites: []Invite{g.invite}}}
	// A finished install launches only after an answer requested since then.
	// Without a fresh answer, asked stays zero and nothing can start.
	var asked time.Time
	if q.Op != "cancelGuestPack" && (approve || g.packState() == "ready" || time.Since(g.tried) >= guestRecheck) {
		asked = time.Now()
		g.tried = asked
		p, i, err := c.askGuestPack(g.link, text)
		if err == nil && i != g.invite {
			err = guestEnded // never move an old link to another pack
		}
		switch {
		case err == nil:
			g.status.State, g.status.Note = "open", ""
			s.CustomManifest = p.Manifest
		case errors.Is(err, guestEnded) || errors.Is(err, guestInvalid):
			g.end(err)
			return g.screen(), nil
		default:
			asked = time.Time{}
			g.status.State, g.status.Note = "unsure", err.Error()
			if approve {
				return Screen{}, err
			}
		}
	}
	locate := g.locate
	if locate == nil {
		locate = prismLocation
	}
	g.run.syncLaunch(&s)
	if err := g.run.syncPackWithPrism(local, &s, asked, locate); err != nil {
		return Screen{}, err
	}
	out := g.screen()
	out.PackJob, out.PrismLaunch = s.PackJob, s.PrismLaunch
	return out, nil
}
