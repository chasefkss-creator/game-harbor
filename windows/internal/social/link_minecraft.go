package social

import (
	"errors"
	"regexp"
	"strings"
	"time"
)

// Dormant until an independent online-mode verifier is available. Open once
// per Hub. Hub.mu guards both device validity and the entire link transaction.
// Pass devices resolved from authenticated Harbor sessions, never client input.
// The immutable db.Users key (device.Owner) identifies a Harbor account within
// this community. Person.Minecraft is only a hint and is never consulted here.
type minecraftLinks struct {
	h       *Hub
	now     func() time.Time
	pending map[string]minecraftChallenge // One per account. Restart cancels all.
}

type minecraftProfile struct {
	UUID, Name string
}

type minecraftChallenge struct {
	deviceID, digest string
	expires          time.Time
	approval         minecraftApproval
	recovery         bool // An unlink offered by account recovery, without proof.
}

type minecraftApproval struct {
	id      string
	profile minecraftProfile
	unlink  bool
}

const minecraftApprovalTTL = 90 * time.Second
const minecraftChallengeTTL = 5 * time.Minute

var javaUUID = regexp.MustCompile(`(?i)^(?:[0-9a-f]{32}|[0-9a-f]{8}(?:-[0-9a-f]{4}){3}-[0-9a-f]{12})$`)
var javaPlayerName = regexp.MustCompile(`^[a-zA-Z0-9_]{1,16}$`)

func (p minecraftProfile) canonical() (minecraftProfile, bool) {
	if !javaUUID.MatchString(p.UUID) || !javaPlayerName.MatchString(p.Name) || strings.Trim(p.UUID, "0-") == "" {
		return minecraftProfile{}, false
	}
	p.UUID = strings.ToLower(strings.ReplaceAll(p.UUID, "-", ""))
	return p, true
}

func openMinecraftLinks(h *Hub) (*minecraftLinks, error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.minecraftLinks != nil {
		return h.minecraftLinks, nil
	}
	seen := map[string]bool{}
	for _, user := range h.db.Users {
		if user == nil || user.MinecraftLink == nil {
			continue
		}
		p := *user.MinecraftLink
		canonical, ok := p.canonical()
		if !ok || p != canonical || seen[p.UUID] {
			return nil, errors.New("invalid community Minecraft link registry")
		}
		seen[p.UUID] = true
	}
	h.minecraftLinks = &minecraftLinks{h: h, now: time.Now, pending: map[string]minecraftChallenge{}}
	return h.minecraftLinks, nil
}

// Accept only the initiating, still authenticated Harbor device. Recovery
// sessions must finish activation before they can change links.
func (r *minecraftLinks) active(d device, now time.Time) bool {
	user := r.h.db.Users[d.Owner]
	if user == nil || d.ID == "" {
		return false
	}
	for key, current := range r.h.db.Devices {
		if current.Owner == d.Owner && current.ID == d.ID && current.Expires > now.Unix() && user.Pending != key {
			return true
		}
	}
	return false
}

func (r *minecraftLinks) linked(d device) (minecraftProfile, bool) {
	r.h.mu.Lock()
	defer r.h.mu.Unlock()
	if !r.active(d, r.now()) {
		return minecraftProfile{}, false
	}
	p := r.h.db.Users[d.Owner].MinecraftLink
	if p == nil {
		return minecraftProfile{}, false
	}
	return *p, true
}

func (r *minecraftLinks) begin(d device, unlink bool) (string, error) {
	r.h.mu.Lock()
	defer r.h.mu.Unlock()
	now := r.now()
	if !r.active(d, now) || (unlink && r.h.db.Users[d.Owner].MinecraftLink == nil) {
		return "", denied
	}
	// A player who lost the old Minecraft account cannot prove it again. Trying
	// to link a new one must not discard their only way to unlink the old one.
	if c := r.pending[d.Owner]; c.recovery && now.Before(c.expires) && r.active(device{Owner: d.Owner, ID: c.deviceID}, now) {
		return "", errors.New("Confirm or cancel unlinking the previous Minecraft account first.")
	}
	code := secret()
	r.pending[d.Owner] = minecraftChallenge{
		deviceID: d.ID, digest: hash(code), expires: now.Add(minecraftChallengeTTL),
		approval: minecraftApproval{unlink: unlink},
	}
	return code, nil
}

