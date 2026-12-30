package main

import (
	"context"
	"encoding/json"
	"fmt"
	"gameharbor/windows/internal/minecraft"
	"net/http"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"golang.org/x/sys/windows"
)

// The stand-in server counts up from the save it was given, once a second.
func TestMain(m *testing.M) {
	mode := os.Getenv("GH_PAL_FIXTURE")
	if mode == "" {
		os.Exit(m.Run())
	}
	if mode == "lock-only" {
		var b [1]byte
		os.Stdin.Read(b[:])
		os.Exit(0)
	}
	stop := make(chan os.Signal, 1)
	signal.Notify(stop, os.Interrupt)
	file := filepath.Join("Pal", "Saved", "SaveGames", "0", "world", "Level.sav")
	os.MkdirAll(filepath.Dir(file), 0700)
	raw, _ := os.ReadFile(file)
	n, _ := strconv.Atoi(string(raw))
	save := func() { n++; os.WriteFile(file, []byte(strconv.Itoa(n)), 0600) }
	if mode == "refuse" {
		os.Exit(3)
	}
	save()
	fmt.Println("Running Palworld dedicated server on :8211")
	for i := 0; ; i++ {
		select {
		case <-stop:
			os.Exit(0)
		case <-time.After(3 * time.Second):
			save()
			if mode == "crash" {
				os.Exit(7)
			}
		}
	}
}

func palFixture(t *testing.T) (string, string, HostRoom) {
	t.Helper()
	local, installed := t.TempDir(), t.TempDir()
	exe := filepath.Join(installed, filepath.FromSlash(palServer))
	if err := os.MkdirAll(filepath.Dir(exe), 0700); err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile(os.Args[0])
	if err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(exe, raw, 0700); err != nil {
		t.Fatal(err)
	}
	config := "[/Script/Pal.PalGameWorldSettings]\r\nOptionSettings=(ServerName=\"x\",ServerPassword=\"\",AdminPassword=\"\",PublicPort=8211,ServerPlayerMaxNum=32)\r\n"
	os.WriteFile(filepath.Join(installed, "DefaultPalWorldSettings.ini"), []byte(config), 0600)
	return local, installed, HostRoom{ID: strings.Repeat("a", 32), Name: "Fixture", Admin: strings.Repeat("b", 28), Game: Palworld, Network: "lan", Preset: "standard", Settings: map[string]float64{"players": 8, "xp": 1, "capture": 1, "resources": 1}}
}

func palRun(t *testing.T, local, installed string, room HostRoom, mode string) (recovered bool, took time.Duration, err error) {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	var stopped time.Time
	err = runServer(ctx, room, local, installed, func() {
		if mode == "run" {
			stopped = time.Now()
			cancel()
		}
	}, func() { recovered = true }, func(cmd *exec.Cmd) {
		cmd.Env = append(os.Environ(), "GH_PAL_FIXTURE="+mode)
		cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true, CreationFlags: windows.CREATE_NEW_CONSOLE}
	}, signalServer)
	return recovered, time.Since(stopped), err
}

func palProgress(t *testing.T, local string, room HostRoom) (int, int) {
	t.Helper()
	backups := filepath.Join(local, "GameHarborWorlds", "palworld", room.ID, "backups")
	all, _ := os.ReadDir(backups)
	if len(all) == 0 {
		return 0, 0
	}
	raw, err := os.ReadFile(filepath.Join(backups, all[len(all)-1].Name(), "SaveGames", "0", "world", "Level.sav"))
	if err != nil {
		t.Fatal(err)
	}
	n, _ := strconv.Atoi(string(raw))
	return len(all), n
}

func leftovers(local string, room HostRoom) int {
	runs, _ := filepath.Glob(filepath.Join(local, "GameHarborWorlds", "palworld", room.ID, "run-*"))
	return len(runs)
}

