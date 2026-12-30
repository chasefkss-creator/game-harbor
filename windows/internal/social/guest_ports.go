package social

import (
	"context"
	"encoding/binary"
	"fmt"
	"io"
	"math/rand/v2"
	"net"
	"net/http"
	"net/netip"
	"sync"
	"sync/atomic"
	"time"
)

// No hostname is available in these game protocols. A private pilot operator
// explicitly reserves 16 adjacent pairs. Never offer an arbitrary destination.
const guestPairs = 16

func directGame(game string) bool { return game == "Terraria" || udpGame(game) }

type guestPorts struct {
	ip    netip.Addr
	first int
	mu    sync.Mutex
	next  [guestPairs]time.Time
	owner [guestPairs]string // last mapped share, see acquireMapped
	page  *joinPage
}
type guestLease struct {
	tcp      net.Listener
	udp      []*net.UDPConn
	address  string
	mu       sync.Mutex
	approved map[netip.Addr]bool
	peers    map[netip.AddrPort]*udpPeer

	// Mapped shares only. tcps and udp are then indexed by mapping, with nil
	// for the other protocol.
	maps    []GuestMapping
	tcps    []net.Listener
	page    *joinPage
	token   string
	confirm bool
}

func (l *guestLease) close() {
	if l.tcp != nil {
		l.tcp.Close()
	}
	for _, u := range l.udp {
		if u != nil {
			u.Close()
		}
	}
	l.closeMapped()
}

// acquire tries only the given pairs, or all of them.
func (g *guestPorts) acquire(game string, pairs ...int) (*guestLease, error) {
	g.mu.Lock()
	defer g.mu.Unlock()
	if len(pairs) == 0 {
		pairs = rand.Perm(guestPairs)
	}
	for _, i := range pairs {
		if time.Now().Before(g.next[i]) {
			continue
		}
		port := g.first + 2*i
		addr := netip.AddrPortFrom(g.ip, uint16(port)).String()
		tcp, e := net.Listen("tcp4", addr)
		if e != nil {
			continue
		}
		l := &guestLease{tcp: tcp, address: addr, approved: map[netip.Addr]bool{}, peers: map[netip.AddrPort]*udpPeer{}}
		count := 0
		if game == "Palworld" {
			count = 1
		} else if game == "Project Zomboid" {
			count = 2
		}
		for j := 0; j < count; j++ {
			u, e := net.ListenUDP("udp4", &net.UDPAddr{IP: g.ip.AsSlice(), Port: port + j})
			if e != nil {
				break
			}
			l.udp = append(l.udp, u)
		}
		if len(l.udp) != count {
			l.close()
			continue
		}
		g.next[i], g.owner[i] = time.Now().Add(mcLifetime), ""
		return l, nil
	}
	return nil, errPortsAll
}

// startGuest reserves a relay pair before any data is accepted from the player.
// The caller owns conn until admission. The relay closes it afterwards.
func (s *Service) startGuest(name string, c net.Conn) bool {
	return s.startGuestCall(name, c, guestCall{})
}
func (s *Service) startGuestCall(name string, c net.Conn, call guestCall) bool {
	h, g := s.hub, s.gate
	h.mu.Lock()
	defer h.mu.Unlock()
	m := g.hosts[name]
	_, minecraft := c.(*mcSocket)
	if m == nil || m.direct == minecraft || !m.valid(h) || m.sockets >= m.limit || len(m.requests) == cap(m.requests) {
		return false
	}
	if sock, ok := c.(*mcSocket); ok {
		if pc, ok := sock.Conn.(*publicConn); ok {
			pc.setRelayAccount(m.device.Owner)
		}
	}
	id := "mc-" + secret()
	place, e := h.relay.reserve(id, 1, c, m.device.Owner, m.device.Owner, false)
	if e != nil {
		h.relay.CloseInvite(id)
		return false
	}
	m.sockets++
	g.pending[id] = m
	call.ID = id
	m.requests <- call
	c.SetDeadline(time.Time{})
	s.wg.Go(func() {
		h.relay.serve(m.ctx, place, 1, c)
		h.mu.Lock()
		m.sockets--
		delete(g.pending, id)
		h.mu.Unlock()
		h.relay.CloseInvite(id)
	})
	return true
}

func (l *guestLease) serve(ctx context.Context, s *Service, name string) {
	defer l.close()
	stop := context.AfterFunc(ctx, l.close)
	defer stop()
	if l.maps != nil {
		l.serveMapped(ctx, s, name)
		return
	}
	if len(l.udp) == 0 {
		for {
			c, e := l.tcp.Accept()
			if e != nil {
				return
			}
			if !s.startGuest(name, c) {
				c.Close()
			}
		}
	}
	for idx, sock := range l.udp {
		s.wg.Go(func() { l.readPackets(ctx, s, name, byte(idx), sock) })
	}
	// Confirm the guest's source IP over TCP before sending UDP replies.
	// No account, cookies, password, forwarded headers or host-selected URLs.
	server := http.Server{Handler: l, ReadTimeout: 4 * time.Second, WriteTimeout: 4 * time.Second, MaxHeaderBytes: 4096}
	server.SetKeepAlivesEnabled(false)
	defer server.Close()
	server.Serve(l.tcp)
}

