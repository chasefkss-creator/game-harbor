// Package social joins authenticated streams of friends who share an invite.
package social

import (
	"context"
	"errors"
	"io"
	"net"
	"sync"
	"sync/atomic"
	"time"
)

const (
	pairTimeout  = 25 * time.Second
	writeTimeout = 30 * time.Second
	maxPairs     = 256       // waiting and active invites combined
	maxPending   = 64 * 1024 // bytes held per side before the peer arrives
	copyBuffer   = 32 * 1024
	unusedPair   = 30 * time.Second // a joining game sends data long before this
)

var (
	ErrInvalid     = errors.New("social: missing invite ID or connection")
	ErrDuplicate   = errors.New("social: role already connected for invite")
	ErrFull        = errors.New("social: relay is full")
	ErrPairTimeout = errors.New("social: peer did not connect in time")
	ErrRevoked     = errors.New("social: invite closed")
	errDisplaced   = errors.New("social: place given to a player who is joining")
	errSilent      = errors.New("social: host left without an answer")
)

// Relay pairs one host with one guest per invite. Its zero value is ready to
// use. A Relay must not be copied after first use.
type Relay struct {
	mu       sync.Mutex
	pairs    map[string]*pair
	limit    int
	failures map[string]string // latest failure per open invite, a link state
	stats    *publicStats      // nil for private communities
}

// pair is one session. Index 0 is the host and index 1 is the guest.
type pair struct {
	id         string
	relay      *Relay
	lastPacket time.Time     // protected by Relay.mu
	owners     [2]string     // authenticated names, protected by Relay.mu
	conns      [2]net.Conn   // guarded by Relay.mu until ready is closed
	since      [2]time.Time  // when each side took its place, guarded by Relay.mu
	told       [2]bool       // side knows it was admitted, guarded by Relay.mu
	ready      chan struct{} // closed once both sides are present and told
	done       chan struct{} // closed once the session has ended
	ended      bool          // guarded by Relay.mu
	err        error         // set before done is closed
	out        [2]outbound   // data read from each side
	sent       [2]atomic.Int64
}

type outbound struct {
	mu      sync.Mutex
	pending []byte
}

// Pair takes ownership of conn, waits for the opposite role on inviteID, and
// relays until the session ends. conn is always closed when Pair returns.
//
// A disconnect by either side ends the session for both and returns nil. The
// slot is released before the connections close, so both may reconnect at once.
//
// The caller must already have authenticated conn and authorized its role.
func (r *Relay) Pair(ctx context.Context, inviteID string, host bool, conn net.Conn) error {
	if conn == nil {
		return ErrInvalid
	}
	defer conn.Close()
	if inviteID == "" {
		return ErrInvalid
	}
	if err := ctx.Err(); err != nil {
		return err
	}

	side := 1
	if host {
		side = 0
	}
	p, err := r.join(inviteID, side, conn, "")
	if err != nil {
		return err
	}
	return r.serve(ctx, p, side, conn)
}

// serve relays for a side that holds a place from reserve and has been told so.
// Nothing reaches conn before serve is called. It closes conn on return.
func (r *Relay) serve(ctx context.Context, p *pair, side int, conn net.Conn) error {
	defer conn.Close()
	r.confirm(p, side)

	var wg sync.WaitGroup
	wg.Go(func() {
		r.end(p, p.read(side, conn))
	})
	// Early data must be delivered even if this side sends nothing more.
	wg.Go(func() {
		select {
		case <-p.ready:
			if err := p.forward(side, nil); err != nil {
				r.end(p, err)
			}
		case <-p.done:
		}
	})

	timer := time.NewTimer(pairTimeout)
	defer timer.Stop()
	var ctxErr error
	select {
	case <-p.ready:
	case <-p.done:
	case <-ctx.Done():
	case <-timer.C:
		r.expire(p)
	}
	select {
	case <-p.done:
	case <-ctx.Done():
		ctxErr = ctx.Err()
		r.end(p, nil)
	}

	// Each side closes its own connection, which also unblocks the peer's
	// writes to it.
	conn.Close()
	wg.Wait()
	if ctxErr != nil {
		return ctxErr
	}
	return p.err
}

