package social

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log"
	"math/rand/v2"
	"net"
	"net/http"
	"net/netip"
	"slices"
	"strings"
	"sync"
	"time"
)

// Mapped shares carry any set of up to four game ports. They use the same
// ports as the built-in games, minus the last one: it serves the network
// confirmation page, so that a game can have both TCP and UDP on a number.

// MappingSupport is advertised only by a private service with guest ports.
type MappingSupport struct {
	Max         int // ports in one share
	First, Last int // public ports. A same-number share must fit inside
}

// MappedShare answers guestMap.
type MappedShare struct {
	IP    string
	Ports []GuestMapping
	Page  string `json:",omitempty"` // http address where guests confirm their network, if any port is UDP
}

// guestCall asks the host's app for one stream. An empty ID keeps the
// connection alive. Every UDP packet also carries its own mapping ID.
type guestCall struct {
	ID  string `json:",omitempty"`
	Map int    `json:",omitempty"`
	UDP bool   `json:",omitempty"`
}

const (
	guestPlayers = 4 // complete players that fit in one share
	// Streams above mcConnections for all mapped shares together. With eight
	// shares this caps the relay at 48 game streams, 96 sockets, which leaves
	// room for the rest within a 256-file limit. Two Satisfactory-shaped
	// shares fit at once. The built-in games always keep their four each.
	extraStreams = 16
)

// guestBudget counts streams: each player may use every TCP port once, and one
// UDP source for all UDP ports.
func guestBudget(maps []GuestMapping) int {
	n, udp := 0, 0
	for _, m := range maps {
		if m.Proto == "tcp" {
			n++
		} else {
			udp = 1
		}
	}
	return guestPlayers * (n + udp)
}

func (g *minecraftGate) mappings() *MappingSupport {
	if g == nil || g.ports == nil || g.ports.page == nil {
		return nil
	}
	return &MappingSupport{maxMappings, g.ports.first, g.ports.first + 2*guestPairs - 2}
}

// roomLocked reports whether another share of this size fits. Callers hold Hub.mu.
func (g *minecraftGate) roomLocked(budget int) bool {
	extra := budget - mcConnections
	for _, m := range g.hosts {
		extra += m.limit - mcConnections
	}
	return budget <= mcConnections || extra <= extraStreams
}

func publicOffsets(maps []GuestMapping) (offsets []int, width int) {
	for n, m := range maps {
		if n > 0 && m.Port != maps[n-1].Port {
			width++
		}
		offsets = append(offsets, width)
	}
	return offsets, width + 1
}

// acquireMapped binds every port or none. Numbers keep their relation: the
// distinct local numbers, in order, become one block of public numbers. With
// same, the public numbers equal the local ones, or it fails.
//
// A cooling port is refused to everyone except a same-number share by its last
// owner, who could otherwise not restart a server for two hours.
//
// held pairs are reserved and never used. own is the caller's reserved pair, or
// -1: only a same-number share may use it, and its cooldown does not apply.
func (g *guestPorts) acquireMapped(maps []GuestMapping, same bool, owner string, held [guestPairs]bool, own int) (*guestLease, error) {
	if err := checkMappings(maps); err != nil {
		return nil, err
	}
	offsets, width := publicOffsets(maps)
	last := g.first + 2*guestPairs - 2 // the page has the one after it
	g.mu.Lock()
	defer g.mu.Unlock()
	try := func(ports []int) *guestLease {
		now := time.Now()
		for _, p := range ports {
			i := (p - g.first) / 2
			if same && i == own {
				continue
			}
			if held[i] || now.Before(g.next[i]) && !(same && g.owner[i] == owner) {
				return nil
			}
		}
		l := g.bind(maps, ports)
		if l == nil {
			return nil
		}
		for _, p := range ports {
			i := (p - g.first) / 2
			g.next[i], g.owner[i] = now.Add(mcLifetime), owner
		}
		return l
	}
	if same {
		var ports []int
		for _, m := range maps {
			if m.Port < g.first || m.Port > last {
				return nil, errors.New(sameNumberHelp(g.first, last))
			}
			ports = append(ports, m.Port)
		}
		if l := try(ports); l != nil {
			return l, nil
		}
		return nil, fmt.Errorf("These port numbers are reserved or were used recently. Choose others between %d and %d in the server’s settings.", g.first, last)
	}
	for _, i := range rand.Perm(guestPairs) {
		first := g.first + 2*i
		if first+width-1 > last {
			continue
		}
		var ports []int
		for _, o := range offsets {
			ports = append(ports, first+o)
		}
		if l := try(ports); l != nil {
			return l, nil
		}
	}
	return nil, errors.New("All guest ports are busy or cooling down. Try again later.")
}

