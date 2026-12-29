package social

import (
	"context"
	"encoding/base64"
	"encoding/hex"
	"os"
	"strings"
	"testing"
	"time"
)

const foCode = "GH1.1KVo5zza.TB8JallB.26.3.0.20.1.d239f59b18c2a5957dd09a0988dc9aba53260fd4f062374dfb686fb85d38849073a7075ebb1deb721a3208b8a388b3e06e1adc4613cc58ef77f845662407c069"

func TestPackSession(t *testing.T) {
	session := PackSession("one", "26.3", foCode)
	parts := sessionPin.FindStringSubmatch(session)
	if parts == nil || parts[1] != "1KVo5zza" || parts[2] != "TB8JallB" || !valid(session, 64) || PackSession("two", "26.3", foCode) == session || PackSession("one", "26.3", foCode) != session {
		t.Fatal("lost pack or session")
	}
	b, err := base64.RawURLEncoding.DecodeString(parts[3])
	if err != nil || len(b) != 18 || hex.EncodeToString(b) != foCode[len(foCode)-128:len(foCode)-92] {
		t.Fatal("bad pin")
	}
	for _, bad := range []string{"", "GH2." + strings.Repeat("a", 128), foCode + "a", strings.Replace(foCode, "26.3", "26.4.1", 1), strings.Replace(foCode, "TB8JallB", "/unsafe/", 1)} {
		if PackSession("one", "26.3", bad) != "one" {
			t.Fatal("unexpected automatic import", bad)
		}
	}
}

func TestRecipientControlsPack(t *testing.T) {
	svc, e := Start(t.TempDir(), "127.0.0.1:0", "")
	if e != nil {
		t.Fatal(e)
	}
	defer svc.Close()
	users := people(t, svc.Code)
	host, guest := users[0], users[1]
	friends(t, host, guest, "alex", "sam")
	room := Room{Session: PackSession(secret(), "26.3", foCode), Game: "Minecraft", Version: "26.3", Pack: "Fabulously Optimized", Address: "192.168.1.10:25565"}
	req := Request{Op: "invite", Room: Room{Session: room.Session, Relay: true}, Target: "sam"}
	id := must(t, host, req, room).Invites[0].ID
	review := Request{Op: "reviewPack", ID: id}
	fail(t, guest, review)
	screen := must(t, guest, Request{Op: "join", ID: id})
	if screen.PackJob != nil || screen.Invites[0].Room.Session != room.Session {
		t.Fatal("Unexpected install")
	}
	fail(t, guest, Request{Op: "installPack", ID: id})
	fail(t, &Client{Companion: true, Home: guest.Home}, review)
	if os.Getenv("GH_PACK_INSTALL_LIVE") == "1" {
		must(t, guest, review)
		deadline := time.Now().Add(60 * time.Second)
		for {
			job := must(t, guest, Request{Op: "poll"}).PackJob
			if job == nil || time.Now().After(deadline) || job.State == "failed" {
				t.Fatal(job)
			}
			if job.State == "review" {
				if job.Total != 50 || job.Bytes <= 0 || job.Fabric != "0.20.1" {
					t.Fatal(job)
				}
				break
			}
			time.Sleep(200 * time.Millisecond)
		}
		must(t, guest, Request{Op: "cancelPack", ID: id})
	}
	ctx, cancel := context.WithCancel(context.Background())
	guest.pack = &localPack{invite: screen.Invites[0], cancel: cancel, status: PackProgress{ID: id, State: "installing"}}
	must(t, host, Request{Op: "close", ID: id}, room)
	if must(t, guest, Request{Op: "poll"}).PackJob != nil || ctx.Err() == nil {
		t.Fatal("stale pack job")
	}
}

func TestPackOnlyUsesValidatedAddresses(t *testing.T) {
	c := Client{}
	i := Invite{ID: "one", Accepted: true, To: "sam", Recipient: "here", Room: Room{Game: "Minecraft", Version: "26.3", Address: "192.168.0.100:25565"}}
	s := Screen{View: View{Me: Person{Name: "sam"}, Invites: []Invite{i}}}
	if _, a, e := c.localGame(&s, i.ID); e != nil || a != i.Room.Address {
		t.Fatal(e)
	}
	for _, a := range []string{"127.0.0.1:25565", "1.2.3.4:80", "--launch", "192.168.1.2:0", "file:///path", "192.168.1.2:32 --foo"} {
		s.Invites[0].Room.Address = a
		if _, _, e := c.localGame(&s, i.ID); e == nil {
			t.Fatal("unsafe address")
		}
	}
}
