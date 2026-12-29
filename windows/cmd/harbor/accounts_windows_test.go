package main

import (
	"encoding/json"
	"errors"
	"os"
	"strings"
	"testing"
	"time"
)

type fakeDiscord struct {
	binding string
	ready   bool
	closed  bool
}

func (f *fakeDiscord) Origin() string { return "https://friends.example.org" }
func (f *fakeDiscord) Begin(binding string) (string, string, error) {
	f.binding, f.ready = binding, true
	return "https://discord.com/oauth2/authorize", "proof", nil
}
func (f *fakeDiscord) Cancel(string) { f.ready = false }
func (f *fakeDiscord) Preview(nonce string) *discordPreview {
	if !f.ready || nonce != "proof" {
		return nil
	}
	return &discordPreview{Name: "fish", Link: f.binding != "", Confirmation: "yes"}
}
func (f *fakeDiscord) PendingID(nonce string) string {
	if !f.ready || nonce != "proof" {
		return ""
	}
	return "123456789"
}
func (f *fakeDiscord) Confirm(nonce, binding, confirmation string) (string, string, error) {
	ready := f.ready
	f.ready = false
	if !ready || nonce != "proof" || binding != f.binding || confirmation != "yes" {
		return "", "", errors.New("expired")
	}
	return "123456789", "fish", nil
}
func (f *fakeDiscord) Close() { f.closed = true }

// accountApp has one real saved world with two players and a second, unrelated plan.
func accountApp(t *testing.T) (*app, string) {
	t.Helper()
	a, w, level := trialFixture(t)
	w.Players = []string{"Sam_1", "Alex_1"}
	if e := w.Store(a.home); e != nil {
		t.Fatal(e)
	}
	a.night.loaded = true
	a.night.url = "http://127.0.0.1:18880"
	a.night.Plans = []nightPlan{
		{ID: "open", World: w.ID, Title: "Our island", Status: "Ready"},
		{ID: "other", World: "elsewhere", Title: "Secret base", Status: "Ready", Guests: []nightGuest{
			{Name: "Lee_1", Invite: nightHash("lee"), Until: time.Now().Add(time.Hour).Unix()},
		}},
	}
	return a, level
}

func guestCall(t *testing.T, a *app, q nightInput) map[string]any {
	t.Helper()
	v, e := a.guest(q)
	if e != nil {
		t.Fatalf("%s: %v", q.Op, e)
	}
	raw, e := json.Marshal(v)
	if e != nil {
		t.Fatal(e)
	}
	var result map[string]any
	if e = json.Unmarshal(raw, &result); e != nil {
		t.Fatal(e)
	}
	return result
}

func refuse(t *testing.T, a *app, q nightInput) {
	t.Helper()
	if _, e := a.guest(q); e == nil {
		t.Fatalf("%s should be refused", q.Op)
	}
}

func hostCall(t *testing.T, a *app, op, name string) map[string]any {
	t.Helper()
	payload, _ := json.Marshal(nightInput{ID: "open", Name: name})
	v, e := a.nights(op, string(payload))
	if e != nil {
		t.Fatalf("%s: %v", op, e)
	}
	return v.(map[string]any)
}

func inviteGuest(t *testing.T, a *app, name string) string {
	t.Helper()
	_, key, _ := strings.Cut(hostCall(t, a, "invite", name)["link"].(string), "#")
	return guestCall(t, a, nightInput{Op: "accept", Token: key})["token"].(string)
}

func saveGuest(t *testing.T, a *app, token string) string {
	t.Helper()
	return guestCall(t, a, nightInput{Op: "save", Token: token})["token"].(string)
}

func accountOf(t *testing.T, a *app, token string) map[string]any {
	t.Helper()
	return guestCall(t, a, nightInput{Op: "get", Token: token})["account"].(map[string]any)
}

func handoff(t *testing.T, a *app, token, op string) nightInput {
	t.Helper()
	v := guestCall(t, a, nightInput{Op: op, Token: token})
	_, ticket, _ := strings.Cut(v["url"].(string), "=")
	return nightInput{Op: "bridge", Ticket: ticket, Code: v["code"].(string)}
}

