package social

import "net/netip"

// Only listeners owned by the current user. IP can be a wildcard.
type localListener struct {
	Proto   string
	IP      netip.Addr
	Port    int
	PID     int
	Process string
}
