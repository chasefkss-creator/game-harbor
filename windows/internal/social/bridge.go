package social

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"math/rand/v2"
	"net"
	"sync"
	"sync/atomic"
	"time"
)

// pace holds the waiting times of a bridge. Tests shorten them.
type pace struct {
	first, most time.Duration // redial delays
	patience    time.Duration // a wait this long is normal, not a failure
	idle        time.Duration // UDP guests hang up after this silence
	fresh       time.Duration // a UDP packet older than this is not worth a call
	notice      time.Duration // how long an old failure stays on screen
}

var normalPace = pace{250 * time.Millisecond, 10 * time.Second, 20 * time.Second, 5 * time.Minute, 10 * time.Second, time.Minute}

// A guest redials only when the player tries again, so do not hold them long.
const guestRetry = 3 * time.Second

// retry spaces out redials. Jitter keeps many apps from returning together.
type retry struct {
	first, most time.Duration
	failures    int
}

func (r *retry) next(failed bool) time.Duration {
	if !failed {
		r.failures = 0
	}
	d := min(r.most, r.first<<min(r.failures, 10))
	if failed {
		r.failures++
	}
	return d/2 + rand.N(d/2+1)
}
func pause(ctx context.Context, d time.Duration) bool {
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return false
	case <-t.C:
		return true
	}
}

// bridge connects one accepted invite to the game on this PC.
type bridge struct {
	localReady func() bool
	cancel     context.CancelFunc
	wg         sync.WaitGroup
	guest      bool
	pace       pace
	listener   net.Listener
	ports      []*gamePort
	queue      chan datagram
	held       atomic.Int64 // bytes in queue
	seen       func([]byte) // each packet from the relay, if set

	mu    sync.Mutex
	state string
	since time.Time
}

func (b *bridge) close() {
	b.cancel()
	for _, p := range b.ports {
		if p != nil { // a TCP mapping has no UDP socket
			p.sock.Close()
		}
	}
	if b.listener != nil {
		b.listener.Close()
	}
}
func (b *bridge) set(state string) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.state, b.since = state, time.Now()
}

// dialling reports a guest's attempt. A host redials all the time, so it keeps
// showing the last thing it learned.
func (b *bridge) dialling() {
	if b.guest {
		b.set(linkConnecting)
	}
}

// relayed records progress with the relay alone. It does not show that a host's
// own game is back, so that problem stays on screen for a while.
func (b *bridge) relayed(state string) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.guest || b.state != linkOffline || time.Since(b.since) > b.pace.notice {
		b.state, b.since = state, time.Now()
	}
}

// refused records why there is no relay connection. A host without a place can
// still be joined: the service makes room for a guest, and says so if it can't.
func (b *bridge) refused(state string) {
	if !b.guest && state == linkBusy {
		b.relayed(linkWaiting)
		return
	}
	b.set(state)
}

// link combines what this PC saw with the service's view, asked for at asked.
func (b *bridge) link(server string, asked time.Time) string {
	b.mu.Lock()
	state, since := b.state, b.since
	b.mu.Unlock()
	if b.guest && time.Since(since) > b.pace.notice {
		switch state {
		case linkBusy, linkUnreachable, linkOffline, linkFailed, linkDenied:
			state = linkWaiting // nobody has tried since, so try again
		}
	}
	if since.After(asked) && state != linkWaiting {
		return state
	}
	switch server {
	case linkBusy, linkMonth, linkOffline:
		return server
	case linkReady:
		if b.guest || state != linkOffline {
			return server
		}
	case linkWaiting:
		if state == linkReady {
			return server
		}
	}
	return state
}

func (c *Client) syncBridges(l login, s *Screen, asked time.Time) {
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
				s.setLink(i.ID, linkOffline)
				continue
			}
		}
		keep[i.ID] = true
		if c.streams[i.ID] == nil {
			parent := context.Background()
			var ready func() bool
			if w := c.lan.world; w != nil && dest != "" && i.Room.Session == w.room.Session {
				parent, ready = w.ctx, w.check
			}
			ctx, cancel := context.WithCancel(parent)
			b := &bridge{cancel: cancel, guest: dest == "", pace: normalPace, localReady: ready}
			if e := b.open(i.Room.Game, dest); e != nil {
				b.close()
				s.bridgeProblem(n, "The game connection is busy on this PC. Close other games and retry.")
				continue
			}
			c.streams[i.ID] = b
			b.start(ctx, l, i.ID, dest)
		}
		b := c.streams[i.ID]
		if len(b.ports) > 0 && dest == "" {
			s.Invites[n].Room.Address = b.ports[0].sock.LocalAddr().String()
		}
		if b.listener != nil {
			s.Invites[n].Room.Address = b.listener.Addr().String()
		}
		s.setLink(i.ID, b.link(i.Link, asked))
	}
	for id, b := range c.streams {
		if !keep[id] {
			b.close()
			delete(c.streams, id)
		}
	}
}
func (s *Screen) setLink(id, state string) {
	if s.Links == nil {
		s.Links = map[string]string{}
	}
	s.Links[id] = state
}

// open claims the local ports a guest's game will use.
func (b *bridge) open(game, dest string) (e error) {
	if udpGame(game) {
		return b.openPorts(game, dest)
	}
	if b.guest {
		b.listener, e = net.Listen("tcp4", "127.0.0.1:0")
	}
	return e
}
func (b *bridge) start(ctx context.Context, l login, id, dest string) {
	b.set(linkConnecting)
	if b.guest {
		b.set(linkWaiting) // nothing to do until the player joins
	}
	if len(b.ports) == 0 {
		b.wg.Go(func() { b.run(ctx, l, id, dest) })
		return
	}
	b.queue = make(chan datagram, maxQueued)
	for idx, p := range b.ports {
		b.wg.Go(func() { b.pump(ctx, byte(idx), p) })
	}
	b.wg.Go(func() { b.forwardUDP(ctx, l, id) })
}
func (b *bridge) redial() retry {
	r := retry{first: b.pace.first, most: b.pace.most}
	if b.guest {
		r.most = min(r.most, guestRetry)
	}
	return r
}

