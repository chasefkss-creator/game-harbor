package social

import (
	"context"
	"errors"
	"net"
	"net/netip"
	"strconv"
	"strings"
	"time"
)

func reservationOp(op string) bool {
	return op == "claimName" || op == "releaseName" || op == "claimPort" || op == "releasePort"
}

// gateHost returns the hostname of a Minecraft join address, or "".
func gateHost(address string) string {
	host := address
	if strings.Contains(address, ":") {
		name, port, e := net.SplitHostPort(address)
		n, err := strconv.ParseUint(port, 10, 16)
		if e != nil || err != nil || n == 0 {
			return ""
		}
		host = name
	}
	if len(host) > 220 || !mcDomain.MatchString(host) {
		return ""
	}
	return host
}

// relayEndpoint accepts only an address on the relay this login already uses.
func relayEndpoint(l login, address string) (string, bool) {
	addr, e := netip.ParseAddrPort(address)
	service, err := netip.ParseAddrPort(l.Address)
	if e != nil || err != nil || !addr.Addr().Is4() || addr.Addr() != service.Addr() || addr.Port() < 1024 {
		return "", false
	}
	return addr.String(), true
}

// checkReservation keeps only well-formed names and ports from the service, and
// confirms that a change did what was asked.
func (c *Client) checkReservation(l login, q Request, v *View) error {
	if v.Public || !v.MinecraftSharing || len(v.PermanentDomain) > 180 || !mcDomain.MatchString(v.PermanentDomain) {
		v.PermanentDomain, v.PermanentAddress, v.PermanentPort = "", "", ""
	}
	label, ok := strings.CutSuffix(gateHost(v.PermanentAddress), "."+v.PermanentDomain)
	if !ok || !validLabel(label) {
		label, v.PermanentAddress = "", ""
	}
	port, ok := relayEndpoint(l, v.PermanentPort)
	if !ok || !v.GuestPorts {
		port = ""
	}
	v.PermanentPort = port
	if !reservationOp(q.Op) {
		return nil
	}
	// The service has already cut these guests. End the local side as well.
	if m := c.sharing; m != nil && m.permanent && (directGame(m.room.Game) && m.address != port || !directGame(m.room.Game) && m.address != v.PermanentAddress) {
		c.stopSharing()
	}
	if q.Op == "claimName" && label != q.Name || q.Op == "releaseName" && label != "" || q.Op == "claimPort" && port == "" || q.Op == "releasePort" && port != "" {
		return errors.New("The community did not confirm this change. Refresh and check your permanent address.")
	}
	return nil
}

// agreed reports whether the service opened the kind of address the host chose.
func agreed(permanent bool, got, reserved string) bool {
	return permanent == (got == reserved) && got != ""
}

// nameForPort offers hostname:port only when that name leads to this relay.
// The IP form always works, so any doubt hides the name.
func (c *Client) nameForPort(ctx context.Context, permanentAddress, endpoint string) string {
	host := gateHost(permanentAddress)
	addr, e := netip.ParseAddrPort(endpoint)
	if host == "" || e != nil {
		return ""
	}
	lookup := c.lookup
	if lookup == nil {
		lookup = net.DefaultResolver.LookupNetIP
	}
	ctx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	found, e := lookup(ctx, "ip", host+".")
	if e != nil || len(found) == 0 {
		return ""
	}
	for _, ip := range found {
		if ip.Unmap() != addr.Addr() {
			return ""
		}
	}
	return net.JoinHostPort(host, strconv.Itoa(int(addr.Port())))
}
