package social

import (
	"context"
	"crypto/sha256"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"gameharbor/windows/internal/packhub"
)

func scannedRoom() Room {
	return Room{Game: "Minecraft", Pack: "Tekkit 2 · 1.2.6", Session: TechnicSession("run", "tekkit-2@1.2.6"), Version: "1.12.2", Loader: "forge", LoaderVersion: "14.23.5.2860", Address: "192.168.0.2:25565"}
}

func TestTechnicSession(t *testing.T) {
	room := scannedRoom()
	if verifiedTechnic(room) != "tekkit-2@1.2.6" || !valid(room.Session, 64) || room.Session == TechnicSession("other", "tekkit-2@1.2.6") {
		t.Fatal(room)
	}
	if TechnicSession("run", "tekkit-2@1.2.7") != "run" || TechnicSession("", "tekkit-2@1.2.6") != "" {
		t.Fatal("unsupported release")
	}
	for _, edit := range []func(*Room){
		func(r *Room) { r.Pack = "Hexxit II 1.6.1" },
		func(r *Room) { r.Version = "1.12.1" },
		func(r *Room) { r.LoaderVersion = "14.23.5.2859" },
		func(r *Room) { r.Session = "run" },
		func(r *Room) { r.Session += "bad" },
		func(r *Room) { r.Game = "Terraria" },
	} {
		r := room
		edit(&r)
		if verifiedTechnic(r) != "" {
			t.Fatal("accepted mismatch", r)
		}
	}
	room.Session = TechnicSession("run", "hexxit-ii@1.6.1")
	room.Pack = "Hexxit II 1.6.1"
	if verifiedTechnic(room) != "hexxit-ii@1.6.1" {
		t.Fatal(room)
	}
}

func TestTechnicInviteReviewIsLocal(t *testing.T) {
	svc, e := Start(t.TempDir(), "127.0.0.1:0", "")
	if e != nil {
		t.Fatal(e)
	}
	defer svc.Close()
	users := people(t, svc.Code)
	host, guest := users[0], users[1]
	friends(t, host, guest, "alex", "sam")
	room := scannedRoom()
	req := Request{Op: "invite", Room: Room{Session: room.Session, Relay: true}, Target: "sam"}
	id := must(t, host, req, room).Invites[0].ID
	check := Request{Op: "reviewPack", ID: id}
	fail(t, guest, check)
	screen := must(t, guest, Request{Op: "join", ID: id})
	if screen.PackJob != nil {
		t.Fatal("acceptance started a download without a check request")
	}
	fail(t, guest, check)
	called := make(chan packhub.Request, 2)
	guest.Technic = func(ctx context.Context, q packhub.Request, progress func(int, int)) (any, error) {
		called <- q
		return map[string]any{"review": packhub.Review{Token: strings.Repeat("a", 64), Game: "1.12.2", Loader: "forge", LoaderVersion: "14.23.5.2860", Files: 1, Paths: []string{"mods/a.jar"}}}, nil
	}
	fail(t, &Client{Companion: true, Home: guest.Home, Technic: guest.Technic}, check)
	check.Room = Room{Pack: "host-controlled", Version: "9.9.9"}
	must(t, guest, check)
	select {
	case q := <-called:
		if q.Op != "review" || q.Project != "tekkit-2" || q.Version != "1.2.6" || q.Source != "technic" || !q.Confirm {
			t.Fatal(q)
		}
	case <-time.After(time.Second):
		t.Fatal("missing local check")
	}
	deadline := time.Now().Add(2 * time.Second)
	for {
		status := must(t, guest, Request{Op: "poll"}).PackJob
		if status == nil || time.Now().After(deadline) {
			t.Fatal("review did not finish")
		}
		if status.State == "review" {
			if status.Title != "Tekkit 2" || status.Version != "1.2.6" || status.Approval == "" || status.Total != 1 || len(status.Paths) != 1 {
				t.Fatal(status)
			}
			break
		}
		time.Sleep(time.Millisecond)
	}
	fail(t, guest, Request{Op: "installPack", ID: id, Key: "stale"})
	fail(t, guest, Request{Op: "play", ID: id, Name: "arbitrary"})
	must(t, host, Request{Op: "close", ID: id}, room)
	if s := must(t, guest, Request{Op: "poll"}); s.PackJob != nil || s.PrismLaunch != nil || len(called) != 0 {
		t.Fatal("install or launch without approval")
	}
}

