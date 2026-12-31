// Package social implements the Game Harbor community service.
package social

import (
	"crypto/rand"
	"crypto/sha256"
	"gameharbor/windows/internal/customsync"

	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"sort"
	"strings"
	"sync"
	"time"
	"unicode"
)

type Request struct {
	Carry                                                      *UpdateSelection `json:",omitempty"` // local install only
	PendingSync                                                string           `json:",omitempty"`
	SyncApproval                                               string           `json:",omitempty"` // desktop only
	ActiveSync                                                 string           `json:",omitempty"`
	syncManifest                                               string           // second authenticated frame only
	MemoryGB                                                   int              `json:",omitempty"` // local Fabric trial only
	Op, Key, Name, Avatar, Minecraft, Target, Text, ID, Device string
	Visible                                                    bool
	Reasons                                                    bool `json:",omitempty"` // stream: reply with a streamReply
	Permanent                                                  bool `json:",omitempty"` // share: use the reserved name or port
	Room                                                       Room
	Active                                                     []string
	SyncConfigs                                                []string       `json:",omitempty"` // selectSync, desktop only
	SyncAdditions                                              []string       `json:",omitempty"` // selectSync, desktop only
	Mappings                                                   []GuestMapping `json:",omitempty"` // guestMap
	SamePorts                                                  bool           `json:",omitempty"` // guestMap
	PrismPlayer                                                string         `json:",omitempty"` // local play and installPack only
	Custom                                                     *CustomRequest `json:",omitempty"` // shareCustom, never sent on
	UseCurse                                                   bool           `json:",omitempty"` // prepareSync with a profile or supplyPack, desktop only
	ManualOK                                                   bool           `json:",omitempty"` // installPack, desktop only
}
type Room struct {
	modsDir                               string // supplied only by the local supervisor, never serialized
	CustomSync                            bool   `json:",omitempty"`
	Workshop                              string `json:",omitempty"`
	World                                 string `json:",omitempty"`
	Requirements                          string `json:",omitempty"`
	Loader                                string `json:",omitempty"`
	LoaderVersion                         string `json:",omitempty"`
	Game, Session, Version, Pack, Address string
	Relay                                 bool
}
type Person struct {
	Name, Avatar, Minecraft string
	Online                  bool
}
type device struct {
	Owner, Label, ID string
	Expires          int64
}
type account struct {
	MinecraftLink *minecraftProfile `json:",omitempty"`
	Person
	Visible                     bool
	RegistrationHash, FriendKey string
	FriendUntil                 int64
	Recovery, Link, Pending     string
	Until                       int64
	Relations                   map[string]string
	Muted                       map[string]bool
	Permanent                   *reservation `json:",omitempty"`
}
type Message struct {
	From, Text string
	At         int64
}
type Thread struct {
	ID, Title string
	Members   []string
	Messages  []Message
	Unread    map[string]int
}
type Invite struct {
	CustomDigest                    string `json:",omitempty"`
	CustomManifest                  string `json:",omitempty"` // stored only, stripped from every view
	ID, From, To, Source, Recipient string
	Room                            Room
	Until                           int64
	Accepted                        bool
	Link                            string `json:",omitempty"` // view only: a link state, never saved

	guest bool // made on this device from a guest link, never received or saved
}
type database struct {
	Signups []publicSignup `json:",omitempty"`
	Users   map[string]*account
	Devices map[string]device
	Threads map[string]*Thread
	Invites map[string]*Invite
}
type Hub struct {
	uncappedSource     string
	minecraftLinks     *minecraftLinks
	public             bool
	mu                 sync.Mutex
	db                 database
	file, registration string
	last               map[string]int64
	rate               map[string][]int64
	registrations      []int64
	signupAttempts     map[string][]int64
	relay              Relay
	meter              *publicMeter // nil for private communities
	resuming           map[string]int64
	gate               *minecraftGate // nil without guest addresses
	lookups            guestLookups
	guestPacksOff      bool // the operator paused new guest mod setup
}
type View struct {
	GuestSync                          bool            `json:",omitempty"` // the service accepts mcShareCustom
	GuestToken                         string          `json:",omitempty"` // answer to mcShareCustom, for the host only
	GuestPack                          *GuestPack      `json:",omitempty"` // answer to guestPack
	SupportsConfigs                    bool            `json:",omitempty"` // supports the c1 switch list
	SyncPolicyVersion                  int             `json:",omitempty"` // 2 adds early Fabric and more NeoForge versions
	SupportsSync                       bool            `json:",omitempty"`
	SyncLoaders                        []string        `json:",omitempty"` // absent on services that accept Fabric only
	SyncManual                         bool            `json:",omitempty"` // the service accepts lists with manual downloads
	SyncManualOnly                     bool            `json:",omitempty"` // the service accepts lists without any Modrinth file
	CustomManifest                     string          `json:",omitempty"` // only the accepting device can fetch this on review
	PermanentDomain                    string          `json:",omitempty"` // set when this account may reserve an address
	PermanentAddress                   string          `json:",omitempty"`
	PermanentPort                      string          `json:",omitempty"`
	GuestPorts                         bool            `json:",omitempty"`
	GuestAddress                       string          `json:",omitempty"`
	Mappings                           *MappingSupport `json:",omitempty"` // the service accepts guestMap
	Mapped                             *MappedShare    `json:",omitempty"` // answer to guestMap
	MinecraftSharing                   bool            `json:",omitempty"`
	MinecraftAddress                   string          `json:",omitempty"`
	Public                             bool
	Me                                 Person
	Visible                            bool
	Friends                            []Person
	Incoming, Outgoing, Blocked, Muted []string
	Devices                            []device
	Current                            string
	Threads                            []Thread
	Invites                            []Invite
	Unread, Alerts                     int
	Secret, Token, Error               string
	FriendCodes, CanShare, PendingCode bool
	FriendPass                         string
	Capacity                           string `json:",omitempty"` // answer to the capacity request
}

