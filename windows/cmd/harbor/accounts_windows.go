package main

import (
	"crypto/rand"
	"crypto/subtle"
	"encoding/json"
	"errors"
	"fmt"
	"math/big"
	"strings"
	"time"
)

// Saved profiles belong to one invited player on one plan. They are never an
// owner or game login. Every function here except accountPortal needs a.gate held.
// The optional Discord provider is implemented in discord_windows.go.

const (
	transferLife = 2 * time.Minute
	portalLife   = 15 * time.Minute
	onlineFor    = 90 * time.Second
	accessLife   = 30 * 24 * time.Hour
	discordOff   = "Discord sign-in is off. "
)

var (
	errAccountDenied  = errors.New("This action isn't available for your account.")
	errAccountCode    = errors.New("Incorrect or expired code. Try again within two minutes or get a new code.")
	errAccountSwitch  = errors.New("Sign out of this account before switching to another one.")
	errAccountStorage = errors.New("Could not save this change. Home sharing is paused. Ask the host to check storage.")
)

// nightProfile is stored inside the guest record, so access and account end together.
type nightProfile struct {
	ID        string
	Visible   bool   `json:",omitempty"`
	DiscordID string `json:",omitempty"`
	Discord   string `json:",omitempty"`
}

type accountTransfer struct {
	expires         time.Time
	member, purpose string
	source, code    string
	tries           int
}
type portalSession struct {
	expires time.Time
	member  string
}

// accountManager holds short-lived state only. Keys are hashes of browser secrets.
type accountManager struct {
	transfers map[string]*accountTransfer
	sessions  map[string]portalSession
	seen      map[string]time.Time
}

type discordPreview struct {
	Name         string
	Link         bool
	Confirmation string
}
type discordProvider interface {
	Origin() string
	Begin(binding string) (url, nonce string, err error)
	Cancel(nonce string)
	Preview(nonce string) *discordPreview
	PendingID(nonce string) string
	Confirm(nonce, binding, confirmation string) (id, name string, err error)
	Close()
}

// portalReply cookies: nil leaves a cookie unchanged and an empty value clears it.
type portalReply struct {
	Data    map[string]any
	Session *string
	Nonce   *string
}

// startDiscord is registered by the optional Discord sign-in file.
var startDiscord func(a *app) (discordProvider, error)

func accountOK() map[string]any { return map[string]any{"ok": true} }

func (a *app) startAccounts() {
	n := &a.night
	if strings.HasPrefix(n.Notice, discordOff) {
		n.Notice = ""
	}
	if startDiscord == nil {
		return
	}
	p, e := startDiscord(a)
	if e == nil && p != nil && !strings.HasPrefix(p.Origin(), "https://") {
		p.Close()
		e = errors.New("Use an HTTPS address in its settings.")
	}
	if e != nil {
		n.Notice = discordOff + e.Error()
	} else if p != nil {
		n.discord = p
	}
}

// stopAccounts ends every pending transfer and Discord session. Saved profiles stay.
func (a *app) stopAccounts() {
	a.night.accounts = accountManager{}
	if p := a.night.discord; p != nil {
		a.night.discord = nil
		p.Close()
	}
}

func (a *app) saveAccounts() error {
	if a.saveNights() != nil {
		return errAccountStorage
	}
	return nil
}

func (a *app) expireAccounts() {
	now := time.Now()
	for k, v := range a.night.accounts.transfers {
		if !now.Before(v.expires) {
			delete(a.night.accounts.transfers, k)
		}
	}
	for k, v := range a.night.accounts.sessions {
		if !now.Before(v.expires) {
			delete(a.night.accounts.sessions, k)
		}
	}
}

// endLinks cancels transfers and Discord browser sessions for one profile.
func (a *app) endLinks(p *nightProfile) {
	if p == nil {
		return
	}
	for k, v := range a.night.accounts.transfers {
		if v.member == p.ID {
			delete(a.night.accounts.transfers, k)
		}
	}
	for k, v := range a.night.accounts.sessions {
		if v.member == p.ID {
			delete(a.night.accounts.sessions, k)
		}
	}
}

func (a *app) endAccount(p *nightProfile) {
	if p != nil {
		a.endLinks(p)
		delete(a.night.accounts.seen, p.ID)
	}
}

// invitedBack keeps the reserved profile. A linked login and preferences don't carry over.
func (p *nightProfile) invitedBack() *nightProfile {
	if p == nil {
		return nil
	}
	return &nightProfile{ID: p.ID}
}

