package main

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	_ "embed"
	"encoding/json"
	"errors"
	"fmt"
	"gameharbor/windows/internal/minecraft"
	"gameharbor/windows/internal/preflight"
	"net"
	"net/http"
	"net/netip"
	"os"
	"path/filepath"
	"strings"
	"time"
	"unicode/utf8"
)

//go:embed guest.html
var guestHTML string

type nightGuest struct {
	Label                        string
	Favorite                     bool
	Name, Invite, Session, Reply string
	Until                        int64
	Trusted                      bool
	Profile                      *nightProfile `json:",omitempty"`
}
type nightPlan struct {
	ID, World, Title, Signature, Status string
	When                                int64
	Guests                              []nightGuest
	Chat                                []string
}
type nightManager struct {
	Plans                []nightPlan
	loaded, auto         bool
	url, active, restart string
	server               *http.Server
	bound                preflight.Network
	since                time.Time
	Notice               string
	accounts             accountManager
	discord              discordProvider
}
type nightInput struct {
	ID, Name, World, Text, Token, Op, Story string
	Ticket, Code, Previous                  string
	Data                                    json.RawMessage
	When                                    int64
	Accept                                  bool
}

func nightHash(v any) string     { b, _ := json.Marshal(v); return fmt.Sprintf("%x", sha256.Sum256(b)) }
func (a *app) nightFile() string { return filepath.Join(a.home, "nights.json") }
func (a *app) readNights() error {
	n := &a.night
	if n.loaded {
		return nil
	}
	b, e := os.ReadFile(a.nightFile())
	if e == nil {
		if e = json.Unmarshal(b, &n.Plans); e != nil {
			return e
		}
	} else if !os.IsNotExist(e) {
		return e
	}
	profiles := map[string]*nightProfile{}
	for i := range n.Plans {
		for j := range n.Plans[i].Guests {
			g := &n.Plans[i].Guests[j]
			if g.Profile == nil {
				continue
			}
			if prior := profiles[g.Profile.ID]; prior != nil {
				g.Profile = prior
			} else {
				profiles[g.Profile.ID] = g.Profile
			}
		}
	}
	n.loaded = true
	return nil
}
func (a *app) saveNights() error {
	// After a failed save the plans are cleared. Never write that over the file.
	if !a.night.loaded {
		return errors.New("Reload Game Night before saving.")
	}
	e := writeValheim(a.nightFile(), a.night.Plans)
	if e != nil {
		a.night.loaded = false
		a.night.Plans = nil
		a.pauseLAN()
	}
	return e
}
func (a *app) nightWorld(id string) (minecraft.World, error) {
	ws, _ := minecraft.Library(a.home)
	for _, w := range ws {
		if w.ID == id && w.Generated(a.home) {
			return w, nil
		}
	}
	return minecraft.World{}, errors.New("Start and save this Minecraft world first.")
}
func (a *app) nights(op, payload string) (any, error) {
	if err := a.readNights(); err != nil {
		return nil, err
	}
	n := &a.night
	var q nightInput
	if json.Unmarshal([]byte(payload), &q) != nil {
		return nil, errors.New("Invalid request")
	}
	link := ""
	if (op == "get" || op == "invite") && n.server != nil {
		c, err := preflight.Load(a.home)
		if err != nil || c.Network != n.bound || preflight.ValidateNetwork(n.bound) != nil {
			a.pauseLAN()
			return map[string]any{"plans": a.hostPlans(), "url": "", "link": "", "notice": "Home sharing paused because the selected network changed or is unavailable. Check your home network, then turn sharing on again."}, nil
		}
	}
	switch op {
	case "enable":
		if e := a.enableLAN(); e != nil {
			return nil, e
		}
	case "pause":
		a.pauseLAN()
	case "get":
	case "create":
		w, e := a.nightWorld(q.World)
		if e != nil {
			return nil, e
		}
		if !q.Accept || len(n.Plans) >= 50 || q.When != 0 && q.When <= time.Now().Unix() {
			return nil, errors.New("Accept the terms and choose a future time or Open Door. Keep at most 50 plans.")
		}
		if w.Anyone || len(w.Players) == 0 {
			return nil, errors.New("Save this world with a list of Minecraft players before giving start permission.")
		}
		if (bundledLoader(w.Pack) || len(w.Pack.Mods) > 0) && a.window.Message("Trust server mods?", modConsent(w.Pack, true), 0x134) != 6 {
			return nil, errors.New("Cancelled")
		}
		n.Plans = append(n.Plans, nightPlan{ID: rand.Text(), World: w.ID, Title: w.Name, Signature: nightHash(w), When: q.When, Status: "Ready"})
	default:
		i := 0
		for i < len(n.Plans) && n.Plans[i].ID != q.ID {
			i++
		}
		if i == len(n.Plans) {
			return nil, errors.New("Plan no longer available")
		}
		p := &n.Plans[i]
		q.Name = strings.TrimSpace(q.Name)
		j := 0
		for j < len(p.Guests) && !strings.EqualFold(p.Guests[j].Name, q.Name) {
			j++
		}
		switch op {
		case "remove":
			for _, g := range p.Guests {
				a.endAccount(g.Profile)
			}
			n.Plans = append(n.Plans[:i], n.Plans[i+1:]...)
		case "chat":
			if !p.chat("Host", q.Text) {
				return nil, errors.New("Enter up to 500 characters")
			}
		case "invite":
			if n.url == "" {
				return nil, errors.New("Turn on home sharing first.")
			}
			w, e := a.nightWorld(p.World)
			if e != nil {
				return nil, e
			}
			found := false
			for _, name := range w.Players {
				if strings.EqualFold(q.Name, name) {
					found = true
					q.Name = name
				}
			}
			if !found {
				return nil, errors.New("Choose a player on this world's saved player list.")
			}
			key := rand.Text()
			link = n.url + "/#" + key
			if j == len(p.Guests) {
				p.Guests = append(p.Guests, nightGuest{})
			}
			// A new invitation keeps the reserved profile and drops trust, sessions and Discord.
			old := p.Guests[j].Profile
			a.endAccount(old)
			p.Guests[j] = nightGuest{Name: q.Name, Invite: nightHash(key), Until: time.Now().Add(24 * time.Hour).Unix(), Profile: a.reserveAgain(old)}
		case "trust", "revoke":
			if j == len(p.Guests) {
				return nil, errors.New("Unknown player")
			}
			if op == "revoke" {
				a.endAccount(p.Guests[j].Profile)
				p.Guests = append(p.Guests[:j], p.Guests[j+1:]...)
			} else if p.When == 0 && (p.Guests[j].Session != "" || p.Guests[j].Trusted) {
				p.Guests[j].Trusted = !p.Guests[j].Trusted
			} else {
				return nil, errors.New("Wait until your friend opens the invitation.")
			}
		default:
			return nil, errors.New("Unknown action")
		}
	}
	if op != "get" {
		if e := a.saveNights(); e != nil {
			return nil, e
		}
	}
	return map[string]any{"plans": a.hostPlans(), "url": n.url, "link": link, "notice": n.Notice}, nil
}
func (p *nightPlan) chat(name, text string) bool {
	text = strings.TrimSpace(text)
	if text == "" || utf8.RuneCountInString(text) > 500 {
		return false
	}
	p.Chat = append(p.Chat, name+": "+text)
	if len(p.Chat) > 60 {
		p.Chat = p.Chat[1:]
	}
	return true
}
func (a *app) pauseLAN() {
	a.stopAccounts()
	if s := a.night.server; s != nil {
		a.night.server = nil
		a.night.bound = preflight.Network{}
		a.night.url = ""
		s.Close()
	}
}
func (a *app) enableLAN() error {
	c, e := preflight.Load(a.home)
	if e != nil || preflight.ValidateNetwork(c.Network) != nil {
		return errors.New("Select a home network first.")
	}
	a.pauseLAN()
	addr := c.Network.Address.String()
	var l net.Listener
	// Keep alternate home ports within the invitation reader’s allowed range.
	for port := 18880; port <= 18889; port++ {
		l, e = net.Listen("tcp4", fmt.Sprintf("%s:%d", addr, port))
		if e == nil {
			break
		}
	}
	if e != nil {
		return e
	}
	host := l.Addr().String()
	origin := "http://" + host
	s := &http.Server{ReadTimeout: 15 * time.Second, WriteTimeout: 120 * time.Second, IdleTimeout: 15 * time.Second, MaxHeaderBytes: 8192}
	s.Handler = http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		ip, err := netip.ParseAddrPort(r.RemoteAddr)
		if err != nil || !c.Network.Subnet.Contains(ip.Addr()) || r.Host != host || r.URL.Path != "/" {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Cache-Control", "no-store")
		w.Header().Set("Referrer-Policy", "no-referrer")
		w.Header().Set("Content-Security-Policy", "default-src 'none'; connect-src 'self'; img-src data:; script-src 'unsafe-inline'; style-src 'unsafe-inline'; frame-ancestors 'none'")
		if r.Method == "GET" {
			w.Header().Set("Content-Type", "text/html; charset=utf-8")
			fmt.Fprint(w, guestHTML+"<script>"+storyJS+"</script>")
			return
		}
		var q nightInput
		if r.Method != "POST" || r.Header.Get("Origin") != origin || r.Header.Get("Content-Type") != "application/json" || json.NewDecoder(http.MaxBytesReader(w, r.Body, 7<<20)).Decode(&q) != nil {
			http.NotFound(w, r)
			return
		}
		// A slow guest must not hold the dashboard while the reply is sent.
		reply, active := a.guestReply(r.Context(), s, q)
		if !active {
			return
		}
		w.Header().Set("Content-Type", "application/json")
		w.Write(reply)
	})
	a.night.server = s
	a.night.bound = c.Network
	a.night.url = origin
	go s.Serve(l)
	a.startAccounts()
	return nil
}
func (a *app) guestReply(ctx context.Context, s *http.Server, q nightInput) ([]byte, bool) {
	// Native dialogs can hold the dashboard lock indefinitely. Never queue a
	// one-use acceptance until after the client has given up.
	if !a.gate.TryLock() {
		wait, cancel := context.WithTimeout(ctx, 2*time.Second)
		defer cancel()
		tick := time.NewTicker(25 * time.Millisecond)
		defer tick.Stop()
		for !a.gate.TryLock() {
			select {
			case <-wait.Done():
				return []byte(`{"busy":true,"error":"Host is busy. Try again shortly. For an invitation, reopen the original link."}`), true
			case <-tick.C:
			}
		}
		ctx = wait
	}
	defer a.gate.Unlock()
	if ctx.Err() != nil || a.night.server != s {
		return nil, false
	}
	v, e := a.guest(q)
	if e != nil {
		v = map[string]string{"error": e.Error()}
	}
	reply, e := json.Marshal(v)
	if e != nil {
		return []byte(`{"error":"Unable to prepare the reply."}`), true
	}
	return append(reply, '\n'), true
}
func (a *app) guest(q nightInput) (any, error) {
	if q.Op == "info" || q.Op == "bridge" {
		return a.accountEntry(q)
	}
	hash := nightHash(q.Token)
	for i := range a.night.Plans {
		p := &a.night.Plans[i]
		for j := range p.Guests {
			g := &p.Guests[j]
			if g.Until <= time.Now().Unix() {
				continue
			}
			if q.Op == "accept" && hash == g.Invite {
				return a.acceptPlan(p, g, q)
			}
			if g.Session != hash || q.ID != "" && q.ID != p.ID {
				continue
			}
			switch q.Op {
			case "preference":
				return a.renamePlan(g, q)
			case "logout", "save", "delete", "visibility", "unlink", "move", "connect":
				return a.accountAction(g, q)
			case "story":
				return a.guestStory(p.World, g.Name, q.Story, string(q.Data))
			case "start":
				if !g.Trusted || p.When != 0 {
					return nil, errors.New("Ask the host for Open Door access.")
				}
				if e := a.launchNight(p); e != nil {
					return nil, e
				}
			case "reply":
				if q.Text != "Going" && q.Text != "Maybe" && q.Text != "Can't go" {
					return nil, errors.New("Unknown response")
				}
				g.Reply = q.Text
			case "chat":
				if !p.chat(g.Name, q.Text) {
					return nil, errors.New("Enter a short message.")
				}
			case "get":
			default:
				return nil, errors.New("Unknown action")
			}
			if q.Op != "get" {
				if e := a.saveNights(); e != nil {
					return nil, e
				}
			}
			state := p.Status
			if a.world.ID == p.World {
				st := a.host.Status()
				state = st.State + " " + st.Address
			}
			return map[string]any{"plan": p.ID, "plans": a.worldChoices(g), "title": p.Title, "when": p.When, "status": state, "chat": p.Chat, "reply": g.Reply, "trusted": g.Trusted, "name": g.Name, "account": a.accountView(p, g)}, nil
		}
	}
	return nil, errors.New("Ask the host for a new private invitation.")
}
func (a *app) launchNight(p *nightPlan) error {
	a.finished()
	if !a.minecraftIdle() {
		return errors.New("A server is already active.")
	}
	w, e := a.nightWorld(p.World)
	if e != nil {
		return e
	}
	if nightHash(w) != p.Signature || w.Anyone {
		return errors.New("Settings changed. Ask the host to make a new plan.")
	}
	if e = a.startApproved(w, strings.Join(w.Players, ","), false, true); e != nil {
		return e
	}
	a.night.auto = true
	a.night.active = p.ID
	a.night.since = time.Time{}
	p.Status = "Starting"
	return nil
}
func (a *app) finished() {
	if a.world.ID == "" || !a.minecraftIdle() {
		return
	}
	if a.night.auto && a.readNights() == nil {
		for i, p := range a.night.Plans {
			if p.ID == a.night.active {
				a.night.Plans[i].Status = a.host.Status().State
			}
		}
		a.saveNights()
	}
	if !a.trialActive() && a.world.Generated(a.home) {
		if e := a.captureStory(a.world); e != nil {
			a.night.Notice = e.Error()
		}
	}
	id := a.world.ID
	a.world = minecraft.World{}
	a.night.auto = false
	if sig := a.night.restart; sig != "" {
		a.night.restart = ""
		a.restartWorld(id, sig)
	}
}
func (a *app) nightLoop(done <-chan struct{}) {
	t := time.NewTicker(20 * time.Second)
	defer t.Stop()
	for {
		select {
		case <-done:
			return
		case now := <-t.C:
			a.gate.Lock()
			a.tickNight(now)
			a.gate.Unlock()
		}
	}
}
func (a *app) tickNight(now time.Time) {
	a.finished()
	n := &a.night
	if n.auto && a.host.Status().State == "running" {
		if n.since.IsZero() {
			n.since = now
		}
		if now.Sub(n.since) >= 20*time.Minute && a.host.PollEmpty() {
			a.host.Save()
			a.host.Stop()
		}
	}
	if n.server == nil {
		return
	}
	for i := range n.Plans {
		p := &n.Plans[i]
		if p.When == 0 || p.Status != "Ready" || now.Unix() < p.When-600 {
			continue
		}
		going := false
		for _, g := range p.Guests {
			if g.Until > now.Unix() && g.Reply == "Going" {
				going = true
			}
		}
		if now.Unix() > p.When+600 {
			p.Status = "Missed"
		} else if going && a.minecraftIdle() {
			// A busy host may free up during the remaining start window.
			if e := a.launchNight(p); e != nil {
				p.Status = e.Error()
			}
		} else {
			continue
		}
		if a.saveNights() != nil {
			return
		}
	}
}