func TestTechnicGuestChecksInstalledFiles(t *testing.T) {
	dir := t.TempDir()
	room := scannedRoom()
	const release = "tekkit-2@1.2.6"
	id := "Harbor-" + strings.Repeat("A", 26)
	token := strings.Repeat("b", 64)
	root := filepath.Join(dir, id)
	if e := os.MkdirAll(filepath.Join(root, "minecraft", "mods"), 0700); e != nil {
		t.Fatal(e)
	}
	write := func(name, data string) {
		t.Helper()
		if e := os.WriteFile(filepath.Join(root, name), []byte(data), 0600); e != nil {
			t.Fatal(e)
		}
	}
	cfg := "[General]\nConfigVersion=1.3\nInstanceType=OneSix\nname=Tekkit 2 1.2.6\n"
	write("instance.cfg", cfg)
	write("mmc-pack.json", `{"formatVersion":1,"components":[{"uid":"net.minecraft","version":"1.12.2"},{"uid":"net.minecraftforge","version":"14.23.5.2860"}]}`)
	write("harbor.technic", release)
	write("minecraft/mods/mod.jar", "original")
	digest := sha256.Sum256([]byte(token + "\n\"harbor.technic\" 14\n" + release + "\"minecraft/mods/mod.jar\" 8\noriginal"))
	write("harbor.pair", fmt.Sprintf("%s %x", token, digest))
	p := localPack{invite: Invite{ID: "one", Room: room}}
	p.pair = newTechnicPair(release, func(ctx context.Context, q packhub.Request, progress func(int, int)) (any, error) {
		if q.Token != token || q.Op != "install" || q.Project != "tekkit-2" || q.Reuse {
			t.Fatal(q)
		}
		progress(1, 1)
		return map[string]string{"instance": id}, nil
	})
	p.pair.request.Token = token
	p.installTechnic(t.Context(), dir)
	if p.status.State != "ready" || p.status.Profile != id {
		t.Fatal(p.status)
	}
	p.status.Previous = id
	p.pair.run = nil // Existing profiles are rechecked without another install.
	p.installTechnic(t.Context(), dir)
	if p.status.State != "ready" {
		t.Fatal(p.status)
	}
	write("instance.cfg", cfg+"PreLaunchCommand=changed\n")
	p.installTechnic(t.Context(), dir)
	if p.status.State != "failed" {
		t.Fatal("unsafe Prism command")
	}
	write("instance.cfg", cfg)
	write("minecraft/mods/extra.jar", "unexpected")
	p.installTechnic(t.Context(), dir)
	if p.status.State != "failed" {
		t.Fatal("unexpected mod")
	}
}

func TestTechnicLaunchNeedsFreshInvite(t *testing.T) {
	inv := Invite{ID: "one", Room: scannedRoom(), Accepted: true, Recipient: "local", To: "sam"}
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	finished := time.Now()
	c := Client{pack: &localPack{invite: inv, cancel: cancel, finished: finished, status: PackProgress{ID: "one", State: "ready"}}}
	s := Screen{View: View{Invites: []Invite{inv}, Me: Person{Name: "sam"}}}
	q := Request{Op: "poll"}
	if e := c.syncPack(q, &s, finished.Add(-time.Second)); e != nil || s.PackJob == nil || s.PackJob.State != "ready" || c.launch != nil {
		t.Fatal("stale poll allowed launch", e)
	}
	s = Screen{}
	if e := c.syncPack(q, &s, finished.Add(time.Second)); e != nil || s.PackJob != nil || c.launch != nil || ctx.Err() == nil {
		t.Fatal("revoked invite allowed launch", e)
	}
}

func TestTechnicAfterFirstPlay(t *testing.T) {
	base := "[General]\nConfigVersion=1.3\nInstanceType=OneSix\nname=Hexxit II\n"
	ui := "[UI]\nmods_Page\\ColumnSizes=\"{\\\"Last Modified\\\":100,\\\"Provider\\\":100}\"\n"
	defaults := "JavaArchitecture=64\nJavaRealArchitecture=amd64\nJavaSignature=abcdef\nJavaVendor=Oracle Corporation\nJavaVersion=1.8.0_202\nOverrideCommands=false\nPreLaunchCommand=\nPostExitCommand=\nWrapperCommand=\n"
	good := func(extra string) bool {
		return samePackMetadata("instance.cfg", technicSettings([]byte(base+extra)), []byte(base))
	}
	if !good(defaults + ui) {
		t.Fatal("first play metadata")
	}
	for _, bad := range []string{"PreLaunchCommand=run\n", "OverrideCommands=true\n", "OverrideCommands=false\nWrapperCommand=/different\n", ui + "[General]\nPreLaunchCommand=run\n", defaults + "OverrideCommands=true\n"} {
		if good(bad) {
			t.Fatal(bad)
		}
	}
}