func (a *app) findProfile(match func(*nightProfile) bool) *nightGuest {
	for i := range a.night.Plans {
		for j := range a.night.Plans[i].Guests {
			g := &a.night.Plans[i].Guests[j]
			if g.Profile != nil && match(g.Profile) {
				return g
			}
		}
	}
	return nil
}
func (a *app) profileByID(id string) *nightGuest {
	return a.findProfile(func(p *nightProfile) bool { return p.ID == id })
}
func (a *app) profileByDiscord(id string) *nightGuest {
	if id == "" {
		return nil
	}
	return a.findProfile(func(p *nightProfile) bool { return p.DiscordID == id })
}

// guestSession finds the current home browser session. Unknown tokens return nil.
func (a *app) guestSession(token string) *nightGuest {
	if token == "" {
		return nil
	}
	hash, now := nightHash(token), time.Now().Unix()
	for i := range a.night.Plans {
		for j := range a.night.Plans[i].Guests {
			if g := &a.night.Plans[i].Guests[j]; g.Session == hash && g.Until > now {
				return g
			}
		}
	}
	return nil
}

func (a *app) rotateGuest(g *nightGuest) (string, error) {
	key := rand.Text()
	g.Session = nightHash(key)
	a.memberships(g.Profile, func(_ *nightPlan, m *nightGuest) {
		if m.Invite == "" {
			m.Session = g.Session
		}
	})
	if e := a.saveAccounts(); e != nil {
		return "", e
	}
	return key, nil
}

// accountEntry handles the two operations available without a home session.
func (a *app) accountEntry(q nightInput) (any, error) {
	if q.Op == "info" {
		return map[string]string{"signin": a.discordPage()}, nil
	}
	g, purpose, e := a.acceptTransfer(q.Ticket, q.Code, false, a.guestSession(q.Token))
	if e != nil {
		return nil, e
	}
	if purpose == "home" {
		now := time.Now()
		a.memberships(g.Profile, func(_ *nightPlan, m *nightGuest) {
			if m.Invite != "" {
				return
			}
			if m.Until <= now.Unix() {
				m.Trusted = false
			}
			m.Until = now.Add(accessLife).Unix()
		})
	}
	a.endLinks(g.Profile)
	key, e := a.rotateGuest(g)
	if e != nil {
		return nil, e
	}
	return map[string]string{"token": key}, nil
}

func (a *app) discordPage() string {
	if a.night.discord == nil {
		return ""
	}
	return a.night.discord.Origin() + "/friends"
}

// accountAction runs after guest has verified the session and its plan.
func (a *app) accountAction(g *nightGuest, q nightInput) (any, error) {
	switch q.Op {
	case "logout":
		a.endAccount(g.Profile)
		g.Session = ""
		a.memberships(g.Profile, func(_ *nightPlan, m *nightGuest) { m.Session = "" })
		return accountOK(), a.saveAccounts()
	case "save":
		if g.Profile != nil {
			return nil, errors.New("You already have a saved account here.")
		}
		g.Profile = &nightProfile{ID: rand.Text()}
		key, e := a.rotateGuest(g)
		return map[string]string{"token": key}, e
	}
	if g.Profile == nil {
		return nil, errAccountDenied
	}
	switch q.Op {
	case "delete":
		a.endAccount(g.Profile)
		a.memberships(g.Profile, func(_ *nightPlan, m *nightGuest) {
			m.Profile = nil
			m.Trusted = false
			m.Label = ""
			m.Favorite = false
			m.Session = ""
		})
		key, e := a.rotateGuest(g)
		return map[string]string{"token": key}, e
	case "visibility":
		g.Profile.Visible = q.Accept
		delete(a.night.accounts.seen, g.Profile.ID)
	case "unlink":
		a.endLinks(g.Profile)
		g.Profile.DiscordID, g.Profile.Discord = "", ""
	case "move", "connect":
		return a.newTransfer(q.Op, g.Session, g)
	default:
		return nil, errAccountDenied
	}
	return accountOK(), a.saveAccounts()
}

// accountView shows only this guest and the saved profiles that opted in on the same plan.
func (a *app) accountView(p *nightPlan, g *nightGuest) map[string]any {
	people := []map[string]any{}
	view := map[string]any{"saved": g.Profile != nil, "visible": false, "discord": "", "signin": a.discordPage(), "people": people}
	if g.Profile == nil {
		return view
	}
	view["visible"], view["discord"] = g.Profile.Visible, g.Profile.Discord
	if g.Profile.Visible {
		if a.night.accounts.seen == nil {
			a.night.accounts.seen = map[string]time.Time{}
		}
		a.night.accounts.seen[g.Profile.ID] = time.Now()
	}
	for i := range p.Guests {
		other := &p.Guests[i]
		if other == g || other.Profile == nil || !other.Profile.Visible || other.Session == "" || other.Until <= time.Now().Unix() {
			continue
		}
		people = append(people, map[string]any{"name": other.Name, "online": a.guestOnline(other)})
	}
	view["people"] = people
	return view
}

