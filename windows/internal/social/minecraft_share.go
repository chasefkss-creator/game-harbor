package social

import (
	"context"
	"errors"
	"net"
	"strings"
	"sync/atomic"
	"time"
)

type mcShare struct {
	ctx     context.Context
	cancel  context.CancelFunc
	address string
	room    Room
	anyone  bool
	// permanent uses the reserved name or port. name is an alternative to a
	// permanent port, already checked against DNS.
	permanent bool
	name      string
	open      atomic.Int32 // streams in use
	probes    probeStreams
	custom    *customShare // any other server, see custom_share.go
	// pack is the digest of the approved mod list, and setup the link to it.
	pack, setup string
}

// approves reports whether the host's last mod check still covers this share.
func (m *mcShare) approves(j *hostScan) bool {
	return m.pack == "" || j != nil && j.status.State == "review" && j.digest == m.pack
}

// Only describe the local session. Never include community credentials,
// the local game address, player names or custom pack files in a guest invite.
func (m *mcShare) describe(s *Screen) {
	until, _ := m.ctx.Deadline()
	s.GuestUntil = until.Unix()
	if directGame(m.room.Game) {
		s.GuestAddress = m.address
		s.GuestSession = m.room.Session
		if m.name != "" && gateHost(m.name) == gateHost(s.PermanentAddress) {
			s.GuestName = m.name
		}
		return
	}
	s.MinecraftAddress = m.address
	s.GuestSetup = m.setup
	s.GuestSession = m.room.Session
	if pin := sessionPin.FindStringSubmatch(m.room.Session); pin != nil {
		s.GuestPackURL = "https://modrinth.com/modpack/" + pin[1] + "/version/" + pin[2]
	}
}

func (c *Client) stopSharing() {
	if c.sharing != nil {
		c.sharing.cancel()
		c.sharing = nil
	}
}

func (c *Client) shareState(l login, q Request, s *Screen) error {
	s.MinecraftAddress = ""
	s.GuestAddress = ""
	s.Mapped = nil
	s.GuestToken, s.GuestPack = "", nil
	s.GuestSync = s.GuestSync && c.guestLinksFor(l)
	if err := c.customState(l, q, s); err != nil {
		return err
	}
	if c.GameRunning != nil || q.Op == "shareGame" {
		if err := c.directState(l, q, s); err != nil {
			return err
		}
	}
	verify := c.MinecraftRunning
	parent := context.Background()
	if w := c.lan.world; w != nil {
		parent = w.ctx
		verify = func(r Room, anyone bool) bool { return anyone && r == w.room && w.check() }
	}
	if verify == nil || c.Companion {
		return nil
	}
	var r Room
	for _, candidate := range s.Rooms {
		if candidate.Game != "Minecraft" || candidate.Address == "" || candidate.Session == "" {
			continue
		}
		if !verify(candidate, false) {
			if !verify(candidate, true) {
				continue
			}
			s.GuestAnyone = true
		}
		r = candidate
		s.ShareSession = r.Session
		break
	}
	anyone := s.GuestAnyone
	check := func(world Room) bool { return verify(world, anyone) }
	if m := c.sharing; m != nil && m.room.Game == "Minecraft" {
		if m.ctx.Err() != nil || m.room.Session != r.Session || m.room.Address != r.Address || m.anyone != anyone || !check(m.room) || !m.approves(c.syncHost) {
			c.stopSharing()
		} else {
			m.describe(s)
		}
	}
	if q.Op != "shareMinecraft" && q.Op != "sharePublicMinecraft" {
		return nil
	}
	if !s.MinecraftSharing {
		return errors.New("This community has not enabled Minecraft addresses.")
	}
	if c.sharing != nil {
		return errors.New("Stop sharing before creating another address.")
	}
	if r.Session == "" || r.Session != q.Room.Session || anyone != (q.Op == "sharePublicMinecraft") || !check(r) {
		return errors.New("Check the running world and who can join, then confirm sharing again.")
	}
	if q.Permanent && s.PermanentAddress == "" {
		return errNoName
	}
	ask := Request{Op: "mcShare", Permanent: q.Permanent}
	pack, watch := "", check
	if q.SyncApproval != "" {
		j := c.syncHost
		if q.Permanent {
			return errors.New("Mod setup needs a one-time address. Create one, or share your permanent address without mod setup.")
		}
		if !s.GuestSync {
			return guestNoSetup
		}
		if j == nil || j.status.State != "review" || j.status.Approval != q.SyncApproval || !j.matches(r) || j.staleNote() != "" {
			return errors.New("Server mods changed or the review expired. Check the mods again.")
		}
		ask = Request{Op: "mcShareCustom", Room: Room{Game: r.Game, Version: r.Version, Loader: r.Loader, LoaderVersion: r.LoaderVersion}, syncManifest: j.manifest}
		// Notice changed mods even while no page is open.
		stamp, additions := j.stamp, j.client
		pack, watch = j.digest, func(world Room) bool { return check(world) && stamp.Current() && additions.Current() }
	}
	ctx, cancel := context.WithTimeout(parent, mcLifetime)
	remote, e := l.dial(ctx)
	if e != nil {
		cancel()
		return e
	}
	context.AfterFunc(ctx, func() { remote.Close() })
	v, e := l.exchange(ctx, remote, ask)
	if e != nil {
		cancel()
		return e
	}
	if gateHost(v.MinecraftAddress) == "" || !agreed(q.Permanent, v.MinecraftAddress, s.PermanentAddress) || !watch(r) {
		cancel()
		return errors.New("Unable to share this world. Check the server and try again.")
	}
	setup := ""
	if pack != "" {
		if setup = makeGuestLink(v.MinecraftAddress, r.Version, v.GuestToken); setup == "" {
			cancel()
			return guestNoSetup
		}
	}
	m := &mcShare{ctx: ctx, cancel: cancel, address: v.MinecraftAddress, room: r, anyone: anyone, permanent: q.Permanent, pack: pack, setup: setup}
	c.sharing = m
	m.describe(s)
	go m.watch(watch)
	go m.listen(remote, l, check)
	return nil
}

func (m *mcShare) watch(check func(Room) bool) {
	for pause(m.ctx, 2*time.Second) {
		if !check(m.room) {
			m.cancel()
			return
		}
	}
}
func (m *mcShare) listen(remote net.Conn, l login, check func(Room) bool) {
	defer m.cancel()
	slots := make(chan struct{}, mcConnections)
	for {
		remote.SetReadDeadline(time.Now().Add(25 * time.Second))
		var id string
		if read(remote, &id, 128) != nil {
			return
		}
		if id == "" {
			continue
		}
		if !strings.HasPrefix(id, "mc-") || !check(m.room) {
			return
		}
		select {
		case slots <- struct{}{}:
			m.open.Add(1)
			go func() {
				defer func() { m.open.Add(-1); <-slots }()
				if m.room.Game == "Terraria" {
					m.serveTCP(l, id, check)
					return
				}
				if udpGame(m.room.Game) {
					m.serveDatagrams(l, id, check)
					return
				}
				b := bridge{pace: normalPace, localReady: func() bool { return check(m.room) }}
				b.connectGame(m.ctx, l, id, m.room.Address, nil)
			}()
		default:
		}
	}
}
