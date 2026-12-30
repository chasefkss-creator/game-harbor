package social

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

var testJava = minecraftProfile{"0123456789abcdef0123456789abcdef", "Player_1"}

func testMinecraftLinks(t *testing.T) (*minecraftLinks, device, device) {
	t.Helper()
	h, err := openHub(t.TempDir(), "community")
	if err != nil {
		t.Fatal(err)
	}
	a := device{Owner: "alice", ID: secret(), Expires: time.Now().Add(time.Hour).Unix()}
	b := device{Owner: "brian", ID: secret(), Expires: a.Expires}
	for _, d := range []device{a, b} {
		h.db.Users[d.Owner] = &account{Person: Person{Name: d.Owner, Minecraft: testJava.Name}}
		h.db.Devices[secret()] = d
	}
	r, err := openMinecraftLinks(h)
	if err != nil {
		t.Fatal(err)
	}
	return r, a, b
}

func proveMinecraft(t *testing.T, r *minecraftLinks, d device, p minecraftProfile, unlink bool) minecraftApproval {
	t.Helper()
	code, err := r.begin(d, unlink)
	if err != nil {
		t.Fatal(err)
	}
	if err = r.verified(code, p); err != nil {
		t.Fatal(err)
	}
	if r.verified(code, p) == nil {
		t.Fatal("replayed proof")
	}
	a, err := r.review(d)
	if err != nil || a.id == "" || a.id == code || a.unlink != unlink {
		t.Fatal("missing approval", err)
	}
	return a
}

func TestMinecraftLinksLifecycle(t *testing.T) {
	r, d, b := testMinecraftLinks(t)
	if _, ok := r.linked(d); ok {
		t.Fatal("promoted typed player name")
	}
	a := proveMinecraft(t, r, d, minecraftProfile{"01234567-89AB-CDEF-0123-456789ABCDEF", testJava.Name}, false)
	if _, ok := r.linked(d); ok || a.profile != testJava {
		t.Fatal("proof alone changed link or invalid UUID")
	}
	if r.confirm(b, a.id) == nil || r.confirm(d, "wrong") == nil || r.confirm(d, a.id) != nil || r.confirm(d, a.id) == nil {
		t.Fatal("invalid confirmation handling")
	}
	other, od, _ := testMinecraftLinks(t)
	if _, ok := other.linked(od); ok {
		t.Fatal("link crossed communities")
	}
	proveMinecraft(t, r, d, testJava, true)
	h, err := openHub(filepath.Dir(r.h.file), "community")
	if err != nil {
		t.Fatal(err)
	}
	reopened, err := openMinecraftLinks(h)
	if err != nil {
		t.Fatal(err)
	}
	r = reopened
	if _, err = r.review(d); err == nil {
		t.Fatal("pending approval survived restart")
	}
	if p, ok := r.linked(d); !ok || p != testJava {
		t.Fatal("missing persisted link")
	}
	data, err := os.ReadFile(r.h.file)
	if err != nil || strings.Contains(string(data), a.id) {
		t.Fatal("unexpected persistence", err)
	}
	p := testJava
	p.Name = "Renamed"
	a = proveMinecraft(t, r, d, p, false)
	if r.confirm(d, a.id) != nil {
		t.Fatal("rename failed")
	}
	if got, ok := r.linked(d); !ok || got != p || r.h.db.Users[d.Owner].Minecraft != testJava.Name {
		t.Fatal("verified rename or typed hint changed unexpectedly")
	}
	p.UUID = "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
	code, _ := r.begin(d, true)
	if r.verified(code, p) == nil || r.verified(code, testJava) == nil {
		t.Fatal("wrong UUID or reused proof unlinked account")
	}
	code, _ = r.begin(d, false)
	if r.verified(code, p) == nil {
		t.Fatal("replaced without unlink")
	}
	a = proveMinecraft(t, r, d, testJava, true)
	if r.confirm(d, a.id) != nil {
		t.Fatal("unlink failed")
	}
	h, err = openHub(filepath.Dir(r.h.file), "community")
	if err != nil {
		t.Fatal(err)
	}
	r, err = openMinecraftLinks(h)
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := r.linked(d); ok {
		t.Fatal("unlink did not persist")
	}
	a = proveMinecraft(t, r, d, p, false)
	if r.confirm(d, a.id) != nil {
		t.Fatal("new link after unlink failed")
	}
}