func TestCrashedSessionIsRecovered(t *testing.T) {
	// Harbor has no console of its own, and a process can attach to only one.
	windows.NewLazySystemDLL("kernel32.dll").NewProc("FreeConsole").Call()
	local, installed, room := palFixture(t)
	if _, _, err := palRun(t, local, installed, room, "run"); err != nil {
		t.Fatal("first session:", err)
	}
	_, before := palProgress(t, local, room)
	if _, _, err := palRun(t, local, installed, room, "crash"); err == nil {
		t.Fatal("crash reported as a clean stop")
	}
	if n, now := palProgress(t, local, room); n != 1 || now != before || leftovers(local, room) != 1 {
		t.Fatal("crashed session was not kept apart", n, now)
	}
	// Recovery requires an explicit choice and never moves the original.
	if _, _, e := palRun(t, local, installed, room, "run"); e != errRecovery {
		t.Fatal("restarted before review", e)
	}
	prior, next, e := roomSnapshot(local, room)
	if e != nil {
		t.Fatal(e)
	}
	choices, e := recoveryChoices(room.Game, prior, next)
	if e != nil || len(choices) != 2 || choices[0].ID == "" {
		t.Fatal("no recovery option", e)
	}
	room.recovery = choices[0].ID
	// The second clean stop in one Harbor process must also work.
	found, took, err := palRun(t, local, installed, room, "run")
	if err != nil || !found {
		t.Fatal("recovery:", found, err)
	}
	if took > 60*time.Second {
		t.Fatal("the server ignored its stop signal", took)
	}
	n, now := palProgress(t, local, room)
	if n != 2 || now < before+3 {
		t.Fatalf("lost progress: %d snapshots, %d then %d", n, before, now)
	}
	if leftovers(local, room) != 1 || !completeSave(choices[0].source, room.Game) {
		t.Fatal("lost original interrupted save")
	}
	prior, next, e = roomSnapshot(local, room)
	if e != nil {
		t.Fatal(e)
	}
	if pending, e := recoveryChoices(room.Game, prior, next); e != nil || len(pending) != 0 {
		t.Fatal("reviewed session still pending", e)
	}
}

func TestFailedStartLeavesNoCopy(t *testing.T) {
	local, installed, room := palFixture(t)
	if _, _, err := palRun(t, local, installed, room, "refuse"); err == nil {
		t.Fatal("failed start reported as success")
	}
	if leftovers(local, room) != 0 {
		t.Fatal("left a server copy behind")
	}
}

func TestOlderLeftoverIsNotRecovered(t *testing.T) {
	local, _, room := palFixture(t)
	_, next, err := roomSnapshot(local, room)
	if err != nil {
		t.Fatal(err)
	}
	dir := filepath.Dir(filepath.Dir(next))
	put := func(world, text string, at time.Time) {
		file := filepath.Join(world, "SaveGames", "0", "world", "Level.sav")
		os.MkdirAll(filepath.Dir(file), 0700)
		os.WriteFile(file, []byte(text), 0600)
		os.Chtimes(file, at, at)
	}
	now := time.Now()
	old := filepath.Join(dir, "run-1")
	put(dedicatedWorld(old, Palworld), "old", now.Add(-time.Hour))
	put(next, "new", now)
	prior, next, err := roomSnapshot(local, room)
	if err != nil {
		t.Fatal(err)
	}
	choices, e := recoveryChoices(room.Game, prior, next)
	if e != nil || len(choices) != 2 {
		t.Fatal("missing options", e)
	}
	if _, e := chooseDedicatedSave(choices, "", prior); e != errRecovery {
		t.Fatal("silently replaced a newer save", e)
	}
	if src, e := chooseDedicatedSave(choices, choices[1].ID, prior); e != nil || src != prior {
		t.Fatal("missing clean save", e)
	}
	if _, err := os.Stat(old); err != nil {
		t.Fatal("removed the older session")
	}
	// A server that is still running blocks a second one on the same world.
	put(dedicatedWorld(old, Palworld), "newest", now.Add(time.Hour))
	if err := recordProcess(filepath.Join(dir, "server.json"), os.Getpid()); err != nil {
		t.Fatal(err)
	}
	if _, err := recoveryChoices(room.Game, prior, next); err != errStillRunning {
		t.Fatal("offered an active save for recovery", err)
	}
	os.Remove(filepath.Join(dir, "server.json"))
	fresh, e := recoveryChoices(room.Game, prior, next)
	if e != nil || len(fresh) != 2 || fresh[0].ID == choices[0].ID {
		t.Fatal("failed to invalidate stale choice", e)
	}
	if src, e := chooseDedicatedSave(fresh, fresh[0].ID, prior); e != nil || src != dedicatedWorld(old, Palworld) {
		t.Fatal("newer session not available", e)
	}
}