func (a *app) guestOnline(g *nightGuest) bool {
	if g.Profile == nil || !g.Profile.Visible || g.Session == "" || g.Until <= time.Now().Unix() {
		return false
	}
	seen, ok := a.night.accounts.seen[g.Profile.ID]
	return ok && time.Since(seen) < onlineFor
}

// hostPlans leaves out session hashes, profile IDs and Discord identities.
func (a *app) hostPlans() []map[string]any {
	plans := []map[string]any{}
	now := time.Now().Unix()
	for i := range a.night.Plans {
		p := &a.night.Plans[i]
		guests := []map[string]any{}
		for j := range p.Guests {
			g := &p.Guests[j]
			state := "Signed out"
			if g.Until <= now {
				state = "Expired"
			} else if g.Session != "" {
				state = "Connected"
			} else if g.Invite != "" {
				state = "Invited"
			}
			guests = append(guests, map[string]any{"Name": g.Name, "Reply": g.Reply, "Access": state, "Trusted": g.Trusted, "Saved": g.Profile != nil, "Online": a.guestOnline(g)})
		}
		plans = append(plans, map[string]any{"ID": p.ID, "World": p.World, "Title": p.Title, "Status": p.Status, "When": p.When, "Chat": p.Chat, "Guests": guests})
	}
	return plans
}

func (a *app) newTransfer(purpose, source string, g *nightGuest) (map[string]any, error) {
	a.expireAccounts()
	if a.night.url == "" || g == nil || g.Profile == nil || purpose == "connect" && a.night.discord == nil {
		return nil, errAccountDenied
	}
	if purpose == "home" && g.Profile.DiscordID == "" {
		return nil, errors.New("Link Discord before continuing at home.")
	}
	n, e := rand.Int(rand.Reader, big.NewInt(1000000))
	if e != nil {
		return nil, errors.New("Could not create a code. Try again.")
	}
	ticket, code := rand.Text(), fmt.Sprintf("%06d", n)
	m := &a.night.accounts
	for k, v := range m.transfers {
		if v.member == g.Profile.ID {
			delete(m.transfers, k)
		}
	}
	if m.transfers == nil {
		m.transfers = map[string]*accountTransfer{}
	}
	m.transfers[nightHash(ticket)] = &accountTransfer{expires: time.Now().Add(transferLife), member: g.Profile.ID, purpose: purpose, source: source, code: nightHash(ticket + code), tries: 5}
	link := a.night.url + "/#move=" + ticket
	if purpose == "connect" {
		link = a.discordPage() + "#connect=" + ticket
	}
	return map[string]any{"url": link, "code": code, "name": g.Name}, nil
}

// acceptTransfer consumes a ticket. The code shown on the first device is always required.
func (a *app) acceptTransfer(ticket, code string, remote bool, current *nightGuest) (*nightGuest, string, error) {
	a.expireAccounts()
	key := nightHash(ticket)
	t := a.night.accounts.transfers[key]
	if t == nil || (t.purpose == "connect") != remote {
		return nil, "", errAccountCode
	}
	t.tries--
	if t.tries <= 0 {
		delete(a.night.accounts.transfers, key)
	}
	if subtle.ConstantTimeCompare([]byte(t.code), []byte(nightHash(ticket+code))) != 1 {
		return nil, "", errAccountCode
	}
	if current != nil && (current.Profile == nil || current.Profile.ID != t.member) {
		return nil, "", errAccountSwitch
	}
	delete(a.night.accounts.transfers, key)
	g := a.profileByID(t.member)
	if g == nil {
		return nil, "", errAccountCode
	}
	if t.purpose == "home" {
		s, ok := a.night.accounts.sessions[t.source]
		if !ok || s.member != t.member || g.Profile.DiscordID == "" {
			return nil, "", errAccountCode
		}
	}
	// Look up an accepted membership. The first world in storage may have
	// expired even though the device still has another active world.
	var matched *nightGuest
	now := time.Now().Unix()
	a.memberships(g.Profile, func(_ *nightPlan, m *nightGuest) {
		if matched != nil || m.Invite != "" {
			return
		}
		if t.purpose == "home" || (m.Session != "" && m.Session == t.source && m.Until > now) {
			matched = m
		}
	})
	if matched == nil {
		return nil, "", errAccountCode
	}
	return matched, t.purpose, nil
}