func TestAccountSaveAndPrivacy(t *testing.T) {
	a, _ := accountApp(t)
	guest := inviteGuest(t, a, "Sam_1")
	if accountOf(t, a, guest)["saved"] != false {
		t.Fatal("guest has a profile")
	}
	refuse(t, a, nightInput{Op: "visibility", Token: guest, Accept: true})
	refuse(t, a, nightInput{Op: "move", Token: guest})
	sam := saveGuest(t, a, guest)
	refuse(t, a, nightInput{Op: "get", Token: guest})
	refuse(t, a, nightInput{Op: "save", Token: sam})
	alex := saveGuest(t, a, inviteGuest(t, a, "Alex_1"))
	lee := guestCall(t, a, nightInput{Op: "accept", Token: "lee"})["token"].(string)
	lee = saveGuest(t, a, lee)

	if me := accountOf(t, a, sam); me["visible"] != false || len(accountOf(t, a, alex)["people"].([]any)) != 0 {
		t.Fatal("profile did not start hidden", me)
	}
	guestCall(t, a, nightInput{Op: "visibility", Token: sam, Accept: true})
	accountOf(t, a, sam)
	people := accountOf(t, a, alex)["people"].([]any)
	if len(people) != 1 || people[0].(map[string]any)["name"] != "Sam_1" || people[0].(map[string]any)["online"] != true {
		t.Fatal(people)
	}
	raw, _ := json.Marshal(guestCall(t, a, nightInput{Op: "get", Token: lee}))
	if strings.Contains(string(raw), "Sam_1") || strings.Contains(string(raw), "Our island") {
		t.Fatal("another plan leaked", string(raw))
	}
	id := a.guestSession(sam).Profile.ID
	a.night.accounts.seen[id] = time.Now().Add(-2 * onlineFor)
	if accountOf(t, a, alex)["people"].([]any)[0].(map[string]any)["online"] != false {
		t.Fatal("stale status")
	}
	guestCall(t, a, nightInput{Op: "visibility", Token: sam})
	if len(accountOf(t, a, alex)["people"].([]any)) != 0 {
		t.Fatal("hidden profile listed")
	}
	raw, _ = json.Marshal(hostCall(t, a, "get", ""))
	for _, secret := range []string{id, nightHash(sam), "Session", "Discord"} {
		if strings.Contains(string(raw), secret) {
			t.Fatal("dashboard received private account data")
		}
	}
	for _, op := range []string{"trust", "invite", "revoke", "remove", "create", "pause", "enable"} {
		refuse(t, a, nightInput{Op: op, Token: sam, ID: "open", Name: "Sam_1"})
	}
}

func TestAccountTransfer(t *testing.T) {
	a, _ := accountApp(t)
	sam := saveGuest(t, a, inviteGuest(t, a, "Sam_1"))
	alex := saveGuest(t, a, inviteGuest(t, a, "Alex_1"))

	ticket := handoff(t, a, sam, "move")
	wrong := ticket
	wrong.Code = "invalid"
	for range 5 {
		refuse(t, a, wrong)
	}
	refuse(t, a, ticket)

	ticket = handoff(t, a, sam, "move")
	for _, v := range a.night.accounts.transfers {
		if left := time.Until(v.expires); left > 2*time.Minute || left < time.Minute {
			t.Fatal("transfer lifetime", left)
		}
		v.expires = time.Now().Add(-time.Second)
	}
	refuse(t, a, ticket)

	ticket = handoff(t, a, sam, "move")
	switched := ticket
	switched.Token = alex
	refuse(t, a, switched)
	until := a.guestSession(sam).Until
	moved := guestCall(t, a, ticket)["token"].(string)
	refuse(t, a, ticket)
	refuse(t, a, nightInput{Op: "get", Token: sam})
	if g := a.guestSession(moved); g == nil || g.Name != "Sam_1" || g.Until != until {
		t.Fatal("transfer changed the profile or extended access")
	}

	ticket = handoff(t, a, moved, "move")
	guestCall(t, a, nightInput{Op: "logout", Token: moved})
	refuse(t, a, ticket)
	refuse(t, a, nightInput{Op: "get", Token: moved})

	ticket = handoff(t, a, alex, "move")
	a.pauseLAN()
	refuse(t, a, ticket)
}

func TestAccountReinviteDeleteRevoke(t *testing.T) {
	a, level := accountApp(t)
	sam := saveGuest(t, a, inviteGuest(t, a, "Sam_1"))
	g := a.guestSession(sam)
	id := g.Profile.ID
	g.Profile.DiscordID, g.Profile.Discord, g.Profile.Visible = "123456789", "fish", true
	hostCall(t, a, "trust", "Sam_1")
	if !a.guestSession(sam).Trusted {
		t.Fatal("trust not saved")
	}
	ticket := handoff(t, a, sam, "move")
	again := inviteGuest(t, a, "Sam_1")
	refuse(t, a, ticket)
	refuse(t, a, nightInput{Op: "get", Token: sam})
	g = a.guestSession(again)
	if g.Trusted || g.Profile == nil || *g.Profile != (nightProfile{ID: id}) {
		t.Fatal("new invitation kept old authority")
	}
	refuse(t, a, nightInput{Op: "start", Token: again})

	hostCall(t, a, "trust", "Sam_1")
	plain := guestCall(t, a, nightInput{Op: "delete", Token: again})["token"].(string)
	refuse(t, a, nightInput{Op: "get", Token: again})
	if g = a.guestSession(plain); g == nil || g.Profile != nil || g.Trusted {
		t.Fatal("deleted account kept access")
	}
	saved := saveGuest(t, a, plain)
	ticket = handoff(t, a, saved, "move")
	hostCall(t, a, "revoke", "Sam_1")
	refuse(t, a, ticket)
	refuse(t, a, nightInput{Op: "get", Token: saved})
	wantFile(t, level, "before")

	b := &app{home: a.home, host: a.host}
	if e := b.readNights(); e != nil || len(b.night.Plans[0].Guests) != 0 {
		t.Fatal("revoked profile was restored", e)
	}
}