func TestMinecraftLinksConflict(t *testing.T) {
	r, a, b := testMinecraftLinks(t)
	one := proveMinecraft(t, r, a, testJava, false)
	two := proveMinecraft(t, r, b, testJava, false)
	if r.confirm(a, one.id) != nil || r.confirm(b, two.id) == nil {
		t.Fatal("conflicting confirmations")
	}
	code, _ := r.begin(b, false)
	if r.verified(code, testJava) == nil {
		t.Fatal("duplicate UUID")
	}
	old := r.h.file
	r.h.file = filepath.Join(filepath.Dir(old), "missing", "links.json")
	unlink := proveMinecraft(t, r, a, testJava, true)
	if r.confirm(a, unlink.id) == nil {
		t.Fatal("ignored save failure")
	}
	r.h.file = old
	if got, ok := r.linked(a); !ok || got != testJava || r.confirm(a, unlink.id) == nil {
		t.Fatal("failed write changed link or left approval live")
	}
	r.h.db.Users[b.Owner].MinecraftLink = &testJava
	if err := save(old, r.h.db); err != nil {
		t.Fatal(err)
	}
	h, err := openHub(filepath.Dir(old), "community")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := openMinecraftLinks(h); err == nil {
		t.Fatal("accepted conflicting saved links")
	}
}

func TestMinecraftLinksChallenge(t *testing.T) {
	r, d, b := testMinecraftLinks(t)
	now := time.Now()
	r.now = func() time.Time { return now }
	if _, err := r.begin(device{}, false); err == nil {
		t.Fatal("guest challenge")
	}
	for _, bad := range []minecraftProfile{{strings.Repeat("0", 32), "Name"}, {"invalid", "Name"}, {testJava.UUID, "Name!"}} {
		code, _ := r.begin(d, false)
		if r.verified(code, bad) == nil {
			t.Fatal("invalid proof")
		}
	}
	code, _ := r.begin(d, false)
	now = now.Add(minecraftChallengeTTL)
	if r.verified(code, testJava) == nil {
		t.Fatal("expired challenge")
	}
	a := proveMinecraft(t, r, d, testJava, false)
	now = now.Add(minecraftChallengeTTL)
	if r.confirm(d, a.id) == nil {
		t.Fatal("expired approval")
	}
	a = proveMinecraft(t, r, d, testJava, false)
	r.cancel(d)
	if r.confirm(d, a.id) == nil {
		t.Fatal("cancelled approval")
	}
	code, _ = r.begin(d, false)
	a = proveMinecraft(t, r, d, testJava, false)
	if r.verified(code, testJava) == nil {
		t.Fatal("superseded challenge")
	}
	b.Owner = d.Owner
	r.h.db.Devices[secret()] = b
	if r.confirm(b, a.id) == nil {
		t.Fatal("other device confirmed")
	}
	for key, dev := range r.h.db.Devices {
		if dev.ID == d.ID {
			delete(r.h.db.Devices, key)
		}
	}
	if r.confirm(d, a.id) == nil {
		t.Fatal("revoked device confirmed")
	}
}

func TestMinecraftLinksNewCommunityAtSamePath(t *testing.T) {
	r, d, _ := testMinecraftLinks(t)
	a := proveMinecraft(t, r, d, testJava, false)
	if err := r.confirm(d, a.id); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(r.h.file); err != nil {
		t.Fatal(err)
	}
	h, err := openHub(filepath.Dir(r.h.file), "new-community")
	if err != nil {
		t.Fatal(err)
	}
	token, err := h.signin(Request{Op: "register", Key: "new-community", Device: "desktop", Name: d.Owner, Minecraft: testJava.Name}, time.Now().Unix())
	if err != nil {
		t.Fatal(err)
	}
	fresh, err := openMinecraftLinks(h)
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := fresh.linked(h.db.Devices[hash(token)]); ok {
		t.Fatal("reused a link from the previous community")
	}
}

