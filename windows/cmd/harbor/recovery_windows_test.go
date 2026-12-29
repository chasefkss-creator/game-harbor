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
	// The second clean stop in one Harbor process must also work.
	found, took, err := palRun(t, local, installed, room, "run")
	if err != nil || !found {
		t.Fatal("recovery:", found, err)
	}
	if took > 60*time.Second {
		t.Fatal("the server ignored its stop signal", took)
	}
	n, now := palProgress(t, local, room)
	if n != 3 || now < before+3 {
		t.Fatalf("lost progress: %d snapshots, %d then %d", n, before, now)
	}
	if leftovers(local, room) != 0 {
		t.Fatal("left a server copy behind")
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
	put(sessionWorld(old, Palworld), "old", now.Add(-time.Hour))
	put(next, "new", now)
	prior, next, err := roomSnapshot(local, room)
	if err != nil {
		t.Fatal(err)
	}
	if found, err := recoverSession(dir, room, prior, next); found || err != nil {
		t.Fatal("replaced a newer save", err)
	}
	if _, err := os.Stat(old); err != nil {
		t.Fatal("removed the older session")
	}
	// A server that is still running blocks a second one on the same world.
	put(sessionWorld(old, Palworld), "newest", now.Add(time.Hour))
	if err := recordProcess(filepath.Join(dir, "server.json"), os.Getpid()); err != nil {
		t.Fatal(err)
	}
	if found, err := recoverSession(dir, room, prior, next); found || err != errStillRunning {
		t.Fatal("moved a save in use", found, err)
	}
	os.Remove(filepath.Join(dir, "server.json"))
	if found, err := recoverSession(dir, room, prior, next); !found || err != nil {
		t.Fatal("newer session was not recovered", err)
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
	reply, ok := a.guestReply(s, nightInput{Op: "get", Token: "x"})
	var v map[string]string
	if !ok || json.Unmarshal(reply, &v) != nil || v["error"] == "" {
		t.Fatal(string(reply))
	}
	if !a.gate.TryLock() {
		t.Fatal("the reply still holds the dashboard")
	}
	a.gate.Unlock()
	if _, ok = a.guestReply(&http.Server{}, nightInput{}); ok {
		t.Fatal("answered for a closed server")
	}
}
