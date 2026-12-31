package social

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"io"
	"net"
	"net/netip"
	"regexp"
	"strings"
	"time"
)

// The service owns an optional wildcard DNS suffix. Only the first Minecraft
// packet is inspected. Forward its exact wire representation (including FML).
type minecraftGate struct {
	net.Listener
	suffix, port string
	// Guarded by Hub.mu, like the device table.
	ports   *guestPorts
	hosts   map[string]*mcHost
	pending map[string]*mcHost
}
type mcHost struct {
	device   device
	key      string
	ctx      context.Context
	requests chan guestCall
	sockets  int
	direct   bool
	// permanent shares end when the owner gives up the name or port.
	permanent bool
	stop      context.CancelFunc
	limit     int // streams at once
	// pack is the mod list the host approved for this one address, or nil.
	pack *sharedPack
}

const mcLifetime = 2 * time.Hour
const mcConnections = 4

var mcDomain = regexp.MustCompile(`^([a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?\.)+[a-z]{2,63}$`)

func StartMinecraftService(root, bind, also, advertise string, public bool, gameBind, domain string) (*Service, error) {
	return StartGuestService(root, bind, also, advertise, public, gameBind, domain, 0)
}

func StartGuestService(root, bind, also, advertise string, public bool, gameBind, domain string, first int) (*Service, error) {
	var ports *guestPorts
	if first != 0 {
		ip, e := netip.ParseAddrPort(gameBind)
		if e != nil || public || !ip.Addr().Is4() || ip.Addr().IsUnspecified() || first < 1024 || first > 65536-2*guestPairs {
			return nil, errors.New("Guest ports require a private service, a specific Minecraft IPv4 bind and 32 dedicated ports above 1023.")
		}
		for _, address := range []string{gameBind, bind, also, advertise} {
			if address == "" {
				continue
			}
			endpoint, err := netip.ParseAddrPort(address)
			if err != nil || (address == advertise && endpoint.Addr() != ip.Addr()) || (advertise == "" && address == bind && endpoint.Addr() != ip.Addr()) {
				return nil, errors.New("Advertise the guest listener IPv4 address for this community.")
			}
			if port := int(endpoint.Port()); port >= first && port < first+2*guestPairs {
				return nil, errors.New("Reserve guest ports separately from service listeners.")
			}
		}
		ports = &guestPorts{first: first, ip: ip.Addr()}
	}
	if !mcDomain.MatchString(domain) || len(domain) > 180 || bind == "" || gameBind == "" {
		return nil, errors.New("Provide a Minecraft listener and a lowercase wildcard domain without the *. prefix.")
	}
	ln, err := net.Listen("tcp4", gameBind)
	if err != nil {
		return nil, err
	}
	if ports != nil {
		if ports.page, err = openJoinPage(ports.ip, first+2*guestPairs-1); err != nil {
			ln.Close()
			return nil, err
		}
	}
	_, port, _ := net.SplitHostPort(ln.Addr().String())
	gate := &minecraftGate{ln, domain, port, ports, make(map[string]*mcHost), make(map[string]*mcHost)}
	s, err := startWithGate(root, bind, also, advertise, public, gate)
	if err != nil {
		ln.Close()
		if ports != nil {
			ports.page.Close()
		}
	}
	return s, err
}

type mcSocket struct {
	net.Conn
	input io.Reader
}

func (c *mcSocket) Read(b []byte) (int, error) { return c.input.Read(b) }

func minecraftHello(c net.Conn) (string, net.Conn, error) {
	var raw bytes.Buffer
	src := io.TeeReader(c, &raw)
	var one [1]byte
	for i := 0; i < 2; i++ {
		if _, err := io.ReadFull(src, one[:]); err != nil {
			return "", nil, err
		}
		if one[0] < 128 {
			break
		}
	}
	n, k := binary.Uvarint(raw.Bytes())
	if k < 1 || n < 7 || n > 1024 {
		return "", nil, denied
	}
	if _, err := io.CopyN(&raw, c, int64(n)); err != nil {
		return "", nil, err
	}
	body := bytes.NewReader(raw.Bytes()[k:])
	packet, e := binary.ReadUvarint(body)
	if e != nil || packet != 0 {
		return "", nil, denied
	}
	protocol, e := binary.ReadUvarint(body)
	if e != nil || protocol > 0xffffffff {
		return "", nil, denied
	}
	size, e := binary.ReadUvarint(body)
	if e != nil || size > 255 || int(size)+3 != body.Len() {
		return "", nil, denied
	}
	addr := make([]byte, size)
	io.ReadFull(body, addr)
	body.Seek(2, io.SeekCurrent)
	state, _ := body.ReadByte()
	if state != 1 && state != 2 && state != 3 {
		return "", nil, denied
	}
	name, _, _ := strings.Cut(string(addr), "\x00")
	return strings.TrimSuffix(strings.ToLower(name), "."), &mcSocket{c, io.MultiReader(&raw, c)}, nil
}

