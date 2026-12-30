package social

import (
	"context"
	"errors"
	"net"
	"net/netip"
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"
)

// CustomRequest is the host's choice on the page. It names ports of one program
// from the last search. An address is never accepted: it comes from the system.
type CustomRequest struct {
	Name    string
	PID     int
	Ports   []GuestMapping
	Same    bool // guests must use the server's own port numbers
	Confirm bool // the host agreed that anyone with the invite can reach it
	Unknown bool // and that Game Harbor cannot name the program
}

// CustomShare describes the running share.
type CustomShare struct {
	Name, Process string
	Game          string `json:",omitempty"`
	IP            string
	Ports         []GuestMapping
	Page          string `json:",omitempty"`
	Until         int64
}

type customShare struct {
	CustomShare
	pin  *customPin
	maps []GuestMapping
}

// customPin is the server the host confirmed: its program, ports and the exact
// local addresses. A restart is a different program, even on the same ports.
type customPin struct {
	list    func() ([]localListener, error)
	pid     int
	maps    []GuestMapping
	targets []netip.AddrPort // by mapping ID

	mu   sync.Mutex
	at   time.Time
	last bool
}

const customWatch = 2 * time.Second

// live looks again unless the last answer is younger than age. Several joins at
// once then cost one look.
func (p *customPin) live(age time.Duration) bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	if !p.at.IsZero() && time.Since(p.at) < age {
		return p.last
	}
	all, err := p.list()
	p.last = err == nil
	for n, m := range p.maps {
		p.last = p.last && owned(all, m.Proto, p.targets[n], p.pid)
	}
	p.at = time.Now()
	return p.last
}

func customOp(op string) bool { return op == "findServers" || op == "shareCustom" }

func (c *Client) localServers() ([]localListener, error) {
	if c.listeners != nil {
		return c.listeners()
	}
	return localListeners()
}

func (c *Client) customState(l login, q Request, s *Screen) error {
	if c.Companion {
		return nil
	}
	if m := c.sharing; m != nil && m.custom != nil {
		if m.ctx.Err() != nil || !s.GuestPorts || !m.custom.pin.live(customWatch) {
			c.stopSharing()
		} else {
			m.describeCustom(s)
		}
	}
	if !customOp(q.Op) {
		return nil
	}
	if !s.GuestPorts {
		return errors.New("This community has no guest ports.")
	}
	all, err := c.localServers()
	if err != nil {
		return err
	}
	if q.Op == "findServers" {
		s.LocalServers = listServers(all, s.Rooms)
		return nil
	}
	if c.sharing != nil {
		return errors.New("Stop sharing before creating another address.")
	}
	custom, err := c.confirmed(all, q.Custom, s)
	if err != nil {
		return err
	}
	return c.startCustom(l, q.Custom.Same, custom, s)
}

func (m *mcShare) describeCustom(s *Screen) {
	v := m.custom.CustomShare
	until, _ := m.ctx.Deadline()
	v.Until = until.Unix()
	s.Custom = &v
}

// confirmed checks the choice against the system as it is now, and pins it. It
// also settles whether the share needs equal port numbers, in q.Same.
func (c *Client) confirmed(all []localListener, q *CustomRequest, s *Screen) (*customShare, error) {
	if q == nil || !q.Confirm {
		return nil, errors.New("Confirm that anyone with the invite can reach this server.")
	}
	name := strings.TrimSpace(q.Name)
	if !valid(name, 40) {
		return nil, errors.New("Enter a name of up to 40 characters.")
	}
	maps := make([]GuestMapping, 0, maxMappings)
	for _, m := range q.Ports[:min(len(q.Ports), maxMappings+1)] {
		maps = append(maps, GuestMapping{Proto: m.Proto, Port: m.Port})
	}
	slices.SortFunc(maps, compareMappings)
	if err := checkMappings(maps); err != nil {
		return nil, err
	}
	managed := managedServers(all, s.Rooms)
	pin := &customPin{list: c.localServers, pid: q.PID, maps: maps}
	process := ""
	for _, m := range maps {
		found := false
		for _, l := range all {
			if l.PID != q.PID || l.Proto != m.Proto || l.Port != m.Port {
				continue
			}
			if why := refuseTarget(l, managed); why != "" {
				return nil, errors.New(describePorts([]GuestMapping{m}) + " can’t be shared. " + why)
			}
			found, process = true, l.Process
		}
		if !found {
			return nil, errors.New("This server changed. Find servers again.")
		}
		target, ok := resolveTarget(all, m, q.PID)
		if !ok {
			return nil, errors.New("Another program also uses " + describePorts([]GuestMapping{m}) + ". Close it and find servers again.")
		}
		pin.targets = append(pin.targets, target)
	}
	if (q.PID == 0 || process == "") && !q.Unknown {
		return nil, errors.New("Game Harbor can’t tell which program this is. Confirm that you know it.")
	}
	var ports []LocalPort
	for _, m := range maps {
		ports = append(ports, LocalPort{Proto: m.Proto, Port: m.Port})
	}
	custom := &customShare{pin: pin, maps: maps}
	custom.Name, custom.Process = name, process
	if g := matchPreset(process, ports); g != nil {
		custom.Game = g.name
		// The program is certain here, unlike a guess from port numbers.
		if g.same && matchPreset(process, nil) == g {
			q.Same = true
		}
	}
	return custom, nil
}