func TestFailedSaveKeepsPlans(t *testing.T) {
	a := &app{home: t.TempDir(), host: minecraft.New()}
	a.night.loaded = true
	a.night.Plans = []nightPlan{{ID: "event", Title: "Friday"}}
	if err := a.saveNights(); err != nil {
		t.Fatal(err)
	}
	// What a failed write leaves behind.
	a.night.loaded, a.night.Plans = false, nil
	if a.saveNights() == nil {
		t.Fatal("saved without loading")
	}
	a.world.ID, a.night.auto, a.night.active = "world", true, "event"
	a.finished()
	b := &app{home: a.home}
	if err := b.readNights(); err != nil || len(b.night.Plans) != 1 || b.night.Plans[0].Title != "Friday" {
		t.Fatal("plans lost", err, b.night.Plans)
	}
}

func TestGuestReplyReleasesGate(t *testing.T) {
	a := &app{home: t.TempDir(), host: minecraft.New()}
	a.night.loaded = true
	s := &http.Server{}
	a.night.server = s
	reply, ok := a.guestReply(context.Background(), s, nightInput{Op: "get", Token: "x"})
	var v map[string]string
	if !ok || json.Unmarshal(reply, &v) != nil || v["error"] == "" {
		t.Fatal(string(reply))
	}
	if !a.gate.TryLock() {
		t.Fatal("the reply still holds the dashboard")
	}
	a.gate.Unlock()
	if _, ok = a.guestReply(context.Background(), &http.Server{}, nightInput{}); ok {
		t.Fatal("answered for a closed server")
	}
}

func TestServerInheritsWorldLock(t *testing.T) {
	root := t.TempDir()
	lock, err := valheimLock(root)
	if err != nil {
		t.Fatal(err)
	}
	defer lock.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, os.Args[0], "-test.run=^$")
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true, CreationFlags: windows.CREATE_NEW_CONSOLE}
	cmd.Env = append(os.Environ(), "GH_PAL_FIXTURE=lock-only")
	pipe, err := cmd.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	defer pipe.Close()
	if err = startWithWorldLock(cmd, lock); err != nil {
		t.Fatal(err)
	}
	lock.Close() // simulate the supervisor disappearing
	if second, err := valheimLock(root); err == nil {
		second.Close()
		t.Error("server lost its exclusive save lock")
	}
	pipe.Close()
	if err = cmd.Wait(); err != nil {
		t.Fatal(err)
	}
	again, err := valheimLock(root)
	if err != nil {
		t.Fatal("lock was not released after game exit", err)
	}
	again.Close()
}

func TestGameNightStaleSharing(t *testing.T) {
	for _, op := range []string{"get", "invite"} {
		a := &app{home: t.TempDir()}
		a.night.server = &http.Server{}
		a.night.url = "http://192.168.1.2:18880"
		a.night.loaded = true
		v, err := a.nights(op, "{}")
		if err != nil || a.night.server != nil || a.night.url != "" || v.(map[string]any)["notice"] == "" || v.(map[string]any)["link"] != "" {
			t.Fatalf("%s: %v %v", op, v, err)
		}
	}
}

func TestGameNightBusyGuest(t *testing.T) {
	a := &app{home: t.TempDir()}
	s := &http.Server{}
	a.night.server = s
	a.night.loaded = true
	a.night.Plans = []nightPlan{{Guests: []nightGuest{{Invite: nightHash("fresh"), Until: time.Now().Add(time.Hour).Unix()}}}}
	ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancel()
	a.gate.Lock()
	reply, ok := a.guestReply(ctx, s, nightInput{Op: "accept", Token: "fresh"})
	a.gate.Unlock()
	var out struct{ Busy bool }
	if !ok || json.Unmarshal(reply, &out) != nil || !out.Busy {
		t.Fatalf("%s", reply)
	}
	if _, ok := a.guestReply(ctx, s, nightInput{Op: "accept", Token: "fresh"}); ok {
		t.Fatal("processed disconnected guest")
	}
	if a.night.Plans[0].Guests[0].Invite != nightHash("fresh") {
		t.Fatal("lost invitation")
	}
}

func TestGameNightUnicodeChat(t *testing.T) {
	var p nightPlan
	if !p.chat("Guest", strings.Repeat("界", 500)) || p.chat("Guest", strings.Repeat("界", 501)) || len(p.Chat) != 1 {
		t.Fatal("chat must count characters")
	}
}