// CloseInvite ends the waiting or active session for inviteID, if any. It
// signals the owning Pair calls, which then close their sockets.
//
// It does not block future calls to Pair: revoke authorization first, so that
// no new connection for the invite is admitted afterwards.
func (r *Relay) CloseInvite(inviteID string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if p := r.pairs[inviteID]; p != nil {
		r.endLocked(p, ErrRevoked)
	}
	delete(r.failures, inviteID)
}

// UDP clients open both sockets at invite acceptance, before the game
// sends anything. An idle bridge consumes waiting capacity, not a game slot.
func (p *pair) active(now time.Time) bool {
	return p.conns[0] != nil && p.conns[1] != nil && (p.relay.limit == 0 || now.Sub(p.lastPacket) < 2*time.Minute)
}

func (p *pair) admitPacket() bool {
	r := p.relay
	if r.limit == 0 {
		return true
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	now := time.Now()
	was := p.active(now)
	if p.ended || !was && r.fullLocked(p.owners[0], p.owners[1]) {
		return false
	}
	p.lastPacket = now
	if !was {
		r.sampleLocked(now)
	}
	return true
}

func (r *Relay) connected(id string) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	p := r.pairs[id]
	return p != nil && p.active(time.Now())
}

// Admission at invitation acceptance gives an early, actionable message.
// A second check under the lock when pairing enforces the limit under races.
func (r *Relay) full(a, b string) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.fullLocked(a, b)
}
func (r *Relay) fullLocked(a, b string) bool {
	if r.limit == 0 {
		return false
	}
	count, first, second := 0, 0, 0
	now := time.Now()
	for _, p := range r.pairs {
		if !p.active(now) {
			continue
		}
		count++
		if p.owners[0] == a || p.owners[1] == a {
			first++
		}
		if p.owners[0] == b || p.owners[1] == b {
			second++
		}
	}
	return count >= r.limit || first >= publicAccountPairs || second >= publicAccountPairs
}

// tally counts connections. A pair that has gone quiet counts as waiting.
type tally struct{ active, waiting, personal, sockets int }

func (r *Relay) tallyLocked(now time.Time, owner string) tally {
	var n tally
	for _, p := range r.pairs {
		active := p.active(now)
		if active {
			n.active++
		}
		for side, c := range p.conns {
			if c == nil {
				continue
			}
			n.sockets++
			if active {
				continue
			}
			n.waiting++
			if p.owners[side] == owner {
				n.personal++
			}
		}
	}
	return n
}

func (r *Relay) sampleLocked(now time.Time) {
	if r.stats != nil {
		n := r.tallyLocked(now, "")
		r.stats.peak(now, n.active, n.waiting)
	}
}

// sample carries long sessions into the next day's peaks.
func (r *Relay) sample(now time.Time) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.sampleLocked(now)
}

// roomLocked decides whether owner may take a place. p is the waiting pair it
// would complete, or nil. Completing a pair ignores the waiting limits. A guest
// whose game is already connecting (join) may displace the longest-waiting host
// that has no guest, but only if that frees the limit in its way. After those
// come pairs that no game has ever used: Preview 15 and older open both sides
// of a UDP invite at once. A pair that carried a packet is never displaced.
func (r *Relay) roomLocked(p *pair, owner, peer string, join bool) (victim *pair, ok bool) {
	if owner == "" {
		return nil, false
	}
	now := time.Now()
	n := r.tallyLocked(now, owner)
	full := r.fullLocked(owner, peer)
	if p != nil && full {
		return nil, false
	}
	personal := p == nil && n.personal >= publicAccountWaiting
	if !personal && (p != nil || n.waiting < publicWaiting) && n.sockets < publicRelaySockets {
		return nil, true
	}
	if !join || full {
		return nil, false
	}
	for _, q := range r.pairs {
		if q == p || q.conns[0] == nil || personal && q.owners[0] != owner && q.owners[1] != owner {
			continue
		}
		if q.conns[1] != nil && !q.unused(now) {
			continue
		}
		if victim == nil || q.idler(victim) {
			victim = q
		}
	}
	return victim, victim != nil
}