func (r *minecraftLinks) cancel(d device) {
	r.h.mu.Lock()
	defer r.h.mu.Unlock()
	if r.pending[d.Owner].deviceID == d.ID && r.active(d, r.now()) {
		delete(r.pending, d.Owner)
	}
}

// verified is exclusively for the future server-side verifier. The profile
// must come from the authenticated game connection, never a client request.
// Consume the challenge even on invalid or conflicting proof. Only the Harbor
// device can subsequently review and explicitly confirm the exact profile.
func (r *minecraftLinks) verified(code string, profile minecraftProfile) error {
	r.h.mu.Lock()
	defer r.h.mu.Unlock()
	digest, now := hash(code), r.now()
	for owner, c := range r.pending {
		if c.digest != digest {
			continue
		}
		delete(r.pending, owner)
		p, ok := profile.canonical()
		if !ok || !now.Before(c.expires) || !r.active(device{Owner: owner, ID: c.deviceID}, now) {
			return denied
		}
		if !r.allowed(owner, p, c.approval.unlink) {
			return denied
		}
		c.digest = ""
		c.expires = now.Add(minecraftApprovalTTL)
		c.approval.id, c.approval.profile = secret(), p
		r.pending[owner] = c
		return nil
	}
	return denied
}

// A rename keeps the UUID. Switching accounts requires a separate unlink.
func (r *minecraftLinks) allowed(owner string, p minecraftProfile, unlink bool) bool {
	current := r.h.db.Users[owner].MinecraftLink
	if (unlink && current == nil) || (current != nil && current.UUID != p.UUID) {
		return false
	}
	for other, user := range r.h.db.Users {
		if other != owner && user != nil && user.MinecraftLink != nil && user.MinecraftLink.UUID == p.UUID {
			return false
		}
	}
	return true
}

func (r *minecraftLinks) reviewLocked(d device) (minecraftApproval, error) {
	c := r.pending[d.Owner]
	now := r.now()
	if c.deviceID != d.ID || c.approval.id == "" || !now.Before(c.expires) || !r.active(d, now) {
		return minecraftApproval{}, denied
	}
	return c.approval, nil
}

func (r *minecraftLinks) review(d device) (minecraftApproval, error) {
	r.h.mu.Lock()
	defer r.h.mu.Unlock()
	return r.reviewLocked(d)
}

func (r *minecraftLinks) confirm(d device, id string) error {
	r.h.mu.Lock()
	defer r.h.mu.Unlock()
	a, err := r.reviewLocked(d)
	if err != nil || a.id != id {
		return denied
	}
	delete(r.pending, d.Owner)
	if !r.allowed(d.Owner, a.profile, a.unlink) {
		return denied
	}
	user := r.h.db.Users[d.Owner]
	old := user.MinecraftLink
	if a.unlink {
		user.MinecraftLink = nil
	} else {
		p := a.profile
		user.MinecraftLink = &p
	}
	// Keep the identity in the same atomic, private snapshot as the owner.
	if err := save(r.h.file, r.h.db); err != nil {
		user.MinecraftLink = old
		return err
	}
	// Two devices may have proved the same UUID before either confirmed.
	for owner, c := range r.pending {
		if c.approval.profile.UUID == a.profile.UUID {
			delete(r.pending, owner)
		}
	}
	return nil
}

// Recovery rotates the Harbor recovery code and revokes other devices.
// Offer only an unlink, still requiring explicit confirmation on that device.
func (r *minecraftLinks) recoveredLocked(d device) {
	delete(r.pending, d.Owner)
	now := r.now()
	if !r.active(d, now) {
		return
	}
	current := r.h.db.Users[d.Owner].MinecraftLink
	if current == nil {
		return
	}
	r.pending[d.Owner] = minecraftChallenge{deviceID: d.ID, recovery: true, expires: now.Add(minecraftApprovalTTL), approval: minecraftApproval{id: secret(), profile: *current, unlink: true}}
}
