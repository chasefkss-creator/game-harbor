package social

import (
	"errors"
	"math/rand/v2"
	"net"
	"net/netip"
	"regexp"
	"slices"
	"strings"
	"time"
)

// A reservation is ownership only. It never makes a host reachable: guests get
// in only through a live entry in minecraftGate.hosts, as with random addresses.
type reservation struct {
	Name    string           `json:",omitempty"`
	Retired map[string]int64 `json:",omitempty"` // names given up, held until this time
	Chosen  []int64          `json:",omitempty"` // when new names were taken
	// Port is the first of the pair. Keep the number, so a changed port base
	// disables the reservation instead of moving it to another port.
	Port     int   `json:",omitempty"`
	PortHeld int64 `json:",omitempty"` // given up, held until this time
}

const (
	addressHold    = 30 * 86400 // seconds
	namesPerHold   = 3
	permanentPairs = guestPairs / 2 // the rest stay available for temporary use
)

// Random names have 26 characters, so a label can never match one.
var labelPattern = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{1,22}[a-z0-9]$`)
var reservedLabels = strings.Fields(`
	abuse account accounts admin administrator api app auth autoconfig autodiscover billing blog cdn chat community
	contact dashboard dev dns docs download downloads example ftp game gameharbor games gateway guest guests harbor
	help host hosts imap info invite invites join legal localhost login mail minecraft mod moderator mods news ns1
	ns2 official operator owner palworld pay payment payments play pop pop3 postmaster private proxy public register
	relay root security server servers share signin signup smtp staff stage staging static status store support
	system team terms terraria test unknown update updates valheim vpn webmaster webmail wiki wpad www www1 www2
	zomboid`)

var (
	errLabel    = errors.New("Use 3–24 lowercase letters, digits or hyphens. Start and end with a letter or digit.")
	errReserved = errors.New("That name is reserved. Choose another.")
	errTaken    = errors.New("That name is taken. Choose another.")
	errNames    = errors.New("You can choose three new names in 30 days. Take back a recent name or try again later.")
	errNoName   = errors.New("Claim a permanent address first.")
	errNoPort   = errors.New("Reserve a permanent port first.")
	errPortsOut = errors.New("No permanent ports are free. You can still share on a temporary port.")
	errPortBusy = errors.New("Your permanent port is still closing or unavailable. Try again in a minute or use a temporary port.")
	errPortsAll = errors.New("All guest ports are busy or cooling down. Use a friend invitation for now.")
)

func validLabel(s string) bool { return labelPattern.MatchString(s) && !strings.Contains(s, "xn--") }

// mayReserve is the only decision about who may use permanent addresses.
// Every account on a private service with a gateway may today.
func (h *Hub) mayReserve(owner string) bool {
	return !h.public && h.gate != nil && h.db.Users[owner] != nil
}

func (a *reservation) portActive() bool { return a.Port != 0 && a.PortHeld == 0 }

// Call the functions below with h.mu held.

func (h *Hub) changeReservation(owner string, q Request, now int64) error {
	if !h.mayReserve(owner) {
		return errors.New("This community does not offer permanent addresses.")
	}
	u := h.db.Users[owner]
	if u.Permanent == nil {
		u.Permanent = &reservation{}
	}
	a := u.Permanent
	switch q.Op {
	case "claimName":
		return h.claimName(owner, a, q.Name, now)
	case "releaseName":
		if a.Name == "" {
			return errNoName
		}
		h.retireName(owner, a, now)
	case "claimPort":
		return h.claimPort(a, now)
	case "releasePort":
		if !a.portActive() {
			return errNoPort
		}
		a.PortHeld = now + addressHold
		h.cutPermanent(owner, true)
	}
	return nil
}

func (h *Hub) claimName(owner string, a *reservation, name string, now int64) error {
	if !validLabel(name) {
		return errLabel
	}
	if slices.Contains(reservedLabels, name) {
		return errReserved
	}
	if name == a.Name {
		return nil
	}
	for other, u := range h.db.Users {
		if other != owner && u.Permanent != nil && (u.Permanent.Name == name || u.Permanent.Retired[name] > now) {
			return errTaken
		}
	}
	// Taking back a held name is free. New ones are limited because each keeps
	// its predecessor out of use.
	if a.Retired[name] <= now {
		a.Chosen = slices.DeleteFunc(a.Chosen, func(at int64) bool { return at <= now-addressHold })
		if len(a.Chosen) >= namesPerHold {
			return errNames
		}
		a.Chosen = append(a.Chosen, now)
	}
	if a.Name != "" {
		h.retireName(owner, a, now)
	}
	delete(a.Retired, name)
	a.Name = name
	return nil
}

func (h *Hub) retireName(owner string, a *reservation, now int64) {
	for old, until := range a.Retired {
		if until <= now {
			delete(a.Retired, old)
		}
	}
	if a.Retired == nil {
		a.Retired = map[string]int64{}
	}
	a.Retired[a.Name] = now + addressHold
	a.Name = ""
	h.cutPermanent(owner, false)
}

func (h *Hub) claimPort(a *reservation, now int64) error {
	if h.gate.ports == nil {
		return errors.New("This community does not offer guest ports.")
	}
	if _, ok := h.gate.ports.pair(a.Port); ok && (a.PortHeld == 0 || a.PortHeld > now) {
		a.PortHeld = 0
		return nil
	}
	free := h.unreservedPairs(now)
	if len(free) <= guestPairs-permanentPairs {
		return errPortsOut
	}
	// Open the whole pair once. This skips pairs in use, cooling down after a
	// temporary guest address or taken by another program.
	lease, err := h.gate.ports.acquire("Project Zomboid", free...)
	if err != nil {
		return errPortsOut
	}
	lease.close()
	a.Port = int(netip.MustParseAddrPort(lease.address).Port())
	a.PortHeld = 0
	return nil
}

// pair returns the pool index of a saved port, if this pool still has it.
func (g *guestPorts) pair(port int) (int, bool) {
	n := port - g.first
	return n / 2, n >= 0 && n%2 == 0 && n/2 < guestPairs
}

// unreservedPairs reads the saved accounts each time, so there is no second
// copy to load at startup or to undo when a save fails.
func (h *Hub) unreservedPairs(now int64) []int {
	held := h.heldPairs(now)
	return slices.DeleteFunc(rand.Perm(guestPairs), func(i int) bool { return held[i] })
}

func (h *Hub) heldPairs(now int64) (held [guestPairs]bool) {
	for _, u := range h.db.Users {
		if a := u.Permanent; a != nil && (a.PortHeld == 0 || a.PortHeld > now) {
			if i, ok := h.gate.ports.pair(a.Port); ok {
				held[i] = true
			}
		}
	}
	return held
}

// leaseMapped opens a share of any game outside every reserved pair, except
// the owner's own when they ask for those exact numbers.
func (h *Hub) leaseMapped(owner string, maps []GuestMapping, same bool) (*guestLease, error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	g, own := h.gate.ports, -1
	if u := h.db.Users[owner]; u != nil && u.Permanent != nil && u.Permanent.portActive() {
		if i, ok := g.pair(u.Permanent.Port); ok {
			own = i
		}
	}
	return g.acquireMapped(maps, same, owner, h.heldPairs(time.Now().Unix()), own)
}

// permanentName returns the only name this account may serve.
func (h *Hub) permanentName(owner string) (string, error) {
	u := h.db.Users[owner]
	if !h.mayReserve(owner) || u.Permanent == nil || !validLabel(u.Permanent.Name) {
		return "", errNoName
	}
	name := u.Permanent.Name + "." + h.gate.suffix
	if h.gate.hosts[name] != nil {
		return "", errors.New("Your permanent address is still closing. Try again in a moment.")
	}
	return name, nil
}

// leasePair opens the owner's pair, or a temporary one nobody has reserved.
func (h *Hub) leasePair(owner, game string, permanent bool) (*guestLease, error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	g := h.gate.ports
	if !permanent {
		free := h.unreservedPairs(time.Now().Unix())
		if len(free) == 0 {
			return nil, errPortsAll
		}
		return g.acquire(game, free...)
	}
	u := h.db.Users[owner]
	if !h.mayReserve(owner) || u.Permanent == nil || !u.Permanent.portActive() {
		return nil, errNoPort
	}
	i, ok := g.pair(u.Permanent.Port)
	if !ok {
		return nil, errNoPort
	}
	// The cooldown protects other hosts. This pair only ever returns to its owner.
	g.mu.Lock()
	g.next[i] = time.Time{}
	g.mu.Unlock()
	lease, err := g.acquire(game, i)
	if err != nil {
		return nil, errPortBusy
	}
	return lease, nil
}

// cutPermanent ends live guests of a name or port that was just given up.
func (h *Hub) cutPermanent(owner string, direct bool) {
	for _, m := range h.gate.hosts {
		if m.permanent && m.direct == direct && m.device.Owner == owner {
			m.stop()
		}
	}
}

// cutDevice ends the shares of a device as soon as it is signed out.
func (h *Hub) cutDevice(key string) {
	if h.gate == nil {
		return
	}
	for _, m := range h.gate.hosts {
		if m.key == key {
			m.stop()
		}
	}
}

func (h *Hub) viewReservation(owner string, v *View) {
	if !h.mayReserve(owner) {
		return
	}
	g := h.gate
	v.PermanentDomain = g.suffix
	a := h.db.Users[owner].Permanent
	if a == nil {
		return
	}
	if validLabel(a.Name) {
		v.PermanentAddress = g.address(a.Name + "." + g.suffix)
	}
	if g.ports != nil && a.portActive() {
		if _, ok := g.ports.pair(a.Port); ok {
			v.PermanentPort = netip.AddrPortFrom(g.ports.ip, uint16(a.Port)).String()
		}
	}
}

func (g *minecraftGate) address(name string) string {
	if g.port == "25565" {
		return name
	}
	return net.JoinHostPort(name, g.port)
}
