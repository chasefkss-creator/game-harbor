package social

import (
	"context"
	"gameharbor/windows/internal/customsync"
	"testing"
)

func TestModDiagnosticsStayLocal(t *testing.T) {
	r := summarizeMods(customsync.Report{Outcomes: []customsync.Outcome{
		{State: customsync.StateServerOnly},
		{State: customsync.StateVerified},
		{State: customsync.StateManual, File: customsync.File{Name: "manual.jar"}, Reason: "Visit the publisher"},
	}})
	if len(r.issues) != 1 || r.issues[0].Name != "manual.jar" {
		t.Fatal(r)
	}
	room := Room{CustomSync: true, Session: "local", Address: "127.0.0.1:25565", modsDir: t.TempDir()}
	j := &hostScan{room: room, status: SyncStatus{State: "checking"}, done: make(chan scanResult, 1)}
	c := Client{syncHost: j}
	j.done <- scanResult{err: r}
	c.checkScan([]Room{room})
	if j.status.State != "failed" || j.status.Approval != "" || len(j.status.Issues) != 1 {
		t.Fatal(j.status)
	}
	if c.inspectFailed([]Room{room}, room.Session, true) == nil {
		t.Fatal("no CurseForge key")
	}
	if c.inspectFailed([]Room{room}, "other", false) == nil {
		t.Fatal("wrong server")
	}
	c.Companion = true
	if c.inspectFailed([]Room{room}, room.Session, false) == nil {
		t.Fatal("phone requested a scan")
	}
}

func TestOfflineCancelAndHostReviewLocks(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	c := &Client{Home: t.TempDir(), pack: &localPack{invite: Invite{ID: "job"}, cancel: cancel}}
	defer c.Close()
	_, _ = c.Handle(Request{Op: "cancelPack", ID: "job"}, nil)
	if ctx.Err() == nil || c.pack != nil {
		t.Fatal("cancel must not need a live community")
	}
	j := &hostScan{room: Room{Session: "demo"}, status: SyncStatus{State: "review"}, digest: "pack", cancel: cancel}
	c.syncHost = j
	if !j.cancelable() {
		t.Fatal("unshared scan locked")
	}
	j.shared = true
	v := View{Me: Person{Name: "host"}, Invites: []Invite{{Source: "this", Room: j.room, CustomDigest: j.digest}}}
	c.reconcileSync(v)
	if j.cancelable() {
		t.Fatal("live invite unlocked")
	}
	v.Invites = nil
	c.reconcileSync(v)
	if !j.cancelable() {
		t.Fatal("closed invite locked")
	}
	c.sharing = &mcShare{pack: "pack", cancel: cancel}
	if !c.guestUsesScan() {
		t.Fatal("live guest share not protected")
	}
}