// stream opens this side of an accepted invite. Without a connection it returns
// the state to show. explains is true for a service that gives reasons: it also
// checks for a free place before it says yes.
func (l login) stream(ctx context.Context, id string) (_ net.Conn, explains bool, refused string) {
	remote, e := l.dial(ctx)
	if errors.Is(e, errIdentity) {
		return nil, false, linkDenied
	}
	if e != nil {
		return nil, false, linkUnreachable
	}
	stop := context.AfterFunc(ctx, func() { remote.Close() })
	defer stop()
	remote.SetDeadline(time.Now().Add(8 * time.Second))
	var raw json.RawMessage
	if e = frame(remote, packet{l.Token, Request{Op: "stream", ID: id, Reasons: true}}); e == nil {
		e = read(remote, &raw, 256)
	}
	if e == nil {
		var ok bool
		if ok, explains, refused = streamAnswer(raw); ok {
			remote.SetDeadline(time.Time{})
			return remote, explains, ""
		}
	} else if refused = linkUnreachable; e == io.EOF || e == denied {
		// An older service hangs up without a word when it refuses.
		refused = linkFailed
	}
	remote.Close()
	return nil, explains, refused
}

// streamAnswer reads a bare boolean from an older service, or a streamReply.
func streamAnswer(raw []byte) (ok, explains bool, refused string) {
	if json.Unmarshal(raw, &ok) == nil && string(raw) != "null" {
		if !ok {
			refused = linkFailed
		}
		return ok, false, refused
	}
	var reply streamReply
	if json.Unmarshal(raw, &reply) != nil {
		return false, true, linkFailed
	}
	if reply.OK {
		return true, true, ""
	}
	switch reply.Reason {
	case linkBusy, linkMonth, linkOffline, linkEnded:
		return false, true, reply.Reason
	}
	return false, true, linkFailed
}

// unpaired explains a relay connection that closed before the friend's side
// sent anything. It returns whether to treat that as a failure.
func (b *bridge) unpaired(opened time.Time, explains bool) bool {
	waited := time.Since(opened) >= b.pace.patience
	switch {
	case !b.guest && waited:
		return false // nobody came yet. Stay ready for them.
	case !b.guest:
		b.relayed(linkConnecting)
	case waited || explains:
		b.set(linkOffline)
	default:
		b.set(linkFailed) // an older service gives no reason
	}
	return true
}

// ended clears "Connected" after a session that worked.
func (b *bridge) ended() {
	if b.guest {
		b.set(linkWaiting)
	} else {
		b.set(linkConnecting)
	}
}

func (b *bridge) run(ctx context.Context, l login, id, dest string) {
	again := b.redial()
	for ctx.Err() == nil {
		var local net.Conn
		var e error
		if b.listener != nil {
			local, e = b.listener.Accept()
			if e != nil {
				return
			}
		}
		failed := b.connectGame(ctx, l, id, dest, local)
		if !pause(ctx, again.next(failed)) {
			return
		}
	}
}

// connectGame carries one TCP connection. It returns true if it never worked.
func (b *bridge) connectGame(ctx context.Context, l login, id, dest string, local net.Conn) bool {
	if local != nil {
		defer local.Close()
	}
	b.dialling()
	remote, explains, refused := l.stream(ctx, id)
	if remote == nil {
		b.refused(refused)
		return true
	}
	defer remote.Close()
	stop := context.AfterFunc(ctx, func() { remote.Close() })
	defer stop()
	opened := time.Now()
	b.relayed(linkWaiting)
	if local == nil {
		remote.SetDeadline(opened.Add(35 * time.Second))
		var first [1]byte
		if _, e := io.ReadFull(remote, first[:]); e != nil {
			return b.unpaired(opened, explains)
		}
		d := net.Dialer{Timeout: 3 * time.Second}
		var e error
		local, e = d.DialContext(ctx, "tcp4", dest)
		if e != nil {
			b.set(linkOffline)
			return true
		}
		defer local.Close()
		// Recheck after dial, before handing any guest data to a reused port.
		if ctx.Err() != nil || b.localReady != nil && !b.localReady() {
			return true
		}
		if _, e = local.Write(first[:]); e != nil {
			b.set(linkOffline)
			return true
		}
		b.set(linkReady)
		remote.SetDeadline(time.Time{})
	}
	var heard atomic.Bool
	heard.Store(!b.guest)
	done := make(chan bool, 2) // whether the relay side ended it
	go func() {
		var first [1]byte
		if b.guest {
			if _, e := io.ReadFull(remote, first[:]); e != nil {
				done <- true
				return
			}
			heard.Store(true)
			b.set(linkReady)
			if _, e := local.Write(first[:]); e != nil {
				done <- false
				return
			}
		}
		io.Copy(local, remote)
		done <- true
	}()
	go func() {
		buf := make([]byte, 32*1024)
		for {
			n, e := local.Read(buf)
			if n > 0 {
				if _, e := remote.Write(buf[:n]); e != nil {
					done <- true
					return
				}
			}
			if e != nil {
				done <- false
				return
			}
		}
	}()
	relayEnded := false
	select {
	case <-ctx.Done():
		return false
	case relayEnded = <-done:
	}
	if relayEnded && !heard.Load() {
		return b.unpaired(opened, explains)
	}
	b.ended()
	return false
}