// unused reports a pair that had time to start a game and never did.
func (p *pair) unused(now time.Time) bool {
	return p.lastPacket.IsZero() && now.Sub(p.since[0]) > unusedPair && now.Sub(p.since[1]) > unusedPair
}

// idler orders candidates: hosts alone first, then the longest wait.
func (p *pair) idler(q *pair) bool {
	if alone := p.conns[1] == nil; alone != (q.conns[1] == nil) {
		return alone
	}
	return p.since[0].Before(q.since[0])
}

// room reports whether a game joined by owner would be admitted right now.
func (r *Relay) room(owner string) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.limit == 0 {
		return true
	}
	if r.fullLocked(owner, owner) {
		return false
	}
	_, ok := r.roomLocked(nil, owner, owner, true)
	return ok
}

func (r *Relay) join(id string, side int, conn net.Conn, owner string) (*pair, error) {
	return r.reserve(id, side, conn, owner, "", false)
}

// reserve takes a place for one side without touching conn. The caller tells
// the client, then calls serve, or release if the client could not be told.
func (r *Relay) reserve(id string, side int, conn net.Conn, owner, peer string, join bool) (*pair, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	p := r.pairs[id]
	if p != nil && p.conns[side] != nil {
		return nil, ErrDuplicate
	}
	if p != nil {
		peer = p.owners[1-side]
	}
	if r.limit > 0 {
		victim, ok := r.roomLocked(p, owner, peer, join)
		if !ok {
			// An idle app without a place is no problem while a player who
			// joins would still get one, so do not call that busy.
			if join || r.fullLocked(owner, peer) {
				r.failLocked(id, linkBusy)
			} else if r.failures[id] == linkBusy {
				delete(r.failures, id)
			}
			return nil, ErrFull
		}
		if victim != nil {
			r.stats.refuse(statDisplaced)
			r.endLocked(victim, errDisplaced)
		}
	}
	if p == nil {
		if len(r.pairs) >= maxPairs {
			r.failLocked(id, linkBusy)
			return nil, ErrFull
		}
		if r.pairs == nil {
			r.pairs = make(map[string]*pair)
		}
		p = &pair{id: id, relay: r, ready: make(chan struct{}), done: make(chan struct{})}
		r.pairs[id] = p
	}
	now := time.Now()
	p.owners[side] = owner
	p.conns[side] = conn
	p.since[side] = now
	r.sampleLocked(now)
	return p, nil
}

// confirm records that side was told it is admitted. Data flows once both were.
func (r *Relay) confirm(p *pair, side int) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if p.ended {
		return
	}
	delete(r.failures, p.id)
	p.told[side] = true
	if p.told[1-side] {
		close(p.ready)
		r.stats.note(time.Now(), func(d *publicDay) { d.Completed++ })
	}
}

// release gives back a place whose client could not be told. A peer that is
// still within its own waiting time keeps waiting.
func (r *Relay) release(p *pair, side int) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if p.ended {
		return
	}
	if p.conns[1-side] == nil {
		r.endLocked(p, nil)
	} else if time.Since(p.since[1-side]) >= pairTimeout {
		r.endLocked(p, ErrPairTimeout)
	} else {
		p.conns[side], p.owners[side] = nil, ""
	}
}

// fail remembers why the invite's latest attempt failed. The caller must know
// that the invite is open: CloseInvite is what forgets it.
func (r *Relay) fail(id, reason string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.failLocked(id, reason)
}
func (r *Relay) failLocked(id, reason string) {
	if r.failures == nil {
		r.failures = map[string]string{}
	}
	r.failures[id] = reason
}