func (s *Service) acceptMinecraft(ctx context.Context) {
	slots := make(chan struct{}, 32)
	sources := sourceLimit{open: map[string]int{}, max: 6}
	for {
		c, e := s.gate.Accept()
		if e != nil {
			if ctx.Err() != nil || errors.Is(e, net.ErrClosed) {
				return
			}
			time.Sleep(100 * time.Millisecond)
			continue
		}
		ip := c.RemoteAddr().(*net.TCPAddr).IP.String()
		if !sources.enter(ip) {
			c.Close()
			continue
		}
		select {
		case slots <- struct{}{}:
		default:
			sources.leave(ip)
			c.Close()
			continue
		}
		s.wg.Go(func() {
			defer func() { <-slots; sources.leave(ip) }()
			c.SetDeadline(time.Now().Add(4 * time.Second))
			name, sock, e := minecraftHello(c)
			if e != nil || !s.startGuest(name, sock) {
				c.Close()
			}
		})
	}
}

func (m *mcHost) valid(h *Hub) bool {
	d, ok := h.db.Devices[m.key]
	now := time.Now()
	return ok && m.ctx.Err() == nil && d.ID == m.device.ID && d.Expires > now.Unix() && (h.meter == nil || !h.meter.spent(now, d.Owner))
}

// One authenticated control connection per host. A different single-use
// stream is requested for every status ping or player connection.
func (s *Service) shareMinecraft(ctx context.Context, c net.Conn, p packet) {
	g, h := s.gate, s.hub
	if g == nil {
		frame(c, View{Error: "This community has not enabled Minecraft addresses."})
		return
	}
	mapped := p.Request.Op == "guestMap"
	direct := p.Request.Op == "guestShare" || mapped
	if direct && !mapped && (g.ports == nil || !directGame(p.Request.Room.Game)) || mapped && g.mappings() == nil {
		frame(c, View{Error: "Guest ports are unavailable for this game."})
		return
	}
	limit := mcConnections
	if mapped {
		if e := checkMappings(p.Request.Mappings); e != nil {
			frame(c, View{Error: e.Error()})
			return
		}
		limit = guestBudget(p.Request.Mappings)
	}
	var pack *sharedPack
	var token string
	if p.Request.Op == "mcShareCustom" {
		var e error
		if pack, token, e = newSharedPack(p.Request); e != nil {
			frame(c, View{Error: e.Error()})
			return
		}
	}
	ctx, cancel := context.WithTimeout(ctx, mcLifetime)
	defer cancel()
	stop := context.AfterFunc(ctx, func() { c.Close() })
	defer stop()
	name := strings.ToLower(secret()) + "." + g.suffix
	key := hash(p.Token)
	h.mu.Lock()
	m := &mcHost{direct: direct, permanent: p.Request.Permanent, stop: cancel, limit: limit, device: h.db.Devices[key], key: key, ctx: ctx, requests: make(chan guestCall, limit)}
	ok := m.valid(h) && len(g.hosts) < 8 && g.roomLocked(limit)
	for _, other := range g.hosts {
		if other.device.Owner == m.device.Owner {
			ok = false
		}
	}
	var refused error
	if ok && m.permanent && !direct {
		name, refused = h.permanentName(m.device.Owner)
	}
	if ok && refused == nil {
		if pack != nil {
			until, _ := ctx.Deadline()
			pack.Address, pack.Until = g.address(name), until.Unix()
			m.pack = pack
		}
		g.hosts[name] = m
	}
	h.mu.Unlock()
	if refused != nil {
		frame(c, View{Error: refused.Error()})
		return
	}
	if !ok {
		frame(c, View{Error: "Cannot share. Check your login, existing addresses and community limits."})
		return
	}
	defer func() { h.mu.Lock(); delete(g.hosts, name); h.mu.Unlock() }()
	v := View{MinecraftAddress: g.address(name), GuestToken: token}
	if direct {
		var lease *guestLease
		var err error
		if mapped {
			lease, err = h.leaseMapped(m.device.Owner, p.Request.Mappings, p.Request.SamePorts)
		} else {
			lease, err = h.leasePair(m.device.Owner, p.Request.Room.Game, m.permanent)
		}
		if err != nil {
			frame(c, View{Error: err.Error()})
			return
		}
		defer lease.close() // before the owner may share again
		v = View{GuestAddress: lease.address}
		if mapped {
			v = lease.answer(g.ports.ip)
		}
		s.wg.Go(func() { defer cancel(); lease.serve(ctx, s, name) })
	}
	if frame(c, v) != nil {
		return
	}
	c.SetDeadline(time.Time{})
	go func() { var b [1]byte; c.Read(b[:]); cancel() }()
	tick := time.NewTicker(10 * time.Second)
	defer tick.Stop()
	for {
		var call guestCall
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
		case call = <-m.requests:
		}
		h.mu.Lock()
		valid := m.valid(h)
		h.mu.Unlock()
		if !valid {
			return
		}
		c.SetWriteDeadline(time.Now().Add(5 * time.Second))
		var message any = call.ID
		if mapped {
			message = call
		}
		if frame(c, message) != nil {
			return
		}
	}
}

// A public player has no Game Harbor identity. Charge both directions to
// the authenticated host and let only the original device claim this socket.
func (s *Service) admitGameStream(p packet, c net.Conn) (*pair, int, device, string) {
	h := s.hub
	id := p.Request.ID
	if s.gate == nil || !strings.HasPrefix(id, "mc-") {
		return h.admitStream(p, c)
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	m := s.gate.pending[id]
	if m == nil || m.key != hash(p.Token) || !m.valid(h) {
		return nil, 0, device{}, linkDenied
	}
	delete(s.gate.pending, id)
	d := m.device
	place, err := h.relay.reserve(id, 0, c, d.Owner, d.Owner, false)
	if err != nil {
		return nil, 0, d, linkBusy
	}
	return place, 0, d, ""
}
