package social

import (
	"context"
	"errors"
	"net"
	"net/netip"
	"sort"
	"strings"
	"time"
)

// The page sees a short-lived choice ID, never a forwarding target to submit.
type LANChoice struct {
	ID, Version string
	Port        int
}
type lanCandidate struct {
	choice        LANChoice
	target        netip.AddrPort
	pid, protocol int
}
type lanWorld struct {
	ctx    context.Context
	cancel context.CancelFunc
	room   Room
	alive  func() bool
}

func (w *lanWorld) check() bool {
	if w.ctx.Err() != nil {
		return false
	}
	if !w.alive() {
		w.cancel()
		return false
	}
	return w.ctx.Err() == nil
}
func (w *lanWorld) watch() {
	for pause(w.ctx, time.Second) {
		if !w.check() {
			return
		}
	}
}

type lanDiscovery struct {
	choices []lanCandidate
	expires time.Time
	world   *lanWorld
	list    func() ([]localListener, error)
}

func (d *lanDiscovery) reset() {
	if d.world != nil {
		d.world.cancel()
	}
	d.world = nil
	d.choices = nil
	d.expires = time.Time{}
}

func lanIP(saved string) netip.Addr {
	ip, e := netip.ParseAddr(saved)
	if e != nil || !ip.Is4() || !(ip.IsPrivate() || ip.IsLoopback()) {
		return netip.Addr{}
	}
	addrs, e := net.InterfaceAddrs()
	if e == nil {
		for _, addr := range addrs {
			p, e := netip.ParsePrefix(addr.String())
			if e == nil && p.Addr() == ip {
				return ip
			}
		}
	}
	return netip.Addr{}
}

// Count conflicting owners even when one of the processes isn't Java.
func javaPorts(ip netip.Addr, listeners []localListener, rooms []Room) map[int]int {
	ports := map[int]int{}
	for _, row := range listeners {
		addr := row.IP.Unmap()
		if !strings.EqualFold(row.Proto, "tcp") || row.Port <= 0 || row.Port > 65535 || (!addr.IsUnspecified() && addr != ip) {
			continue
		}
		pid := row.PID
		switch strings.ToLower(row.Process) {
		case "java", "java.exe", "javaw.exe", "javaw":
		default:
			pid = 0
		}
		if other, ok := ports[row.Port]; ok && other != pid {
			pid = 0
		}
		ports[row.Port] = pid
	}
	for _, room := range rooms {
		if addr, e := netip.ParseAddrPort(room.Address); e == nil && room.Game == "Minecraft" {
			delete(ports, int(addr.Port()))
		}
	}
	return ports
}

func (c *Client) findLAN(rooms []Room) error {
	c.lan.reset()
	ip := lanIP(c.LANHost())
	if !ip.IsValid() {
		return errors.New("Reconnect to your saved home network first.")
	}
	rows, e := c.lan.list()
	if e != nil {
		return errors.New("Cannot check this user's local game ports.")
	}
	ports := javaPorts(ip, rows, rooms)
	var order []int
	for port, pid := range ports {
		if pid > 0 && (c.LANManaged == nil || !c.LANManaged(pid, port)) {
			order = append(order, port)
		}
	}
	sort.Ints(order)
	ctx, cancel := context.WithTimeout(context.Background(), 4*time.Second)
	defer cancel()
	for _, port := range order {
		if ctx.Err() != nil {
			break
		}
		target := netip.AddrPortFrom(ip, uint16(port))
		if v, ok := lanStatus(ctx, target); ok {
			c.lan.choices = append(c.lan.choices, lanCandidate{LANChoice{secret(), v.Name, port}, target, ports[port], v.Protocol})
		}
	}
	c.lan.expires = time.Now().Add(time.Minute)
	return nil
}

func (c *Client) selectLAN(id string, rooms []Room) error {
	stale := errors.New("The world changed or the search expired. Find your open world again.")
	var candidate lanCandidate
	for _, item := range c.lan.choices {
		if item.choice.ID == id {
			candidate = item
		}
	}
	if candidate.pid <= 0 || !time.Now().Before(c.lan.expires) {
		return stale
	}
	c.lan.reset() // single use, including a refused or inconclusive login
	host, list, managed := c.LANHost, c.lan.list, c.LANManaged
	owns := func(known []Room) bool {
		if lanIP(host()) != candidate.target.Addr() || managed != nil && managed(candidate.pid, candidate.choice.Port) {
			return false
		}
		rows, e := list()
		return e == nil && javaPorts(candidate.target.Addr(), rows, known)[candidate.choice.Port] == candidate.pid
	}
	if !owns(rooms) {
		return stale
	}
	raw, e := lanExchange(context.Background(), candidate.target, candidate.protocol, 2, lanLoginStart(candidate.protocol))
	if e != nil || !lanRequiresLogin(raw, candidate.protocol) {
		return errLANAuth
	}
	if !owns(rooms) {
		return stale
	}
	ctx, cancel := context.WithCancel(context.Background())
	w := &lanWorld{ctx: ctx, cancel: cancel, alive: func() bool { return owns(nil) }, room: Room{
		Game: "Minecraft", World: "Open to LAN", Pack: "Open to LAN", Version: candidate.choice.Version,
		Session: secret(), Address: candidate.target.String(),
	}}
	c.lan.world = w
	go w.watch()
	return nil
}

// Called under Client.mu. Only the local app can enable discovery. Discovery
// and selection become ordinary polls on the wire, even with older services.
func (c *Client) lanRooms(q *Request, rooms []Room, s *Screen) ([]Room, error) {
	if c.Companion || c.LANHost == nil {
		switch q.Op {
		case "findLAN", "selectLAN", "stopLAN":
			return nil, denied
		}
		return rooms, nil
	}
	if c.lan.list == nil {
		c.lan.list = localListeners
	}
	s.LANEnabled = true
	if w := c.lan.world; w != nil && !w.check() {
		c.lan.reset()
	}
	switch q.Op {
	case "stopLAN":
		c.lan.reset()
		*q = Request{Op: "poll"}
	case "findLAN", "selectLAN":
		if c.lan.world != nil || c.sharing != nil {
			return nil, errors.New("Stop the current share before choosing another world.")
		}
		var err error
		if q.Op == "findLAN" {
			err = c.findLAN(rooms)
		} else {
			err = c.selectLAN(q.ID, rooms)
		}
		if err != nil {
			return nil, err
		}
		*q = Request{Op: "poll"}
	}
	if time.Now().Before(c.lan.expires) {
		s.LANSearched = true
		for _, item := range c.lan.choices {
			s.LANChoices = append(s.LANChoices, item.choice)
		}
	}
	if w := c.lan.world; w != nil {
		s.LANSession = w.room.Session
		rooms = append([]Room{w.room}, rooms...)
	}
	return rooms, nil
}