func sameNumberHelp(first, last int) string {
	return fmt.Sprintf("This game needs the same port numbers for guests. This community can only use %d to %d. Change the server’s ports to numbers in that range, restart it and find servers again.", first, last)
}

func (g *guestPorts) bind(maps []GuestMapping, ports []int) *guestLease {
	l := &guestLease{approved: map[netip.Addr]bool{}, peers: map[netip.AddrPort]*udpPeer{}, page: g.page,
		maps: slices.Clone(maps), tcps: make([]net.Listener, len(maps)), udp: make([]*net.UDPConn, len(maps))}
	for n, m := range maps {
		var err error
		addr := netip.AddrPortFrom(g.ip, uint16(ports[n]))
		if m.Proto == "tcp" {
			l.tcps[n], err = net.Listen("tcp4", addr.String())
			if err != nil {
				l.tcps[n] = nil
			}
		} else {
			l.udp[n], err = net.ListenUDP("udp4", net.UDPAddrFromAddrPort(addr))
			l.confirm = true
		}
		if err != nil {
			l.close()
			return nil
		}
		l.maps[n].Public = ports[n]
	}
	if l.confirm {
		l.token = secret()
		g.page.add(l)
	}
	return l
}

func (l *guestLease) closeMapped() {
	for _, t := range l.tcps {
		if t != nil {
			t.Close()
		}
	}
	if l.token != "" {
		l.page.remove(l.token)
	}
}

func (l *guestLease) answer(ip netip.Addr) View {
	m := &MappedShare{IP: ip.String(), Ports: l.maps}
	if l.confirm {
		m.Page = "http://" + l.page.address + joinPath + l.token
	}
	return View{Mapped: m}
}

func (l *guestLease) allowed(ip netip.Addr) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.approved[ip.Unmap()]
}

// approve records one internet address. The limit keeps a leaked link from
// filling memory.
func (l *guestLease) approve(ip netip.Addr) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	if len(l.approved) >= 16 && !l.approved[ip] {
		return false
	}
	l.approved[ip] = true
	return true
}

func (l *guestLease) serveMapped(ctx context.Context, s *Service, name string) {
	defer l.close()
	stop := context.AfterFunc(ctx, l.close)
	defer stop()
	for idx := range l.maps {
		if u := l.udp[idx]; u != nil {
			s.wg.Go(func() { l.readPackets(ctx, s, name, byte(idx), u) })
		}
		if t := l.tcps[idx]; t != nil {
			s.wg.Go(func() { l.acceptMapped(ctx, s, name, idx, t) })
		}
	}
	<-ctx.Done()
}

// When a share has a confirmation page, its TCP ports wait for it too. The
// guest opens the page anyway, and scanners cannot take players' places.
func (l *guestLease) acceptMapped(ctx context.Context, s *Service, name string, idx int, t net.Listener) {
	for {
		c, err := t.Accept()
		if err != nil {
			if ctx.Err() != nil || errors.Is(err, net.ErrClosed) || !pause(ctx, 100*time.Millisecond) {
				return
			}
			continue // running out of files must not end the share
		}
		if l.confirm && !l.allowed(c.RemoteAddr().(*net.TCPAddr).AddrPort().Addr()) ||
			!s.startGuestCall(name, c, guestCall{Map: idx}) {
			c.Close()
		}
	}
}

const joinPath = "/join/"

// joinPage confirms guests' internet addresses for every mapped share. It is
// plain HTTP. The unguessable path is the only thing a guest needs, so anyone
// who can read their traffic can use it as well.
type joinPage struct {
	net.Listener
	address string
	mu      sync.Mutex
	leases  map[string]*guestLease
	seen    map[netip.Addr]*pageVisits
}
type pageVisits struct {
	count int
	until time.Time
}

const (
	pageRequests = 20 // per address and minute
	pageSources  = 1024
	pageSockets  = 16
)

func openJoinPage(ip netip.Addr, port int) (*joinPage, error) {
	address := netip.AddrPortFrom(ip, uint16(port)).String()
	ln, err := net.Listen("tcp4", address)
	if err != nil {
		return nil, fmt.Errorf("Guest ports must be free: %w", err)
	}
	return &joinPage{Listener: ln, address: address, leases: map[string]*guestLease{}, seen: map[netip.Addr]*pageVisits{}}, nil
}
func (p *joinPage) add(l *guestLease) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.leases[l.token] = l
}
func (p *joinPage) remove(token string) {
	p.mu.Lock()
	defer p.mu.Unlock()
	delete(p.leases, token)
}