func secret() string       { return rand.Text() }
func hash(s string) string { return fmt.Sprintf("%x", sha256.Sum256([]byte(s))) }
func save(file string, data any) error {
	b, e := json.Marshal(data)
	if e != nil {
		return e
	}
	f, e := os.CreateTemp(filepath.Dir(file), ".harbor-*")
	if e != nil {
		return e
	}
	defer os.Remove(f.Name())
	_, e = f.Write(b)
	if e == nil {
		e = f.Sync()
	}
	ce := f.Close()
	if e != nil {
		return e
	}
	if ce != nil {
		return ce
	}
	return os.Rename(f.Name(), file)
}
func openHub(root, key string) (*Hub, error) {
	h := &Hub{file: filepath.Join(root, "community.json"), registration: key, last: map[string]int64{}, rate: map[string][]int64{}}
	h.db = database{nil, map[string]*account{}, map[string]device{}, map[string]*Thread{}, map[string]*Invite{}}
	b, e := os.ReadFile(h.file)
	if !os.IsNotExist(e) {
		if e != nil {
			return nil, e
		}
		if e = json.Unmarshal(b, &h.db); e != nil {
			return nil, e
		}
	}
	// After restart no saved address or relay can be used until the same
	// host device confirms that the original game session is still running.
	h.resuming = map[string]int64{}
	if h.db.Invites == nil {
		h.db.Invites = map[string]*Invite{}
	}
	now := time.Now().Unix()
	for id, i := range h.db.Invites {
		if i == nil || i.ID != id || i.Source == "" || i.Room.Session == "" || i.Until <= now {
			delete(h.db.Invites, id)
			continue
		}
		i.Link = ""
		h.resuming[id] = now + hostGrace
	}
	return h, nil
}
func valid(s string, n int) bool {
	return strings.TrimSpace(s) != "" && len([]rune(s)) <= n && strings.IndexFunc(s, func(r rune) bool { return !unicode.IsPrint(r) }) < 0
}

var username = regexp.MustCompile("^[a-zA-Z0-9_]{3,24}$")
var mc = regexp.MustCompile("^[a-zA-Z0-9_]{3,16}$")
var icons = []string{"⚓", "🌊", "🌙", "🦊", "🐙", "🐳", "🌲", "🚀"}
var denied = errors.New("That action is unavailable. Refresh and try again.")
var expired = errors.New("Sign in again using a device link or recovery code.")

