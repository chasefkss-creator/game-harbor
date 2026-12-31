package social

import (
	"crypto/subtle"
	"errors"
	"regexp"
	"strings"
	"time"

	"gameharbor/windows/internal/customsync"
)

// A guest without an account may read one approved client mod list, using the
// random token of one live temporary address. The record lives only in memory
// beside that address, so every way the address ends also revokes the token.
const (
	guestLookupMinute = 120  // cost units for one source
	guestLookupTotal  = 2400 // cost units for the service
	guestLookupSource = 2048 // sources remembered in one minute
	guestFetchCost    = 10   // a mod list is much larger than a status answer
	guestCheckOnly    = "check"
)

var (
	guestEnded   = errors.New("This guest link has ended or changed. Ask the host for a new one.")
	guestBusy    = errors.New("Too many guest link checks. Wait a minute, then try again.")
	guestToken   = regexp.MustCompile(`^[a-z2-7]{26}$`)
	guestNoSetup = errors.New("This community can’t include mod setup right now. Create an address without it.")
)

// GuestPack is everything a guest link reveals. It names no person or device.
type GuestPack struct {
	Address, Version, Loader, LoaderVersion, Digest string
	Manifest                                        string `json:",omitempty"`
	Until                                           int64
}

type sharedPack struct {
	GuestPack
	token string // digest of the token, never the token itself
}

func newSharedPack(q Request) (*sharedPack, string, error) {
	r := q.Room
	r.Session = "guest" // the host's session identifier is never sent here
	if q.Permanent || q.syncManifest == "" || !customRoom(r) {
		return nil, "", denied
	}
	digest, err := customsync.DigestFor(r.Version, r.Loader, r.LoaderVersion, q.syncManifest)
	if err != nil {
		return nil, "", err
	}
	token := strings.ToLower(secret())
	return &sharedPack{token: hash(token), GuestPack: GuestPack{Version: r.Version, Loader: r.Loader, LoaderVersion: r.LoaderVersion, Digest: digest, Manifest: q.syncManifest}}, token, nil
}

// guestLookups is guarded by Hub.mu.
type guestLookups struct {
	minute  int64
	total   int
	sources map[string]int
}

func (l *guestLookups) allow(source string, cost int, now int64) bool {
	if l.sources == nil || l.minute != now/60 {
		*l = guestLookups{minute: now / 60, sources: map[string]int{}}
	}
	used, known := l.sources[source]
	if used+cost > guestLookupMinute || l.total+cost > guestLookupTotal || !known && len(l.sources) >= guestLookupSource {
		return false
	}
	l.sources[source] = used + cost
	l.total += cost
	return true
}

func (s *Service) guestPacks() bool { return s.gate != nil && !s.hub.guestPacksOff }

// guestPack answers without an account. An unknown address, a wrong token and
// a finished share all look the same.
func (s *Service) guestPack(q Request, source string) View {
	h := s.hub
	cost := guestFetchCost
	if q.Text == guestCheckOnly {
		cost = 1
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	now := time.Now().Unix()
	if !h.lookups.allow(source, cost, now) {
		return View{Error: guestBusy.Error()}
	}
	if s.gate == nil || !guestToken.MatchString(q.Key) {
		return View{Error: guestEnded.Error()}
	}
	m := s.gate.hosts[q.Name]
	if m == nil || m.pack == nil || subtle.ConstantTimeCompare([]byte(hash(q.Key)), []byte(m.pack.token)) != 1 ||
		!m.valid(h) || m.pack.Until <= now {
		return View{Error: guestEnded.Error()}
	}
	p := m.pack.GuestPack
	if q.Text == guestCheckOnly {
		p.Manifest = ""
	}
	return View{GuestPack: &p}
}
