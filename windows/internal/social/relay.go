// Package social joins authenticated streams of friends who share an invite.
package social

import (
	"context"
	"errors"
	"net"
	"sync"
	"time"
)

const (
	pairTimeout  = 25 * time.Second
	writeTimeout = 30 * time.Second
	maxPairs     = 256       // waiting and active invites combined
	maxPending   = 64 * 1024 // bytes held per side before the peer arrives
	copyBuffer   = 32 * 1024
)

var (
	ErrInvalid     = errors.New("social: missing invite ID or connection")
	ErrDuplicate   = errors.New("social: role already connected for invite")
	ErrFull        = errors.New("social: relay is full")
	ErrPairTimeout = errors.New("social: peer did not connect in time")
	ErrRevoked     = errors.New("social: invite closed")
)

// Relay pairs one host with one guest per invite. Its zero value is ready to
// use. A Relay must not be copied after first use.
type Relay struct {
	mu    sync.Mutex
	pairs map[string]*pair
	limit int
}

// pair is one session. Index 0 is the host and index 1 is the guest.
type pair struct {
	id         string
	relay      *Relay
	lastPacket time.Time     // protected by Relay.mu
	owners     [2]string     // authenticated names, protected by Relay.mu
	conns      [2]net.Conn   // guarded by Relay.mu until ready is closed
	ready      chan struct{} // closed once both sides are present
	done       chan struct{} // closed once the session has ended
	ended      bool          // guarded by Relay.mu
	err        error         // set before done is closed
	out        [2]outbound   // data read from each side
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
	return r.pair(ctx, inviteID, host, conn, "")
}

func (r *Relay) pair(ctx context.Context, inviteID string, host bool, conn net.Conn, owner string) error {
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
	p, err := r.join(inviteID, side, conn, owner)
	if err != nil {
		return err
	}

	var wg sync.WaitGroup
	wg.Go(func() {
		p.read(side, conn)
		r.end(p, nil)
	})
	// Early data must be delivered even if this side sends nothing more.
	wg.Go(func() {
		select {
		case <-p.ready:
			if p.forward(side, nil) != nil {
				r.end(p, nil)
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
	if p.ended || (!p.active(now) && r.fullLocked(p.owners[0], p.owners[1])) {
		return false
	}
	p.lastPacket = now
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

func (r *Relay) join(id string, side int, conn net.Conn, owner string) (*pair, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	p := r.pairs[id]
	if p != nil && p.conns[side] != nil {
		return nil, ErrDuplicate
	}
	if r.limit > 0 {
		// Count waiting sockets separately so stalled downloads leave
		// enough connections for chat and login.
		waiting, personal := 0, 0
		now := time.Now()
		for _, q := range r.pairs {
			if q.active(now) {
				continue
			}
			for _, name := range q.owners {
				if name != "" {
					waiting++
				}
				if name == owner {
					personal++
				}
			}
		}
		if owner == "" || waiting >= publicWaiting || personal >= publicAccountWaiting || p != nil && r.fullLocked(owner, p.owners[1-side]) {
			return nil, ErrFull
		}
	}
	if p == nil {
		if len(r.pairs) >= maxPairs {
			return nil, ErrFull
		}
		if r.pairs == nil {
			r.pairs = make(map[string]*pair)
		}
		p = &pair{id: id, relay: r, ready: make(chan struct{}), done: make(chan struct{})}
		r.pairs[id] = p
	}
	p.owners[side] = owner
	p.conns[side] = conn
	if p.conns[1-side] != nil {
		close(p.ready)
	}
	return p, nil
}

// expire ends p only if its peer still has not arrived.
func (r *Relay) expire(p *pair) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if p.conns[0] == nil || p.conns[1] == nil {
		r.endLocked(p, ErrPairTimeout)
	}
}

func (r *Relay) end(p *pair, err error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.endLocked(p, err)
}

// endLocked releases the slot before signalling, so a reconnect prompted by a
// closed socket never collides with the old session.
func (r *Relay) endLocked(p *pair, err error) {
	if p.ended {
		return
	}
	p.ended = true
	p.err = err
	delete(r.pairs, p.id)
	close(p.done)
}

// read relays src until it fails. It starts before the peer arrives so that a
// disconnect while waiting frees the slot immediately.
func (p *pair) read(side int, src net.Conn) {
	buf := make([]byte, copyBuffer)
	for {
		n, err := src.Read(buf)
		if n > 0 && p.forward(side, buf[:n]) != nil {
			return
		}
		if err != nil {
			select {
			case <-p.ready:
				p.forward(side, nil) // flush early data before ending
			default:
			}
			return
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
		if err := write(dst, o.pending); err != nil {
			return err
		}
		o.pending = nil
	}
	if len(b) > 0 {
		return write(dst, b)
	}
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