func (h *Hub) removeInvite(id string) {
	delete(h.db.Invites, id)
	h.relay.CloseInvite(id)
}
func (h *Hub) drop(key string) {
	d, ok := h.db.Devices[key]
	if !ok {
		return
	}
	if owner := h.db.Users[d.Owner]; owner != nil && owner.Pending == key {
		owner.Pending = ""
	}
	delete(h.db.Devices, key)
	delete(h.last, key)
	h.cutDevice(key)
	for id, i := range h.db.Invites {
		if d.ID != "" && (i.Source == d.ID || i.Recipient == d.ID) {
			h.removeInvite(id)
		}
	}
}

const hostGrace = 180 // seconds
func (h *Hub) prune(now int64) bool {
	dirty := false
	for id := range h.resuming {
		if h.db.Invites[id] == nil {
			delete(h.resuming, id)
		}
	}
	for k, d := range h.db.Devices {
		if d.Expires <= now {
			h.drop(k)
			dirty = true
		}
	}
	for id, i := range h.db.Invites {
		pending := h.resuming[id]
		if i.Until <= now || pending != 0 && pending <= now || pending == 0 && !h.reachable(i, now) {
			h.removeInvite(id)
			dirty = true
		}
	}
	return dirty
}

// Keep presence responsive, but give a running game time to survive missed
// heartbeats. Explicit session changes, revocation and expiry still win.
func (h *Hub) reachable(i *Invite, now int64) bool {
	return h.resuming[i.ID] == 0 && (h.onlineSince(i.Source, now-hostGrace) || h.relay.connected(i.ID))
}
func (h *Hub) online(id string, now int64) bool {
	return h.onlineSince(id, now-35)
}
func (h *Hub) onlineSince(id string, since int64) bool {
	for k, d := range h.db.Devices {
		if d.ID == id && h.last[k] > since {
			return true
		}
	}
	return false
}

// capacity answers before anything is pruned, confirmed, counted or marked seen.
func (h *Hub) capacity(token string) (View, error) {
	now := time.Now()
	d, ok := h.db.Devices[hash(token)]
	if !ok || d.Expires <= now.Unix() {
		return View{}, expired
	}
	v := View{Public: h.public, Capacity: capacityOK}
	if h.meter != nil && h.meter.spent(now, d.Owner) {
		v.Capacity = linkMonth
	} else if !h.relay.room(d.Owner) {
		v.Capacity = linkBusy
	}
	return v, nil
}

const capacityOK = "ok"

