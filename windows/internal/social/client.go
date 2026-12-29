package social

import (
	"context"
	"encoding/json"
	"errors"
	"io"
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
	outgoing bool
	pack     *localPack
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
	PackJob      *PackProgress
	Profiles     []Installation
	SteamStatus  string            `json:",omitempty"`
	JoinProblems map[string]string `json:",omitempty"`
	View
	Rooms                                []Room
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
	c.outgoing = false
	c.dropPack()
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
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.handle(q, rooms, false)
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
		if c.outgoing || len(c.streams) != 0 || c.pack != nil {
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

	if q.Op == "heartbeat" || q.Op == "stream" {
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
	local := q
	if steamOp(local.Op) || local.Op == "play" || local.Op == "matches" || localPackOp(local.Op) {
		q = Request{Op: "poll"}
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
				if invite.Room.Relay || (invite.Room.Game == "Minecraft" && sessionPin.MatchString(invite.Room.Session)) {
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
					l.call(Request{Op: "heartbeat"})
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
	result.Rooms = rooms
	if !c.Companion {
		c.syncBridges(l, &result)
		if hostOnly {
			return result, nil
		}
		if err := c.syncPack(local, &result); err != nil {
			return result, err
		}
	}
	if local.Op == "play" || local.Op == "matches" {
		return result, c.playLocal(local, &result)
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

type bridge struct {
	cancel   context.CancelFunc
	listener net.Listener
	ports    []*gamePort
}

func (b *bridge) close() {
	b.cancel()
	for _, p := range b.ports {
		p.sock.Close()
	}
	if b.listener != nil {
		b.listener.Close()
	}
}
func (c *Client) syncBridges(l login, s *Screen) {
	if c.streams == nil {
		c.streams = map[string]*bridge{}
	}
	keep := map[string]bool{}
	for n, i := range s.Invites {
		if !i.Accepted || !i.Room.Relay || i.Room.Game != "Minecraft" && i.Room.Game != "Terraria" && !udpGame(i.Room.Game) || i.Source == "" && i.Recipient == "" {
			continue
		}
		// Only dial the address of the locally launched Java process, never one from the service.
		dest := ""
		if i.Source != "" {
			for _, r := range s.Rooms {
				if r.Session == i.Room.Session && r.Game == i.Room.Game {
					dest = r.Address
				}
			}
			if dest == "" {
				continue
			}
		}
		keep[i.ID] = true
		if c.streams[i.ID] == nil {
			ctx, cancel := context.WithCancel(context.Background())
			b := &bridge{cancel: cancel}
			if udpGame(i.Room.Game) {
				if e := b.openPorts(i.Room.Game, dest); e != nil {
					b.close()
					s.bridgeProblem(n, "Game port busy. Close other games and retry.")
					continue
				}
			} else if dest == "" {
				ln, e := net.Listen("tcp4", "127.0.0.1:0")
				if e != nil {
					s.bridgeProblem(n, "Could not open the local game port. Close other games and retry.")
					cancel()
					continue
				}
				b.listener = ln
			}
			c.streams[i.ID] = b
			if len(b.ports) > 0 {
				go b.forwardUDP(ctx, l, i.ID, dest == "")
			} else {
				go b.run(ctx, l, i.ID, dest)
			}
		}
		if b := c.streams[i.ID]; len(b.ports) > 0 && dest == "" {
			s.Invites[n].Room.Address = b.ports[0].sock.LocalAddr().String()
		}
		if ln := c.streams[i.ID].listener; ln != nil {
			s.Invites[n].Room.Address = ln.Addr().String()
		}
	}
	for id, b := range c.streams {
		if !keep[id] {
			b.close()
			delete(c.streams, id)
		}
	}
}
func (b *bridge) run(ctx context.Context, l login, id, dest string) {
	for ctx.Err() == nil {
		var local net.Conn
		var e error
		if b.listener != nil {
			local, e = b.listener.Accept()
			if e != nil {
				return
			}
		}
		connectGame(ctx, l, id, dest, local)
		select {
		case <-ctx.Done():
			return
		case <-time.After(250 * time.Millisecond):
		}
	}
}
func connectGame(ctx context.Context, l login, id, dest string, local net.Conn) {
	if local != nil {
		defer local.Close()
	}
	remote, e := l.dial(ctx)
	if e != nil {
		return
	}
	defer remote.Close()
	stop := context.AfterFunc(ctx, func() { remote.Close() })
	defer stop()
	remote.SetDeadline(time.Now().Add(35 * time.Second))
	var ok bool
	if frame(remote, packet{l.Token, Request{Op: "stream", ID: id}}) != nil || read(remote, &ok, 20) != nil || !ok {
		return
	}
	if local == nil {
		var first [1]byte
		if _, e = io.ReadFull(remote, first[:]); e != nil {
			return
		}
		d := net.Dialer{Timeout: 3 * time.Second}
		local, e = d.DialContext(ctx, "tcp4", dest)
		if e != nil {
			return
		}
		defer local.Close()
		if _, e = local.Write(first[:]); e != nil {
			return
		}
	}
	remote.SetDeadline(time.Time{})
	done := make(chan struct{}, 2)
	go func() { io.Copy(local, remote); done <- struct{}{} }()
	go func() { io.Copy(remote, local); done <- struct{}{} }()
	select {
	case <-ctx.Done():
	case <-done:
	}
}
