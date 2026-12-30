package social

import (
	"context"
	"encoding/json"
	"errors"
	"gameharbor/windows/internal/launcher"
	"net"
	"net/netip"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

// Only the public signup address and certificate fingerprint ship with the app.
// Private communities keep independent keys, accounts, messages and limits.
const PublicCommunity = "GH7/155.138.135.102:18880/20d829e8e7e5d743d695430260c76afcfdb4d6f96b57d759f892a568f75b7249/public-register-v1"

type Client struct {
	choice playerChoice
	direct *directJob
	// Technic is wired only by the two local desktop apps.
	Technic TechnicJob
	// LANHost returns the current saved and verified home IPv4, or "" when paused.
	LANHost func() string
	// Exclude a managed server even before its room is ready to report.
	LANManaged  func(pid, port int) bool
	lan         lanDiscovery
	GameRunning func(Room) bool
	// MinecraftRunning must check the live local session, address and requested access mode.
	MinecraftRunning func(room Room, anyone bool) bool
	// MinecraftPlayers returns who the live local session reported as joined, or
	// false when it cannot say. The names are never sent to the community.
	MinecraftPlayers func(room Room) ([]string, bool)
	sharing          *mcShare
	lookup           func(ctx context.Context, network, host string) ([]netip.Addr, error) // tests only
	checks           guestChecks
	listeners        func() ([]localListener, error) // tests only
	outgoing         bool
	pack             *localPack
	launch           *prismRequest
	// Companion disables all local hosting, game launch and relay listeners.
	// Set it before the first Handle call and leave it fixed for the client's lifetime.
	Companion bool
	mu        sync.Mutex
	Home      string
	IP        string
	server    *Service
	streams   map[string]*bridge
	beat      context.CancelFunc
}
type Screen struct {
	PlayerCount       string `json:",omitempty"`
	owner             string
	PlayerReview      *PlayerReview  `json:",omitempty"`
	LocalVersions     []string       `json:",omitempty"`
	Direct            *DirectStatus  `json:",omitempty"`
	LANEnabled        bool           `json:",omitempty"`
	LANSearched       bool           `json:",omitempty"`
	LANChoices        []LANChoice    `json:",omitempty"`
	LANSession        string         `json:",omitempty"`
	LocalServers      []LocalServer  `json:",omitempty"` // answer to findServers
	Custom            *CustomShare   `json:",omitempty"`
	GuestGames        []Room         `json:",omitempty"`
	GuestSession      string         `json:",omitempty"`
	GuestName         string         `json:",omitempty"` // hostname form of GuestAddress
	GuestAnyone       bool           `json:",omitempty"`
	GuestUntil        int64          `json:",omitempty"`
	GuestCheck        *GuestCheck    `json:",omitempty"`
	GuestPackURL      string         `json:",omitempty"`
	ShareSession      string         `json:",omitempty"`
	Comparison        *ModComparison `json:",omitempty"`
	pendingComparison func() (ModComparison, error)

	PrismLaunch  *PrismLaunch `json:",omitempty"`
	WorkshopPort uint16       `json:",omitempty"` // Linux owner dashboard, from the local report only
	NeedPrism    bool         `json:",omitempty"`
	PackJob      *PackProgress
	Profiles     []Installation
	SteamStatus  string            `json:",omitempty"`
	JoinProblems map[string]string `json:",omitempty"`
	Links        map[string]string `json:",omitempty"` // relay link states by invite ID
	Joined       map[string]string `json:",omitempty"` // what this PC's server says, by invite ID
	Connection   string            `json:",omitempty"` // answer to testConnection
	View
	Rooms                                []Room
	HomeSessions                         []string `json:",omitempty"`
	Hosted                               bool
	LocalOnly, Alternate, HasAlternative bool
	Code                                 string
}

func (c *Client) Close() {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.stop()
	if c.server != nil {
		c.server.Close()
		c.server = nil
	}
}
func (c *Client) stop() {
	c.choice.discard()
	if c.direct != nil {
		c.direct.stop()
	}
	c.lan.reset()
	c.stopSharing()
	c.outgoing = false
	c.dropPack()
	c.launch = nil
	if c.beat != nil {
		c.beat()
		c.beat = nil
	}
	for id, b := range c.streams {
		b.close()
		delete(c.streams, id)
	}
}

// RefreshHost updates accepted invitations without triggering guest UI actions.
func (c *Client) RefreshHost(rooms []Room) (bool, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.Companion || !c.outgoing {
		return false, nil
	}
	_, err := c.handle(Request{Op: "poll"}, rooms, true)
	return c.outgoing, err
}
func (c *Client) Handle(q Request, rooms []Room) (Screen, error) {
	if q.Op == "gameStatus" {
		return c.gameStatus(q.ID)
	}
	if q.Op == "testConnection" && q.ID == "startup" && !c.Companion {
		return StartupNetwork(c.Home)
	}
	if q.Op == "testConnection" && !c.Companion {
		// Reads the saved login only, so a slow test holds nothing else up.
		code, e := c.testConnection()
		return Screen{Connection: code}, e
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	var s Screen
	var err error
	if j := c.direct; j != nil && q.ID != "" && q.ID == j.invite.ID && j.snapshot().State != "done" {
		switch q.Op {
		case "cancelPack":
			j.stop()
		case "installPack", "play", "reviewPack":
			return Screen{}, errors.New("Finish or cancel this Game Harbor launch first.")
		}
	}
	switch q.Op {
	case "versionsDirect":
		if c.Companion || !launcher.Enabled() {
			return Screen{}, denied
		}
		return Screen{LocalVersions: launcher.LocalVersions()}, nil
	case "statusDirect":
		// Solo launches can progress during a community outage. Never expose
		// another signed-in player's details through this offline status endpoint.
		if c.Companion || !launcher.Enabled() {
			return Screen{}, denied
		}
		d := DirectStatus{}
		if j := c.direct; j != nil && j.owner == "" && j.invite.ID == "" {
			d = j.snapshot()
		}
		return Screen{Direct: &d}, nil
	case "clearPlayer":
		if c.Companion || !launcher.Enabled() {
			return Screen{}, denied
		}
		// The signed-in community may be offline. Clearing never needs a network call.
		if c.direct != nil {
			c.direct.stop()
		}
		c.choice.discard()
		return Screen{PlayerReview: &PlayerReview{}}, nil
	case "reviewPlayer", "confirmPlayer":
		if c.Companion || !launcher.Enabled() {
			return Screen{}, denied
		}
		s, err = c.handle(Request{Op: "poll"}, rooms, false)
		if err == nil {
			err = c.choosePlayer(q, &s, launcher.ReviewLink)
		}
	case "startDirect", "confirmDirect", "cancelDirect":
		if c.Companion || !launcher.Enabled() {
			return Screen{}, denied
		}
		needsInvite := q.Op == "startDirect" && q.ID != "" || q.Op == "confirmDirect" && c.direct != nil && c.direct.invite.ID != ""
		if needsInvite || (q.Op != "cancelDirect" && c.choice.active()) {
			s, err = c.handle(Request{Op: "poll"}, rooms, false)
			if err != nil {
				return Screen{}, err
			}
		}
		err = c.directAction(q, &s)
	default:
		s, err = c.handle(q, rooms, false)
	}
	if !c.Companion && launcher.Enabled() {
		if err == nil && (s.owner != "" || q.Op == "poll") {
			if j := c.direct; j != nil && j.owner != "" {
				if j.owner != s.owner {
					j.stop()
				} else if j.invite.ID != "" {
					i, d, e := c.localGame(&s, j.invite.ID)
					if (e != nil || i != j.invite || d != j.dest) && !j.reconnecting(&s) {
						j.stop()
					}
				}
			}
			s.PlayerReview = c.choice.review(s.owner, time.Now())
		}
		s.Direct = &DirectStatus{}
		if c.direct != nil {
			status := c.direct.snapshot()
			s.Direct = &status
		}
		if s.PackJob != nil && s.PackJob.Loader == "fabric" && s.PackJob.State == "review" {
			s.PackJob.DirectDigest = s.PackJob.receipt
		}
	}
	return s, err
}

// A UDP relay needs a password-protected launch verified by the local
// supervisor. A home invite only passes along a LAN address.
func (c *Client) canRelay(r Room) bool {
	return !udpGame(r.Game) || c.GameRunning != nil && c.GameRunning(r)
}

func (c *Client) handle(q Request, rooms []Room, hostOnly bool) (Screen, error) {
	var result Screen
	if q.Op == "registerOnline" {
		q.Op = "register"
		q.Key = PublicCommunity
	}
	if c.Companion {
		switch q.Op {
		case "friendCode", "revokeFriendCode", "register", "link", "recover", "move", "forget", "logout", "poll", "unlink", "device", "backup",
			"profile", "request", "accept", "remove", "block", "unblock", "mute", "chat", "say", "read", "join", "close":
		default:
			return result, errors.New("Use Game Harbor on your gaming PC for this action.")
		}
		rooms = nil
		q.Device, q.Room = "", Room{}
	}
	file := filepath.Join(c.Home, "community-login.json")
	alt := filepath.Join(c.Home, "community-online.json")
	marker := filepath.Join(c.Home, "community-use-online.json")
	useAlt := exists(marker)
	if q.Op == "selectOnline" || q.Op == "selectHome" {
		if c.Companion {
			return result, denied
		}
		if c.sharing != nil || c.outgoing || len(c.streams) != 0 || c.pack != nil {
			return result, errors.New("Close active invitations and pack setup before switching communities.")
		}
		useAlt = q.Op == "selectOnline"
		if useAlt {
			if e := save(marker, true); e != nil {
				return result, e
			}
		} else if e := os.Remove(marker); e != nil && !os.IsNotExist(e) {
			return result, e
		}
		c.stop()
		q = Request{Op: "poll"}
	}
	result.Alternate = useAlt
	result.HasAlternative = exists(alt)
	if useAlt {
		file = alt
	}
	if useAlt && (q.Op == "host" || q.Op == "rotate" || q.Op == "code") {
		return result, errors.New("Switch to your home community first.")
	}
	var l login
	data, e := os.ReadFile(file)
	if e == nil {
		if json.Unmarshal(data, &l) != nil {
			return result, errors.New("Unable to read the community login.")
		}
	} else if !os.IsNotExist(e) {
		return result, e
	}
	if q.Op == "forget" {
		c.stop()
		if e = os.Remove(file); e != nil && !os.IsNotExist(e) {
			return result, e
		}
		return result, nil
	}
	if q.Op == "move" {
		next, err := parse(q.Key)
		if err != nil || next.Pin != l.Pin || l.Token == "" {
			return result, errors.New("Use a current code for the same community.")
		}
		l.Address = next.Address
		if _, err = l.call(Request{Op: "heartbeat"}); err != nil {
			return result, err
		}
		c.stop()
		if err = save(file, l); err != nil {
			return result, err
		}
		q.Op = "poll"
	}
	if !c.Companion && c.server == nil && (q.Op == "host" || l.Token != "" && strings.HasPrefix(l.Address, c.IP+":") && exists(filepath.Join(c.Home, "community", "service-key.json"))) {
		if c.IP == "" {
			return result, errors.New("Choose your home network first.")
		}
		addr := net.JoinHostPort(c.IP, "18879")
		c.server, e = Start(filepath.Join(c.Home, "community"), addr, "")
		if e != nil {
			return result, errors.New("Cannot start this community. Check your network or close the other Game Harbor window.")
		}
	}
	result.Hosted = c.server != nil && !useAlt
	result.Rooms = rooms
	if q.Op == "host" || q.Op == "code" || q.Op == "rotate" {
		if c.server == nil {
			return result, denied
		}
		if q.Op == "rotate" {
			if err := c.server.rotate(filepath.Join(c.Home, "community")); err != nil {
				return result, err
			}
		}
		if l.Token != "" && q.Op == "host" && strings.Split(c.server.Code, "/")[2] == l.Pin {
			l.Address = strings.Split(c.server.Code, "/")[1]
			c.stop()
			if e = save(file, l); e != nil {
				return result, e
			}
		}
		result.Code = c.server.Code
		return result, nil
	}

	if q.Op == "guestShare" || q.Op == "guestMap" || q.Op == "mcShare" || q.Op == "heartbeat" || q.Op == "stream" {
		return result, denied
	}
	if q.Op == "register" || q.Op == "link" || q.Op == "recover" {
		if l.Token != "" {
			return result, errors.New("Sign out first.")
		}
		code := strings.TrimSpace(q.Key)
		if q.Op != "register" {
			parts := strings.Split(code, "/")
			if len(parts) != 5 {
				return result, errors.New("Use the full device or recovery code.")
			}
			q.Name = parts[4]
			code = strings.Join(parts[:4], "/")
		}
		l, e = parse(code)
		if e != nil {
			return result, e
		}
		if q.Text != "" && q.Op != "register" {
			next, err := parse(q.Text)
			if err != nil || next.Pin != l.Pin {
				return result, denied
			}
			l.Address = next.Address
		}
		if useAlt && homeCode(l.Address) {
			return result, errors.New("This is a home network code. Ask for the online community code to play across homes.")
		}
		q.Key = l.Token
		l.Token = ""
		if c.Companion {
			q.Device = "Game Harbor Android"
		} else {
			q.Device, _ = os.Hostname()
		}
		if !valid(q.Device, 60) {
			q.Device = "Game Harbor"
		}
	} else if l.Token == "" {
		if q.Op == "poll" {
			return result, nil
		}
		return result, expired
	}
	if q.Op == "friendCode" && q.Key != "" {
		admin, err := parse(q.Key)
		if err != nil || admin.Pin != l.Pin || strings.HasPrefix(admin.Token, "friend-") {
			return result, errors.New("Use the original community code for this community.")
		}
		q.Key = admin.Token
	}
	result.LocalOnly = homeCode(l.Address)
	if q.Op == "logout" {
		c.lan.reset()
	}
	rooms, e = c.lanRooms(&q, rooms, &result)
	if e != nil {
		return result, e
	}
	local := q
	q.Custom = nil
	if q.Op == "stopSharing" {
		c.stopSharing()
		q = Request{Op: "poll"}
	}
	if q.Op == "shareGame" || q.Op == "shareMinecraft" || q.Op == "sharePublicMinecraft" || q.Op == "testGuest" || customOp(q.Op) {
		q = Request{Op: "poll"}
	}
	if local.Op == "compareInvite" || steamOp(local.Op) || local.Op == "play" || local.Op == "matches" || localPackOp(local.Op) {
		q = Request{Op: "poll"}
	}
	if q.Op == "claimName" {
		q.Name = strings.ToLower(strings.TrimSpace(q.Name))
	}
	q.Active = nil
	for _, r := range rooms {
		q.Active = append(q.Active, r.Session)
	}
	if q.Op == "invite" {
		found := false
		for _, r := range rooms {
			if q.Room.Session == r.Session {
				if !valid(r.Address, 100) {
					return result, errors.New("Getting join details. Wait for the game server to be ready and try again.")
				}
				if q.Room.Relay && !c.canRelay(r) {
					return result, errors.New("Start a password-protected Online world before inviting friends across homes.")
				}
				if r.Game == "Valheim" && q.Room.Relay {
					return result, errors.New("Use a Crossplay join code for Valheim.")
				}
				r.Relay = q.Room.Relay && (r.Game == "Minecraft" || r.Game == "Terraria" || udpGame(r.Game))
				q.Room = r
				found = true
				break
			}
		}
		if !found {
			return result, errors.New("Start this game before inviting a friend.")
		}
	}
	// Accepting a relay consumes it for one device. Keep it for the PC.
	if c.Companion && q.Op == "join" {
		inbox, err := l.call(Request{Op: "poll"})
		if err != nil {
			return result, err
		}
		found := false
		for _, invite := range inbox.Invites {
			if invite.ID == q.ID && invite.To == inbox.Me.Name && !invite.Accepted {
				if invite.Room.Relay || verifiedTechnic(invite.Room) != "" || (invite.Room.Game == "Minecraft" && sessionPin.MatchString(invite.Room.Session)) {
					return result, errors.New("Accept this invitation on the gaming PC that will install and play.")
				}
				found = true
				break
			}
		}
		if !found {
			return result, denied
		}
	}
	asked := time.Now()
	v, e := l.call(q)
	if e != nil {
		// Clear only the revoked credential acknowledged by the pinned
		// community. Interrupted connections must leave logins intact.
		if l.Token != "" && e.Error() == expired.Error() {
			c.stop()
			if stored, err := os.ReadFile(file); err == nil && string(stored) == string(data) {
				if err = os.Remove(file); err != nil && !os.IsNotExist(err) {
					return result, err
				}
				if q.Op == "logout" {
					return result, nil
				}
			}
		}
		return result, e
	}
	if v.Token != "" {
		l.Token = v.Token
		v.Token = ""
		if e = save(file, l); e != nil {
			return result, e
		}
		if q.Op == "recover" {
			v, e = l.call(Request{Op: "poll"})
			if e != nil {
				return result, e
			}
		}
	}
	if q.Op == "logout" {
		c.stop()
		if e = os.Remove(file); e != nil {
			return result, e
		}
	}
	if e = c.checkReservation(l, q, &v); e != nil {
		return result, e
	}
	if v.FriendPass != "" {
		v.FriendPass = strings.Join([]string{"GH7", l.Address, l.Pin, v.FriendPass}, "/")
	}
	if v.Secret != "" {
		v.Secret = strings.Join([]string{"GH7", l.Address, l.Pin, v.Secret, v.Me.Name}, "/")
	}
	if c.beat == nil && v.Me.Name != "" {
		ctx, cancel := context.WithCancel(context.Background())
		c.beat = cancel
		go func() {
			tick := time.NewTicker(12 * time.Second)
			defer tick.Stop()
			for {
				select {
				case <-ctx.Done():
					return
				case <-tick.C:
					l.ask(ctx, Request{Op: "heartbeat"})
				}
			}
		}()
	}
	c.outgoing = false
	for _, i := range v.Invites {
		if i.Source != "" {
			c.outgoing = true
			break
		}
	}
	result.View = v
	if v.Me.Name != "" && l.Token != "" && l.Pin != "" {
		result.owner = hash(l.Pin + "|" + hash(l.Token) + "|" + v.Me.Name)
	}
	result.Rooms = rooms
	for _, r := range rooms {
		if !c.canRelay(r) {
			result.HomeSessions = append(result.HomeSessions, r.Session)
		}
	}
	if err := c.shareState(l, local, &result); err != nil {
		return result, err
	}
	c.checkGuest(l, local.Op, &result)
	if !c.Companion {
		c.syncBridges(l, &result, asked)
		if !hostOnly {
			c.syncJoined(&result)
		}
	}
	// The page reads Links. An invite whose link changed is still the same
	// invite, and pack setup compares them.
	for n := range result.Invites {
		result.Invites[n].Link = ""
	}
	if !c.Companion {
		if hostOnly {
			return result, nil
		}
		c.syncLaunch(&result)
		if err := c.syncPack(local, &result, asked); err != nil {
			return result, err
		}
	}
	if local.Op == "compareInvite" {
		result.pendingComparison, e = c.PrepareInviteComparison(local, &result)
		return result, e
	}
	if local.Op == "play" || local.Op == "matches" {
		e = c.playLocal(local, &result)
		return result, e
	}
	if steamOp(local.Op) {
		if c.Companion {
			return result, denied
		}
		return result, steamGuest(local, &result)
	}
	return result, nil
}
func homeCode(address string) bool {
	ap, e := netip.ParseAddrPort(address)
	if e != nil {
		return true
	}
	a := ap.Addr()
	return a.IsPrivate() || !a.IsGlobalUnicast() || netip.MustParsePrefix("100.64.0.0/10").Contains(a)
}
func exists(file string) bool { _, e := os.Stat(file); return e == nil }
