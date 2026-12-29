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

func TestMagicInvites(t *testing.T) {
	for _, v := range []struct{ project, release, game, loader, digest string }{
		{"DrK7FwQ7", "rQYtNAVI", "1.20.1", "47.2.17", "ea44acff66e5d113c014ab02f0dcdb9154faf6e788ab3ee32b713b83eec5d6b8d007dd839d170c6880bce8c84bf4fd7291e986bcaf2359ea3ab579bac86fc1e8"},
		{"lO7bEBIc", "Mp1gCapq", "1.21.1", "21.1.90", "995cb4ed266b2be8a399464a9997bc084acf71814d1e3e1eefb1b27f8ac9f3c969cea5e2c79510cd705574cd22bd2adaec6c5774326955309c337c6c7fd8110e"},
	} {
		code := strings.Join([]string{"GH1", v.project, v.release, v.game, v.loader, v.digest}, ".")
		pin := sessionPin.FindStringSubmatch(PackSession("qa", v.game, code))
		if len(pin) != 4 || pin[1] != v.project || pin[2] != v.release {
			t.Fatalf("missing pin for %s", v.release)
		}
		for _, bad := range []string{strings.Replace(code, v.loader, "0.20.1", 1), strings.Replace(code, v.project, "badproj1", 1), strings.Replace(code, v.release, "badrel12", 1), code[:len(code)-1] + "f", "prefix" + code} {
			if PackSession("qa", v.game, bad) != "qa" {
				t.Fatal("accepted invalid code", bad)
			}
		}
	}
}
