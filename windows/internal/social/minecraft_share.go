package social

import (
	"context"
	"errors"
	"net"
	"strconv"
	"strings"
	"time"
)

type mcShare struct {
	ctx     context.Context
	cancel  context.CancelFunc
	address string
	room    Room
	anyone  bool
}

// Only describe the local session. Never include community credentials,
// the local game address, player names or custom pack files in a guest invite.
func (m *mcShare) describe(s *Screen) {
	until, _ := m.ctx.Deadline()
	s.GuestUntil = until.Unix()
	if directGame(m.room.Game) {
		s.GuestAddress = m.address
		s.GuestSession = m.room.Session
		return
	}
	s.MinecraftAddress = m.address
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
		if m.ctx.Err() != nil || m.room.Session != r.Session || m.room.Address != r.Address || m.anyone != anyone || !check(m.room) {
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
	ctx, cancel := context.WithTimeout(parent, mcLifetime)
	remote, e := l.dial(ctx)
	if e != nil {
		cancel()
		return e
	}
	context.AfterFunc(ctx, func() { remote.Close() })
	v, e := l.exchange(ctx, remote, Request{Op: "mcShare"})
	if e != nil {
		cancel()
		return e
	}
	host := v.MinecraftAddress
	if strings.Contains(host, ":") {
		var port string
		host, port, e = net.SplitHostPort(host)
		n, err := strconv.ParseUint(port, 10, 16)
		if e != nil || err != nil || n == 0 {
			host = ""
		}
	}
	if len(host) > 220 || !mcDomain.MatchString(host) || !check(r) {
		cancel()
		return errors.New("Unable to share this world. Check the server and try again.")
	}
	m := &mcShare{ctx, cancel, v.MinecraftAddress, r, anyone}
	c.sharing = m
	m.describe(s)
	go m.watch(check)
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
			go func() {
				defer func() { <-slots }()
				if m.room.Game == "Terraria" {
					m.serveTCP(l, id, check)
					return
				}
				if udpGame(m.room.Game) {
					m.serveDatagrams(l, id)
					return
				}
				b := bridge{pace: normalPace, localReady: func() bool { return check(m.room) }}
				b.connectGame(m.ctx, l, id, m.room.Address, nil)
			}()
		default:
		}
	}
}
