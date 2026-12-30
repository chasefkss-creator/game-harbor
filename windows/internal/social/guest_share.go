package social

import (
	"context"
	"errors"
	"io"
	"net"
	"net/netip"
	"time"
)

// GuestGames contains only sessions obtained from the local supervisor. Never
// use an address or game name provided by the UI as a forwarding destination.
func (c *Client) directState(l login, q Request, s *Screen) error {
	verify := c.GameRunning
	s.GuestAddress = ""
	if verify == nil || c.Companion {
		return denied
	}
	if s.GuestPorts {
		for _, r := range s.Rooms {
			addr, e := netip.ParseAddrPort(r.Address)
			if directGame(r.Game) && r.Session != "" && e == nil && addr.Addr().Is4() && addr.Port() > 0 && !(r.Game == "Project Zomboid" && addr.Port() == 65535) && verify(r) {
				s.GuestGames = append(s.GuestGames, r)
			}
		}
	}
	if m := c.sharing; m != nil && directGame(m.room.Game) {
		if m.ctx.Err() != nil || !s.GuestPorts || !verify(m.room) {
			c.stopSharing()
		} else {
			m.describe(s)
		}
	}
	if q.Op != "shareGame" {
		return nil
	}
	if c.sharing != nil {
		return errors.New("Stop the current guest address before starting another.")
	}
	for _, r := range s.GuestGames {
		if q.Room.Game != r.Game || q.Room.Session != r.Session {
			continue
		}
		if q.Permanent && s.PermanentPort == "" {
			return errNoPort
		}
		ctx, cancel := context.WithTimeout(context.Background(), mcLifetime)
		remote, e := l.dial(ctx)
		if e != nil {
			cancel()
			return e
		}
		context.AfterFunc(ctx, func() { remote.Close() })
		v, e := l.exchange(ctx, remote, Request{Op: "guestShare", Room: Room{Game: r.Game}, Permanent: q.Permanent})
		if e != nil {
			cancel()
			return e
		}
		addr, ok := relayEndpoint(l, v.GuestAddress)
		if !ok || !agreed(q.Permanent, addr, s.PermanentPort) || !verify(r) {
			cancel()
			return errors.New("Guest address or running server changed. Try again.")
		}
		m := &mcShare{ctx: ctx, cancel: cancel, address: addr, room: r, permanent: q.Permanent}
		if m.permanent {
			m.name = c.nameForPort(ctx, s.PermanentAddress, addr)
		}
		c.sharing = m
		m.describe(s)
		go m.watch(verify)
		go m.listen(remote, l, verify)
		return nil
	}
	return errors.New("Choose a running Terraria, Palworld or Project Zomboid server in a community with guest ports.")
}

// One connected local socket per player endpoint per game port. The remote
// peer cannot select a destination. A dropped stream ends just that player.
func (m *mcShare) serveDatagrams(l login, id string, check func(Room) bool) {
	ctx, cancel := context.WithCancel(m.ctx)
	b := bridge{localReady: func() bool { return check(m.room) }, pace: normalPace, cancel: cancel, queue: make(chan datagram, maxQueued)}
	defer func() { b.close(); b.wg.Wait() }()
	if b.openPorts(m.room.Game, m.room.Address) != nil {
		return
	}
	for i, p := range b.ports {
		b.wg.Go(func() { b.pump(ctx, byte(i), p) })
	}
	defer m.probes.watch(&b, cancel)()
	b.udpSession(ctx, l, id, &datagram{})
}

// Unlike a private invitation, a guest stream exists only after Accept.
// Connect immediately so a server-first greeting can reach the guest.
func (m *mcShare) serveTCP(l login, id string, check func(Room) bool) {
	m.carryTCP(l, id, "tcp4", m.room.Address, func() bool { return check(m.room) })
}
func (m *mcShare) carryTCP(l login, id, network, address string, check func() bool) {
	remote, _, _ := l.joinStream(m.ctx, id)
	if remote == nil {
		return
	}
	defer remote.Close()
	if !check() {
		return
	}
	dialer := net.Dialer{Timeout: 3 * time.Second}
	local, e := dialer.DialContext(m.ctx, network, address)
	if e != nil {
		return
	}
	defer local.Close()
	stop := context.AfterFunc(m.ctx, func() { remote.Close(); local.Close() })
	defer stop()
	done := make(chan struct{})
	go func() {
		defer close(done)
		io.Copy(local, remote)
		local.Close()
	}()
	io.Copy(remote, local)
	remote.Close()
	local.Close()
	<-done
}