// link describes the relay path of an accepted invite to its two devices.
func (h *Hub) link(i *Invite, now int64) string {
	ready, host, failure := h.relay.status(i.ID)
	switch {
	case ready:
		return linkReady
	case h.resuming[i.ID] != 0 || !host && !h.online(i.Source, now):
		return linkOffline
	case failure != "":
		return failure
	}
	return linkWaiting
}
func (h *Hub) apply(token string, q Request, source string) (View, error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if q.Op == "inviteCustom" {
		if q.syncManifest == "" {
			return View{}, denied
		}
		q.Op = "invite" // apply all existing invite checks and public limits
	} else if q.syncManifest != "" {
		return View{}, denied
	}
	if q.Op == "capacity" {
		return h.capacity(token)
	}
	now := time.Now().Unix()
	dirty := h.prune(now)
	var recovered device
	key := hash(token)
	// Reject unauthenticated operations before allocating a database snapshot.
	if _, ok := h.db.Devices[key]; !ok && q.Op != "register" && q.Op != "recover" && q.Op != "link" {
		return View{}, expired
	}
	if h.public && q.Op == "register" {
		if e := h.admitSignup(source, now); e != nil {
			return View{}, e
		}
	}
	var before []byte
	if q.Op != "poll" && q.Op != "heartbeat" || dirty {
		before, _ = json.Marshal(h.db)
	}
	v := View{Public: h.public}
	var e error
	if q.Op == "register" || q.Op == "link" || q.Op == "recover" {
		v.Token, e = h.signin(q, now)
		if e == nil && h.public && q.Op == "register" {
			e = h.recordSignup(source, now)
		}
		key = hash(v.Token)
		dirty = true
	} else if d, ok := h.db.Devices[key]; !ok {
		return View{}, expired
	} else {
		// Check the limit before activation can revoke devices and rotate
		// the recovery code. A refused request must leave recovery pending.
		if q.Op != "poll" && q.Op != "heartbeat" {
			stamp := h.rate[d.Owner]
			if len(stamp) >= 15 && stamp[0] > now-10 {
				return View{}, errors.New("Please wait a moment before trying again.")
			}
			h.rate[d.Owner] = append(stamp[max(0, len(stamp)-14):], now)
		}
		if user := h.db.Users[d.Owner]; user.Pending == key {
			recovered = d
			if before == nil {
				before, _ = json.Marshal(h.db)
			}
			dirty = true
			user.Pending = ""
			user.Recovery = ""
			user.Link = ""
			for k, old := range h.db.Devices {
				if old.Owner == d.Owner && k != key {
					h.drop(k)
				}
			}
			v.Secret = secret()
			user.Recovery = hash(v.Secret)
		}
		if d.Expires < now+150*86400 {
			if before == nil {
				before, _ = json.Marshal(h.db)
			}
			dirty = true
			d.Expires = now + 180*86400
			h.db.Devices[key] = d
		}
		if q.Op == "heartbeat" && !dirty {
			h.last[key] = now
			return v, nil
		}
		if q.Op == "poll" || q.Op == "heartbeat" {
			for id, i := range h.db.Invites {
				if q.Op == "poll" && i.Source == d.ID {
					if i.CustomDigest != "" && i.Room.Session == q.PendingSync && slices.Contains(q.Active, i.Room.Session) {
						if h.resuming == nil {
							h.resuming = map[string]int64{}
						}
						if h.resuming[id] == 0 {
							h.resuming[id] = now + hostGrace
						}
						continue
					}
					if slices.Contains(q.Active, i.Room.Session) && (i.CustomDigest == "" || i.CustomDigest == q.ActiveSync) {
						delete(h.resuming, id)
						continue
					}
					if before == nil {
						before, _ = json.Marshal(h.db)
					}
					h.removeInvite(id)
					dirty = true
				}
			}
		} else {
			dirty = true
			e = h.change(d, key, q, &v, now)
		}
	}
	if q.Op == "register" && e == nil {
		v.Secret = secret()
		h.db.Users[h.db.Devices[key].Owner].Recovery = hash(v.Secret)
	}
	if dirty {
		if e == nil {
			e = save(h.file, h.db)
		}
		if e != nil {
			h.db = database{}
			_ = json.Unmarshal(before, &h.db)
			return View{}, e
		}
	}
	if recovered.ID != "" && h.minecraftLinks != nil {
		// Only a committed recovery activation can authorize a lost-account unlink.
		h.minecraftLinks.recoveredLocked(recovered)
	}
	if _, ok := h.db.Devices[key]; ok && q.Op != "recover" {
		h.last[key] = now
		h.view(key, &v, now)
		if q.Op == "poll" && q.ID != "" {
			i := h.db.Invites[q.ID]
			if i != nil && i.Accepted && i.To == h.db.Devices[key].Owner && i.Recipient == h.db.Devices[key].ID && h.resuming[i.ID] == 0 {
				v.CustomManifest = i.CustomManifest
			}
		}
	}
	return v, nil
}
func (h *Hub) signin(q Request, now int64) (string, error) {
	name := strings.ToLower(q.Name)
	if !username.MatchString(name) || !valid(q.Device, 60) {
		return "", errors.New("Use 3–24 letters, digits or underscores for your username.")
	}
	u := h.db.Users[name]
	switch q.Op {
	case "register":
		if q.Minecraft != "" && !mc.MatchString(q.Minecraft) {
			return "", errors.New("Use your Minecraft Java player name or leave it blank.")
		}
		if h.registration == "" {
			return "", denied
		}
		var sponsor *account
		if h.public && q.Key != publicRegister || !h.public && q.Key != h.registration {
			if strings.HasPrefix(q.Key, "friend-") {
				k := hash(q.Key)
				for _, a := range h.db.Users {
					if a.FriendKey == k && a.FriendUntil > now && a.RegistrationHash == hash(h.registration) {
						sponsor = a
						break
					}
				}
			}
			if sponsor == nil {
				return "", errors.New("That code is incorrect, expired or already used. Ask your friend for a new code.")
			}
		}
		if !h.public {
			if len(h.registrations) >= 10 && h.registrations[0] > now-60 {
				return "", errors.New("Wait a minute before creating another account.")
			}
			h.registrations = append(h.registrations[max(0, len(h.registrations)-9):], now)
		}
		if u != nil {
			return "", errors.New("That username is already taken here.")
		}
		if len(h.db.Users) >= 250 {
			return "", errors.New("This community is full.")
		}
		u = &account{Person: Person{Name: name, Avatar: icons[0]}, Relations: map[string]string{}, Muted: map[string]bool{}}
		u.Minecraft = q.Minecraft
		if h.public {
			u.RegistrationHash = hash(h.registration)
		}
		if sponsor == nil {
			u.RegistrationHash = hash(h.registration)
		} else {
			// Only the intended host can approve a game invitation. A friend code
			// grants a fresh account and mutual friendship, never access to a world.
			sponsor.FriendKey = ""
			sponsor.FriendUntil = 0
			u.Relations[sponsor.Name] = "friend"
			sponsor.Relations[name] = "friend"
		}
		h.db.Users[name] = u
	case "link":
		if u == nil || u.Link != hash(q.Key) || u.Until <= now {
			return "", denied
		}
		u.Link = ""
	case "recover":
		if u == nil || u.Recovery != hash(q.Key) {
			return "", denied
		}
		if u.Pending != "" {
			h.drop(u.Pending)
		}
	}
	count := 0
	for _, d := range h.db.Devices {
		if d.Owner == name {
			count++
		}
	}
	if (count >= 10 || h.public && count >= 5) && q.Op != "recover" {
		return "", errors.New("Remove an old device first.")
	}
	t := secret()
	if q.Op == "recover" {
		u.Pending = hash(t)
	}
	h.db.Devices[hash(t)] = device{name, q.Device, secret(), now + 180*86400}
	return t, nil
}
func (h *Hub) change(d device, key string, q Request, v *View, now int64) error {
	me := d.Owner
	u := h.db.Users[me]
	name := strings.ToLower(strings.TrimSpace(q.Target))
	other := h.db.Users[name]
	if h.public && q.Op != "chat" {
		if err := h.publicAction(me, q); err != nil {
			return err
		}
	}
	friends := other != nil && u.Relations[name] == "friend" && other.Relations[me] == "friend"
	switch q.Op {
	case "friendCode":
		if h.registration == "" || u.RegistrationHash != hash(h.registration) && (h.public || q.Key != h.registration) {
			return errors.New("Use your original community code to invite new members.")
		}
		u.RegistrationHash = hash(h.registration)
		v.FriendPass = "friend-" + secret()
		u.FriendKey = hash(v.FriendPass)
		u.FriendUntil = now + 86400
	case "revokeFriendCode":
		u.FriendKey = ""
		u.FriendUntil = 0
	case "claimName", "releaseName", "claimPort", "releasePort":
		return h.changeReservation(me, q, now)
	case "logout":
		h.drop(key)
	case "unlink":
		for k, a := range h.db.Devices {
			if a.ID == q.ID && a.Owner == me && k != key {
				h.drop(k)
				return nil
			}
		}
		return denied
	case "device":
		v.Secret = secret()
		u.Link = hash(v.Secret)
		u.Until = now + 600
	case "backup":
		if u.Pending != "" {
			h.drop(u.Pending)
			u.Pending = ""
		}
		v.Secret = secret()
		u.Recovery = hash(v.Secret)
	case "profile":
		if !slices.Contains(icons, q.Avatar) || q.Minecraft != "" && !mc.MatchString(q.Minecraft) {
			return errors.New("Check the avatar and Minecraft Java name.")
		}
		u.Avatar = q.Avatar
		u.Minecraft = q.Minecraft
		u.Visible = q.Visible
	case "request", "accept", "remove", "block", "unblock", "mute":
		if other == nil || name == me {
			return errors.New("Check your friend’s exact username.")
		}
		switch q.Op {
		case "request":
			if u.Relations[name] != "" || other.Relations[me] != "" {
				return denied
			}
			u.Relations[name] = "sent"
			other.Relations[me] = "incoming"
		case "accept":
			if u.Relations[name] != "incoming" || other.Relations[me] != "sent" {
				return denied
			}
			u.Relations[name] = "friend"
			other.Relations[me] = "friend"
		case "unblock":
			if u.Relations[name] != "blocked" {
				return denied
			}
			delete(u.Relations, name)
		case "mute":
			if !friends {
				return denied
			}
			u.Muted[name] = !u.Muted[name]
		default:
			if u.Relations[name] == "blocked" {
				return denied
			}
			delete(u.Relations, name)
			if other.Relations[me] != "blocked" {
				delete(other.Relations, me)
			}
			if q.Op == "block" {
				u.Relations[name] = "blocked"
			}
			for id, i := range h.db.Invites {
				if i.From == me && i.To == name || i.From == name && i.To == me {
					h.removeInvite(id)
				}
			}
			for _, t := range h.db.Threads {
				if slices.Contains(t.Members, me) && slices.Contains(t.Members, name) && len(t.Members) > 2 {
					t.Members = slices.DeleteFunc(t.Members, func(s string) bool { return s == me })
					delete(t.Unread, me)
				}
			}
		}
	case "chat":
		members := []string{me}
		for _, n := range strings.Split(name, ",") {
			n = strings.TrimSpace(n)
			if u.Relations[n] != "friend" || slices.Contains(members, n) {
				return errors.New("Choose different friends.")
			}
			members = append(members, n)
		}
		if len(members) == 2 {
			q.Text = ""
		}
		if len(members) > 12 || len(members) > 2 && !valid(q.Text, 40) {
			return errors.New("Name your group and select up to 11 friends.")
		}
		for _, a := range members {
			for _, b := range members {
				if a != b && h.db.Users[a].Relations[b] != "friend" {
					return errors.New("All group members must be friends.")
				}
			}
		}
		sort.Strings(members)
		for _, t := range h.db.Threads {
			if slices.Equal(t.Members, members) && (t.Title == "") == (q.Text == "") {
				v.Current = t.ID
				return nil
			}
		}
		if h.public {
			if err := h.publicAction(me, q); err != nil {
				return err
			}
		}
		started := 0
		for _, t := range h.db.Threads {
			if slices.Contains(t.Members, me) {
				started++
			}
		}
		if started >= 250 {
			return errors.New("You have reached the chat limit. Use one of your existing chats.")
		}
		if len(h.db.Threads) >= 1000 {
			return errors.New("This community has reached its chat limit.")
		}
		id := secret()
		v.Current = id
		h.db.Threads[id] = &Thread{ID: id, Title: q.Text, Members: members, Unread: map[string]int{}}
	case "say", "read":
		t := h.db.Threads[q.ID]
		if t == nil || !slices.Contains(t.Members, me) {
			return denied
		}
		for _, m := range t.Members {
			if m != me && u.Relations[m] != "friend" {
				return denied
			}
		}
		if q.Op == "say" {
			if !valid(q.Text, 500) {
				return errors.New("Use a message of 1–500 characters.")
			}
			keep := 199
			if h.public {
				keep = 63
			}
			t.Messages = append(t.Messages[max(0, len(t.Messages)-keep):], Message{me, q.Text, now})
			for _, m := range t.Members {
				if m != me && !h.db.Users[m].Muted[me] {
					t.Unread[m]++
				}
			}
		}
		t.Unread[me] = 0
	case "invite":
		r := q.Room
		if !validInviteDetails(r) || !validLoader(r.Loader, r.LoaderVersion) || r.Game != "Minecraft" && r.Loader != "" || !friends || !valid(r.Session, 64) || !valid(r.Address, 100) || len(r.Pack) > 120 || len(r.Version) > 24 || !slices.Contains([]string{"Minecraft", "Valheim", "Palworld", "Project Zomboid", "Terraria"}, r.Game) || r.Relay && r.Game != "Minecraft" && r.Game != "Terraria" && !udpGame(r.Game) {
			return denied
		}
		for _, i := range h.db.Invites {
			if i.From == me && i.To == name && i.Room.Game == r.Game {
				return errors.New("Close your existing invite first.")
			}
		}
		if r.Game == "Minecraft" && q.Minecraft != other.Minecraft {
			return errors.New("Your friend’s Minecraft name changed. Refresh before inviting.")
		}
		if r.Relay {
			r.Address = ""
		}
		id := secret()
		var digest string
		if q.syncManifest != "" {
			if !customRoom(r) {
				return denied
			}
			var err error
			digest, err = customsync.DigestFor(r.Version, r.Loader, r.LoaderVersion, q.syncManifest)
			if err != nil {
				return denied
			}
		}
		r.CustomSync = false
		r.modsDir = ""
		h.db.Invites[id] = &Invite{CustomDigest: digest, CustomManifest: q.syncManifest, ID: id, From: me, To: name, Source: d.ID, Room: r, Until: now + 7200}
	case "join", "close":
		i := h.db.Invites[q.ID]
		if i == nil || i.To != me && i.From != me {
			return denied
		}
		if q.Op == "close" {
			h.removeInvite(i.ID)
			return nil
		}
		if i.To != me || i.Accepted {
			return denied
		}
		if h.resuming[i.ID] != 0 {
			return errors.New("The host is reconnecting. Try this invitation again shortly.")
		}
		if i.Room.Relay && h.relay.full(i.From, i.To) {
			return errors.New("Game relay full. Leave this invitation open and try again later.")
		}
		i.Accepted = true
		i.Recipient = d.ID
		i.Until = now + 86400
	default:
		return denied
	}
	return nil
}
func (h *Hub) view(key string, v *View, now int64) {
	d := h.db.Devices[key]
	me := d.Owner
	u := h.db.Users[me]
	v.SupportsSync = true
	v.SyncPolicyVersion = 2
	v.SupportsConfigs = true
	v.SyncLoaders = customsync.Loaders()
	v.SyncManual = true
	v.SyncManualOnly = true
	v.Me = u.Person
	v.FriendCodes = true
	v.CanShare = h.registration != "" && u.RegistrationHash == hash(h.registration)
	v.PendingCode = v.CanShare && u.FriendKey != "" && u.FriendUntil > now
	v.Visible = u.Visible
	h.viewReservation(me, v)
	for k, a := range h.db.Devices {
		if a.Owner == me {
			if k == key {
				a.Label += " (this device)"
			}
			v.Devices = append(v.Devices, a)
		}
	}
	for name, rel := range u.Relations {
		switch rel {
		case "incoming":
			v.Incoming = append(v.Incoming, name)
			v.Alerts++
		case "sent":
			v.Outgoing = append(v.Outgoing, name)
		case "blocked":
			v.Blocked = append(v.Blocked, name)
		case "friend":
			p := h.db.Users[name].Person
			if h.db.Users[name].Visible {
				for _, a := range h.db.Devices {
					if a.Owner == name && h.online(a.ID, now) {
						p.Online = true
						break
					}
				}
			}
			v.Friends = append(v.Friends, p)
			if u.Muted[name] {
				v.Muted = append(v.Muted, name)
			}
		}
	}
	mine := 0
	for _, t := range h.db.Threads {
		if slices.Contains(t.Members, me) {
			mine++
		}
	}
	// Every poll carries these messages. Keep the reply far below the client's
	// limit however many chats there are. Stored messages are not removed.
	recent := min(200, max(5, 2000/max(1, mine)))
	for _, t := range h.db.Threads {
		if !slices.Contains(t.Members, me) {
			continue
		}
		show := true
		for _, m := range t.Members {
			if m != me && u.Relations[m] != "friend" {
				show = false
			}
		}
		if !show {
			continue
		}
		copyT := *t
		copyT.Unread = map[string]int{me: t.Unread[me]}
		copyT.Messages = slices.Clone(t.Messages[max(0, len(t.Messages)-recent):])
		v.Unread += t.Unread[me]
		v.Threads = append(v.Threads, copyT)
	}
	for _, i := range h.db.Invites {
		if i.To != me && i.From != me {
			continue
		}
		c := *i
		c.CustomManifest = ""
		if h.resuming[i.ID] != 0 {
			// A relay invite has no direct address. Keeping its identity
			// stable preserves a guest's in-progress pack download.
			c.Room.Address = ""
		}
		if i.To == me && !i.Accepted {
			c.Room.Address = ""
			if !u.Muted[i.From] {
				v.Alerts++
			}
		}
		if c.Source != d.ID {
			c.Source = ""
		}
		if c.Recipient != d.ID {
			c.Recipient = ""
		}
		c.Link = ""
		if c.Accepted && c.Room.Relay && (c.Source != "" || c.Recipient != "") {
			c.Link = h.link(i, now)
		}
		v.Invites = append(v.Invites, c)
	}
	sort.Slice(v.Threads, func(i, j int) bool { return v.Threads[i].ID < v.Threads[j].ID })
	sort.Slice(v.Friends, func(i, j int) bool { return v.Friends[i].Name < v.Friends[j].Name })
	v.Alerts += v.Unread
}