func TestMinecraftLinksRecoveryThenNewPlayer(t *testing.T) {
	for _, mode := range []string{"confirm", "cancel", "expire"} {
		t.Run(mode, func(t *testing.T) {
			r, d, _ := testMinecraftLinks(t)
			now := time.Now()
			r.now = func() time.Time { return now }
			old, recovery := testJava, secret()
			r.h.db.Users[d.Owner].MinecraftLink = &old
			r.h.db.Users[d.Owner].Recovery = hash(recovery)
			v, err := r.h.apply("", Request{Op: "recover", Name: d.Owner, Device: "new", Key: recovery}, "")
			if err != nil {
				t.Fatal(err)
			}
			if _, err = r.h.apply(v.Token, Request{Op: "poll"}, ""); err != nil {
				t.Fatal(err)
			}
			fresh := r.h.db.Devices[hash(v.Token)]
			offer, err := r.review(fresh)
			if err != nil {
				t.Fatal(err)
			}
			if _, err = r.begin(fresh, false); err == nil {
				t.Fatal("new link replaced the recovery offer")
			}
			if kept, err := r.review(fresh); err != nil || kept != offer {
				t.Fatal("recovery offer changed", err)
			}
			switch mode {
			case "cancel":
				r.cancel(fresh)
			case "expire":
				now = now.Add(minecraftApprovalTTL)
			case "confirm":
				if err = r.confirm(fresh, offer.id); err != nil {
					t.Fatal(err)
				}
				next := minecraftProfile{strings.Repeat("a", 32), "NewPlayer"}
				a := proveMinecraft(t, r, fresh, next, false)
				if err = r.confirm(fresh, a.id); err != nil {
					t.Fatal(err)
				}
				if got, ok := r.linked(fresh); !ok || got != next {
					t.Fatal("new player was not linked")
				}
				return
			}
			if _, err = r.begin(fresh, false); err != nil {
				t.Fatal("finished offer still blocks linking", err)
			}
			if got, ok := r.linked(fresh); !ok || got != testJava {
				t.Fatal("dismissed offer changed the link")
			}
		})
	}
}

func TestMinecraftLinksRecovery(t *testing.T) {
	r, d, _ := testMinecraftLinks(t)
	now := time.Now()
	r.now = func() time.Time { return now }
	code, _ := r.begin(d, false)
	now = now.Add(minecraftChallengeTTL - time.Second)
	if r.verified(code, testJava) != nil {
		t.Fatal("challenge expired early")
	}
	now = now.Add(3 * time.Second)
	a, err := r.review(d)
	if err != nil || r.confirm(d, a.id) != nil {
		t.Fatal("no time for confirmation")
	}
	recovery := secret()
	r.h.db.Users[d.Owner].Recovery = hash(recovery)
	v, e := r.h.apply("", Request{Op: "recover", Name: d.Owner, Device: "new", Key: recovery}, "")
	if e != nil {
		t.Fatal(e)
	}
	fresh := r.h.db.Devices[hash(v.Token)]
	if _, e := r.review(fresh); e == nil {
		t.Fatal("recovery still pending")
	}
	if _, e = r.h.apply(v.Token, Request{Op: "poll"}, ""); e != nil {
		t.Fatal(e)
	}
	a, e = r.review(fresh)
	if e != nil || !a.unlink || a.profile != testJava {
		t.Fatal("missing recovery confirmation")
	}
	if _, ok := r.linked(fresh); !ok || r.confirm(d, a.id) == nil || r.confirm(fresh, a.id) != nil {
		t.Fatal("wrong device or premature unlink")
	}
	if _, ok := r.linked(fresh); ok {
		t.Fatal("unlink failed")
	}
}

func TestRecoveryRateLimitKeepsPendingDevice(t *testing.T) {
	r, d, _ := testMinecraftLinks(t)
	h := r.h
	recovery := secret()
	h.db.Users[d.Owner].Recovery = hash(recovery)
	v, err := h.apply("", Request{Op: "recover", Name: d.Owner, Device: "new", Key: recovery}, "")
	if err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 15; i++ {
		h.rate[d.Owner] = append(h.rate[d.Owner], time.Now().Unix())
	}
	if _, err = h.apply(v.Token, Request{Op: "profile"}, ""); err == nil || !strings.Contains(err.Error(), "wait") {
		t.Fatal(err)
	}
	u := h.db.Users[d.Owner]
	if u.Pending != hash(v.Token) || u.Recovery != hash(recovery) {
		t.Fatal("throttled request consumed recovery")
	}
	activated, err := h.apply(v.Token, Request{Op: "poll"}, "")
	if err != nil || activated.Secret == "" || hash(activated.Secret) != h.db.Users[d.Owner].Recovery {
		t.Fatal("activation did not return replacement", err)
	}
}