func (c *Client) startCustom(l login, same bool, custom *customShare, s *Screen) error {
	mapped := s.Mappings != nil
	q := Request{Op: "guestMap", Mappings: custom.maps, SamePorts: same}
	if !mapped {
		shape := legacyShape(custom.maps)
		if shape == "" || same {
			return errors.New("This community’s service can’t share this combination of ports. Its operator needs to update it.")
		}
		q = Request{Op: "guestShare", Room: Room{Game: shape}}
	} else if same {
		for _, m := range custom.maps {
			if m.Port < s.Mappings.First || m.Port > s.Mappings.Last {
				return errors.New(sameNumberHelp(s.Mappings.First, s.Mappings.Last))
			}
		}
	}
	ctx, cancel := context.WithTimeout(context.Background(), mcLifetime)
	remote, err := l.dial(ctx)
	if err != nil {
		cancel()
		return err
	}
	context.AfterFunc(ctx, func() { remote.Close() })
	v, err := l.exchange(ctx, remote, q)
	if err != nil {
		cancel()
		return err
	}
	if !custom.accept(l, v, mapped, same) || !custom.pin.live(0) {
		cancel()
		return errors.New("Guest address or running server changed. Try again.")
	}
	m := &mcShare{ctx: ctx, cancel: cancel, custom: custom}
	c.sharing = m
	m.describeCustom(s)
	go m.watchCustom()
	go m.listenCustom(remote, l, mapped)
	return nil
}

var joinToken = regexp.MustCompile(`^/join/[A-Z2-7]{26}$`)

// accept takes the public side of the share. Everything ends up in an invite,
// so it must be on the community's own address and keep the ports' relation.
func (m *customShare) accept(l login, v View, mapped, same bool) bool {
	service, err := netip.ParseAddrPort(l.Address)
	if err != nil {
		return false
	}
	udp := slices.ContainsFunc(m.maps, func(g GuestMapping) bool { return g.Proto == "udp" })
	ports := slices.Clone(m.maps)
	page := ""
	if mapped {
		a := v.Mapped
		if a == nil || a.IP != service.Addr().String() || len(a.Ports) != len(m.maps) {
			return false
		}
		for n, p := range a.Ports {
			ports[n].Public = p.Public
			if p.Proto != ports[n].Proto || p.Port != ports[n].Port {
				return false
			}
		}
		if udp {
			rest, ok := strings.CutPrefix(a.Page, "http://")
			host, path, _ := strings.Cut(rest, "/")
			at, err := netip.ParseAddrPort(host)
			if !ok || err != nil || at.Addr() != service.Addr() || at.Port() < 1024 || !joinToken.MatchString("/"+path) {
				return false
			}
			page = a.Page
		}
	} else {
		addr, err := netip.ParseAddrPort(v.GuestAddress)
		if err != nil || addr.Addr() != service.Addr() {
			return false
		}
		for n := range ports {
			ports[n].Public = int(addr.Port()) + n
		}
		if udp {
			page = "http://" + addr.String() + "/join"
		}
	}
	for n, p := range ports {
		if p.Public < 1024 || p.Public > 65535 || same && p.Public != p.Port {
			return false
		}
		if n > 0 {
			gap, was := p.Public-ports[n-1].Public, p.Port-ports[n-1].Port
			if was <= 1 && gap != was || was > 1 && gap <= 0 {
				return false
			}
		}
	}
	m.IP, m.Ports, m.Page = service.Addr().String(), ports, page
	return true
}

func (m *mcShare) watchCustom() {
	for pause(m.ctx, customWatch) {
		if !m.custom.pin.live(0) {
			m.cancel()
			return
		}
	}
}

// listenCustom answers the service's calls. A call holds only a mapping ID,
// which selects one of the pinned addresses.
func (m *mcShare) listenCustom(remote net.Conn, l login, mapped bool) {
	defer m.cancel()
	slots := make(chan struct{}, guestBudget(m.custom.maps))
	for {
		remote.SetReadDeadline(time.Now().Add(25 * time.Second))
		var call guestCall
		var err error
		if mapped {
			err = read(remote, &call, 256)
		} else {
			err = read(remote, &call.ID, 128)
			call.UDP = m.custom.maps[0].Proto == "udp"
		}
		if err != nil {
			return
		}
		if call.ID == "" {
			continue
		}
		if !strings.HasPrefix(call.ID, "mc-") || call.Map < 0 || call.Map >= len(m.custom.maps) ||
			call.UDP != (m.custom.maps[call.Map].Proto == "udp") || !m.custom.pin.live(500*time.Millisecond) {
			return
		}
		select {
		case slots <- struct{}{}:
			m.open.Add(1)
			go func() {
				defer func() { m.open.Add(-1); <-slots }()
				if call.UDP {
					m.carryCustomUDP(l, call.ID)
				} else {
					m.carryTCP(l, call.ID, "tcp", m.custom.pin.targets[call.Map].String(), func() bool { return true })
				}
			}()
		default:
		}
	}
}

// carryCustomUDP opens one connected socket per UDP mapping for one player.
// Frames that name a TCP mapping end the stream.
func (m *mcShare) carryCustomUDP(l login, id string) {
	ctx, cancel := context.WithCancel(m.ctx)
	b := bridge{pace: normalPace, cancel: cancel, queue: make(chan datagram, maxQueued), ports: make([]*gamePort, len(m.custom.maps))}
	defer func() { b.close(); b.wg.Wait() }()
	for n, g := range m.custom.maps {
		if g.Proto != "udp" {
			continue
		}
		sock, err := net.DialUDP("udp", nil, net.UDPAddrFromAddrPort(m.custom.pin.targets[n]))
		if err != nil {
			return
		}
		b.ports[n] = &gamePort{sock: sock}
		if reportGamePortClosed(sock) != nil {
			return
		}
	}
	for n, p := range b.ports {
		if p != nil {
			b.wg.Go(func() { b.pump(ctx, byte(n), p) })
		}
	}
	b.udpSession(ctx, l, id, &datagram{})
}