// visit counts a request, right or wrong, against its address.
func (p *joinPage) visit(ip netip.Addr, now time.Time) bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	v := p.seen[ip]
	if v == nil || now.After(v.until) {
		if v == nil && len(p.seen) >= pageSources {
			for k, old := range p.seen {
				if now.After(old.until) {
					delete(p.seen, k)
				}
			}
			if len(p.seen) >= pageSources {
				return false
			}
		}
		v = &pageVisits{until: now.Add(time.Minute)}
		p.seen[ip] = v
	}
	v.count++
	return v.count <= pageRequests
}

func (p *joinPage) serve(ctx context.Context) {
	server := http.Server{Handler: p, ReadTimeout: 4 * time.Second, WriteTimeout: 4 * time.Second, MaxHeaderBytes: 4096, ErrorLog: log.New(io.Discard, "", 0)}
	server.SetKeepAlivesEnabled(false)
	stop := context.AfterFunc(ctx, func() { server.Close() })
	defer stop()
	defer p.Close()
	server.Serve(&pageDoor{Listener: p.Listener, slots: make(chan struct{}, pageSockets), sources: sourceLimit{open: map[string]int{}, max: 4}})
}

// pageDoor bounds open sockets. Browsers may hold a few without using them.
type pageDoor struct {
	net.Listener
	slots   chan struct{}
	sources sourceLimit
}
type pageConn struct {
	net.Conn
	leave func()
}

func (c *pageConn) Close() error { c.leave(); return c.Conn.Close() }

func (d *pageDoor) Accept() (net.Conn, error) {
	for {
		c, err := d.Listener.Accept()
		if err != nil {
			return nil, err
		}
		ip := c.RemoteAddr().(*net.TCPAddr).IP.String()
		if !d.sources.enter(ip) {
			c.Close()
			continue
		}
		select {
		case d.slots <- struct{}{}:
			return &pageConn{c, sync.OnceFunc(func() { <-d.slots; d.sources.leave(ip) })}, nil
		default:
			d.sources.leave(ip)
			c.Close()
		}
	}
}

func (p *joinPage) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	h := w.Header()
	h.Set("Cache-Control", "no-store")
	h.Set("Content-Security-Policy", "default-src 'none'; frame-ancestors 'none'; base-uri 'none'; form-action 'self'")
	h.Set("X-Content-Type-Options", "nosniff")
	h.Set("Referrer-Policy", "same-origin")
	h.Set("Content-Type", "text/html; charset=utf-8")
	peer, err := netip.ParseAddrPort(r.RemoteAddr)
	if err != nil || !p.visit(peer.Addr().Unmap(), time.Now()) {
		http.Error(w, "Wait a minute, then open the invitation again.", http.StatusTooManyRequests)
		return
	}
	token, ok := strings.CutPrefix(r.URL.Path, joinPath)
	p.mu.Lock()
	l := p.leases[token]
	p.mu.Unlock()
	if !ok || r.Host != p.address || l == nil {
		http.Error(w, "This invitation has ended. Ask the host for a new one.", http.StatusNotFound)
		return
	}
	const title = "<!doctype html><meta name=viewport content='width=device-width,initial-scale=1'><title>Game Harbor</title><h1>Game Harbor</h1>"
	switch {
	case r.Method == http.MethodGet:
		io.WriteString(w, title+"<p>Allow devices on this internet address to connect to this game until sharing stops. Use the same network as your gaming PC. No password is needed here. This page is not encrypted.</p><form method=post><button>Allow game connection</button></form>")
	case r.Method != http.MethodPost || len(r.Header.Values("Origin")) != 1 || r.Header.Get("Origin") != "http://"+p.address:
		http.Error(w, "Open the invitation in your browser.", http.StatusForbidden)
	case !l.approve(peer.Addr().Unmap()):
		http.Error(w, "Game full", http.StatusServiceUnavailable)
	default:
		var ports []string
		for _, m := range l.maps {
			ports = append(ports, fmt.Sprintf("%s %d", strings.ToUpper(m.Proto), m.Public))
		}
		ip, _, _ := strings.Cut(p.address, ":")
		fmt.Fprintf(w, "%s<p>Ready. Open your game and use the address in your invitation: <strong>%s</strong>, %s. You can close this tab.</p>", title, ip, strings.Join(ports, ", "))
	}
}