func TestAccountFailedSave(t *testing.T) {
	a, _ := accountApp(t)
	provider := &fakeDiscord{}
	a.night.discord = provider
	sam := saveGuest(t, a, inviteGuest(t, a, "Sam_1"))
	// A folder in the file's place makes the save fail.
	if e := errors.Join(os.Rename(a.nightFile(), a.nightFile()+".kept"), os.Mkdir(a.nightFile(), 0700)); e != nil {
		t.Fatal(e)
	}
	_, e := a.guest(nightInput{Op: "visibility", Token: sam, Accept: true})
	if e := errors.Join(os.Remove(a.nightFile()), os.Rename(a.nightFile()+".kept", a.nightFile())); e != nil {
		t.Fatal(e)
	}
	if e == nil || strings.Contains(e.Error(), a.home) || !provider.closed || a.night.discord != nil {
		t.Fatal("failed save did not close accounts", e)
	}
	if e = a.readNights(); e != nil || a.guestSession(sam) == nil || a.guestSession(sam).Profile.Visible {
		t.Fatal("failed save changed the profile", e)
	}
}

func portalCall(t *testing.T, a *app, session, nonce string, body map[string]string) portalReply {
	t.Helper()
	var raw []byte
	if body != nil {
		raw, _ = json.Marshal(body)
	}
	reply, e := a.accountPortal(session, nonce, raw)
	if e != nil {
		t.Fatal(body["action"], e)
	}
	return reply
}

func TestAccountDiscordHooks(t *testing.T) {
	a, _ := accountApp(t)
	sam := saveGuest(t, a, inviteGuest(t, a, "Sam_1"))
	refuse(t, a, nightInput{Op: "connect", Token: sam})
	if _, e := a.accountPortal("", "", nil); !errors.Is(e, errAccountDenied) {
		t.Fatal("portal open without a provider")
	}
	a.night.discord = &fakeDiscord{}

	// A home session is never accepted by the portal.
	if portalCall(t, a, sam, "", nil).Data["me"] != nil {
		t.Fatal("home session crossed over")
	}
	for _, body := range []string{`{"action":"start"}`, `{"action":"trust"}`, `{"action":"home"}`, `{"action":"cancel","extra":"x"}`, `null`, `{}`} {
		if _, e := a.accountPortal(sam, "", []byte(body)); !errors.Is(e, errAccountDenied) {
			t.Fatal(body, e)
		}
	}

	ticket := handoff(t, a, sam, "connect")
	refuse(t, a, ticket)
	reply := portalCall(t, a, "", "", map[string]string{"action": "bridge", "token": ticket.Ticket, "code": ticket.Code})
	portal := *reply.Session
	refuse(t, a, nightInput{Op: "get", Token: portal})
	proof := *portalCall(t, a, portal, "", map[string]string{"action": "discord"}).Nonce
	confirm := map[string]string{"action": "confirm", "confirmation": "yes"}
	linked := *portalCall(t, a, portal, proof, confirm).Session
	if accountOf(t, a, sam)["discord"] != "fish" || portalCall(t, a, portal, "", nil).Data["me"] != nil {
		t.Fatal("link did not replace the portal session")
	}
	portalCall(t, a, linked, "", map[string]string{"action": "logout"})
	guestCall(t, a, nightInput{Op: "logout", Token: sam})

	// Signing in restores the same saved profile at home.
	proof = *portalCall(t, a, "", "", map[string]string{"action": "discord"}).Nonce
	view := portalCall(t, a, "", proof, nil).Data["confirmation"].(map[string]any)
	if view["harbor"] != "Sam_1" || view["link"] != false {
		t.Fatal(view)
	}
	portal = *portalCall(t, a, "", proof, confirm).Session
	home := portalCall(t, a, portal, "", map[string]string{"action": "home"}).Data
	_, key, _ := strings.Cut(home["url"].(string), "=")
	bridge := nightInput{Op: "bridge", Ticket: key, Code: home["code"].(string)}
	sam = guestCall(t, a, bridge)["token"].(string)
	refuse(t, a, bridge)
	if a.guestSession(sam).Name != "Sam_1" {
		t.Fatal("wrong profile")
	}

	guestCall(t, a, nightInput{Op: "unlink", Token: sam})
	proof = *portalCall(t, a, "", "", map[string]string{"action": "discord"}).Nonce
	raw, _ := json.Marshal(confirm)
	if _, e := a.accountPortal("", proof, raw); e == nil {
		t.Fatal("unlinked identity signed in")
	}
}