func (l *guestLease) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Content-Security-Policy", "default-src 'none'; frame-ancestors 'none'; form-action 'self'")
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	peer, err := netip.ParseAddrPort(r.RemoteAddr)
	if err != nil || r.Host != l.address || r.URL.Path != "/join" {
		http.NotFound(w, r)
		return
	}
	const title = "<!doctype html><meta name=viewport content='width=device-width,initial-scale=1'><title>Game Harbor</title><h1>Game Harbor</h1>"
	if r.Method == "GET" {
		io.WriteString(w, title+"<p>Allow devices on this internet address to connect to this game until sharing stops. Use the same network as your gaming PC.</p><form method=post><button>Allow game connection</button></form>")
		return
	}
	if r.Method != "POST" || r.Header.Get("Origin") != "http://"+l.address {
		http.Error(w, "Open the invitation in your browser.", 403)
		return
	}
	l.mu.Lock()
	if len(l.approved) >= 16 && !l.approved[peer.Addr()] {
		l.mu.Unlock()
		http.Error(w, "Game full", 503)
		return
	}
	l.approved[peer.Addr()] = true
	l.mu.Unlock()
	fmt.Fprintf(w, "%s<p>Ready. Open your game and connect to <strong>%s</strong>. You can close this tab.</p>", title, l.address)
}

type udpPeer struct {
	conn  net.Conn
	queue chan []byte
	held  atomic.Int64 // bytes in queue
}

// One largest packet always fits. 48 full queues stay under 7 MB.
const maxPeerBytes = 128 << 10

func (l *guestLease) readPackets(ctx context.Context, s *Service, name string, index byte, u *net.UDPConn) {
	var data [65507]byte
	for {
		n, addr, err := u.ReadFromUDPAddrPort(data[:])
		if err != nil {
			return
		}
		if n == 0 || addr.Port() < 1024 {
			continue
		}
		l.mu.Lock()
		if !l.approved[addr.Addr()] {
			l.mu.Unlock()
			continue
		}
		p := l.peers[addr]
		if p == nil {
			a, b := net.Pipe()
			if !s.startGuestCall(name, a, guestCall{Map: int(index), UDP: true}) {
				a.Close()
				b.Close()
				l.mu.Unlock()
				continue
			}
			p = &udpPeer{conn: b, queue: make(chan []byte, 32)}
			l.peers[addr] = p
			s.wg.Go(func() { l.runPeer(ctx, addr, p) })
		}
		l.mu.Unlock()
		if len(p.queue) == cap(p.queue) || p.held.Load()+int64(n+3) > maxPeerBytes {
			continue
		}
		frame := make([]byte, n+3)
		frame[0] = index
		binary.BigEndian.PutUint16(frame[1:3], uint16(n))
		copy(frame[3:], data[:n])
		p.held.Add(int64(len(frame)))
		select {
		case p.queue <- frame:
		default:
			p.held.Add(-int64(len(frame)))
		}
	}
}
func (l *guestLease) runPeer(parent context.Context, addr netip.AddrPort, p *udpPeer) {
	ctx, cancel := context.WithCancel(parent)
	defer func() { l.mu.Lock(); delete(l.peers, addr); l.mu.Unlock() }()
	var wg sync.WaitGroup
	wg.Go(func() {
		defer p.conn.Close()
		idle := time.NewTimer(90 * time.Second)
		defer idle.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-idle.C:
				return
			case b := <-p.queue:
				p.held.Add(-int64(len(b)))
				idle.Reset(90 * time.Second)
				p.conn.SetWriteDeadline(time.Now().Add(5 * time.Second))
				if _, e := p.conn.Write(b); e != nil {
					return
				}
			}
		}
	})
	defer func() { cancel(); p.conn.Close(); wg.Wait() }()
	var hdr [3]byte
	var buf [65507]byte
	for {
		if _, e := io.ReadFull(p.conn, hdr[:]); e != nil {
			return
		}
		n := int(binary.BigEndian.Uint16(hdr[1:]))
		if n > len(buf) || int(hdr[0]) >= len(l.udp) || l.udp[hdr[0]] == nil {
			return
		}
		if _, e := io.ReadFull(p.conn, buf[:n]); e != nil {
			return
		}
		if _, e := l.udp[hdr[0]].WriteToUDPAddrPort(buf[:n], addr); e != nil {
			return
		}
	}
}