// status describes one invite: both sides joined and data passed, the host's
// side is here, and the latest failure if nothing was admitted since.
func (r *Relay) status(id string) (ready, host bool, failure string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if p := r.pairs[id]; p != nil {
		ready = p.told[0] && p.told[1] && p.sent[0].Load()+p.sent[1].Load() > 0
		host = p.conns[0] != nil
	}
	return ready, host, r.failures[id]
}

// expire ends p only if its peer still has not arrived.
func (r *Relay) expire(p *pair) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if p.conns[0] == nil || p.conns[1] == nil {
		r.endLocked(p, ErrPairTimeout)
	}
}

// end finishes p. Only a relay limit is an error: anything else is one side
// leaving, which is how every session ends.
func (r *Relay) end(p *pair, err error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if err == errSilent && !p.ended {
		r.failLocked(p.id, linkOffline)
	}
	reason := limitReason(err)
	if reason == "" {
		err = nil
	} else if !p.ended {
		r.stats.refuse(reason)
	}
	r.endLocked(p, err)
}

func limitReason(err error) string {
	switch {
	case errors.Is(err, ErrFull):
		return linkBusy
	case errors.Is(err, publicLimit):
		return linkMonth
	}
	return ""
}

// endLocked releases the slot before signalling, so a reconnect prompted by a
// closed socket never collides with the old session.
func (r *Relay) endLocked(p *pair, err error) {
	if p.ended {
		return
	}
	p.ended = true
	p.err = err
	if reason := limitReason(err); reason != "" {
		r.failLocked(p.id, reason)
	}
	delete(r.pairs, p.id)
	close(p.done)
}

// read relays src until it fails. It starts before the peer arrives so that a
// disconnect while waiting frees the slot immediately.
// It returns a failed delivery, or errSilent when a guest's data reached the host
// and the host then hung up without a byte. That is how its app reports that the
// game did not answer. A guest leaving first ends the pair before that.
func (p *pair) read(side int, src net.Conn) error {
	buf := make([]byte, copyBuffer)
	for {
		n, err := src.Read(buf)
		if n > 0 {
			if err := p.forward(side, buf[:n]); err != nil {
				return err
			}
		}
		if err != nil {
			select {
			case <-p.ready:
				if err := p.forward(side, nil); err != nil { // flush early data before ending
					return err
				}
				if side == 0 && err == io.EOF && p.sent[0].Load() == 0 && p.sent[1].Load() > 0 {
					return errSilent
				}
			default:
			}
			return nil
		}
	}
}

// forward sends pending data and then b to the peer. Before the peer arrives it
// buffers b, or blocks once the buffer is full.
func (p *pair) forward(side int, b []byte) error {
	o := &p.out[side]
	o.mu.Lock()
	defer o.mu.Unlock()

	select {
	case <-p.ready:
	default:
		if len(o.pending)+len(b) <= maxPending {
			o.pending = append(o.pending, b...)
			return nil
		}
		select {
		case <-p.ready:
		case <-p.done:
			return net.ErrClosed
		}
	}

	if (len(o.pending) > 0 || len(b) > 0) && !p.admitPacket() {
		return ErrFull
	}
	dst := p.conns[1-side]
	if len(o.pending) > 0 {
		if err := p.deliver(side, dst, o.pending); err != nil {
			return err
		}
		o.pending = nil
	}
	if len(b) > 0 {
		return p.deliver(side, dst, b)
	}
	return nil
}

func (p *pair) deliver(side int, dst net.Conn, b []byte) error {
	if err := write(dst, b); err != nil {
		return err
	}
	p.sent[side].Add(int64(len(b)))
	p.relay.stats.note(time.Now(), func(d *publicDay) { d.Bytes += int64(len(b)) })
	return nil
}

// write bounds each write so a vanished peer cannot hold a session open.
func write(dst net.Conn, b []byte) error {
	if err := dst.SetWriteDeadline(time.Now().Add(writeTimeout)); err != nil {
		return err
	}
	_, err := dst.Write(b)
	return err
}