func (a *app) portalGuest(session string) *nightGuest {
	a.expireAccounts()
	if session == "" {
		return nil
	}
	if s, ok := a.night.accounts.sessions[nightHash(session)]; ok {
		return a.profileByID(s.member)
	}
	return nil
}

func (a *app) portalLogin(g *nightGuest) portalReply {
	a.endLinks(g.Profile)
	if a.night.accounts.sessions == nil {
		a.night.accounts.sessions = map[string]portalSession{}
	}
	key, none := rand.Text(), ""
	a.night.accounts.sessions[nightHash(key)] = portalSession{time.Now().Add(portalLife), g.Profile.ID}
	return portalReply{Data: accountOK(), Session: &key, Nonce: &none}
}

// accountPortal serves the optional HTTPS sign-in page. It has no game or host actions.
// The caller must not hold a.gate. A nil body reads the current state.
func (a *app) accountPortal(session, nonce string, body []byte) (portalReply, error) {
	a.gate.Lock()
	defer a.gate.Unlock()
	provider := a.night.discord
	if provider == nil {
		return portalReply{}, errAccountDenied
	}
	g := a.portalGuest(session)
	if body == nil {
		return portalReply{Data: a.portalView(provider, g, nonce)}, nil
	}
	var q map[string]string
	if json.Unmarshal(body, &q) != nil {
		return portalReply{}, errors.New("Choose an action.")
	}
	fields := func(names ...string) bool {
		for _, name := range names {
			if _, ok := q[name]; !ok {
				return false
			}
		}
		return len(q) == len(names)+1
	}
	binding, none := "", ""
	if g != nil {
		binding = nightHash(session)
	}
	switch action := q["action"]; {
	case action == "bridge" && fields("token", "code"):
		target, _, e := a.acceptTransfer(q["token"], q["code"], true, g)
		if e != nil {
			return portalReply{}, e
		}
		provider.Cancel(nonce)
		return a.portalLogin(target), nil
	case action == "discord" && fields():
		if g != nil && g.Profile.DiscordID != "" {
			return portalReply{}, errors.New("Unlink the previous Discord account at home first.")
		}
		link, proof, e := provider.Begin(binding)
		if e != nil {
			return portalReply{}, e
		}
		return portalReply{Data: map[string]any{"url": link}, Nonce: &proof}, nil
	case action == "cancel" && fields():
		provider.Cancel(nonce)
		return portalReply{Data: accountOK(), Nonce: &none}, nil
	case action == "confirm" && fields("confirmation"):
		id, name, e := provider.Confirm(nonce, binding, q["confirmation"])
		if e != nil {
			return portalReply{}, e
		}
		if id == "" {
			return portalReply{}, errAccountDenied
		}
		linked := a.profileByDiscord(id)
		if g == nil {
			if linked == nil {
				return portalReply{}, errors.New("Link Discord from your invited Game Harbor profile at home first.")
			}
			return a.portalLogin(linked), nil
		}
		if linked != nil || g.Profile.DiscordID != "" {
			return portalReply{}, errors.New("That account is already linked. Check your profile at home.")
		}
		g.Profile.DiscordID, g.Profile.Discord = id, name
		if e = a.saveAccounts(); e != nil {
			return portalReply{}, e
		}
		return a.portalLogin(g), nil
	case action == "logout" && fields():
		provider.Cancel(nonce)
		if g != nil {
			a.endLinks(g.Profile)
		}
		return portalReply{Data: accountOK(), Session: &none, Nonce: &none}, nil
	case action == "home" && fields():
		data, e := a.newTransfer("home", binding, g)
		return portalReply{Data: data}, e
	}
	return portalReply{}, errAccountDenied
}

func (a *app) portalView(provider discordProvider, g *nightGuest, nonce string) map[string]any {
	view := map[string]any{"me": nil, "confirmation": nil}
	if g != nil {
		view["me"] = map[string]string{"name": g.Name, "discord": g.Profile.Discord}
	}
	if p := provider.Preview(nonce); p != nil {
		harbor := ""
		if !p.Link {
			if linked := a.profileByDiscord(provider.PendingID(nonce)); linked != nil {
				harbor = linked.Name
			}
		}
		view["confirmation"] = map[string]any{"name": p.Name, "link": p.Link, "confirmation": p.Confirmation, "harbor": harbor}
	}
	return view
}
