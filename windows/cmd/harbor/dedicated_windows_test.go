package main

import (
	"context"
	"encoding/json"
	"errors"
	"net"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"testing/synctest"
	"time"
)

func TestDedicatedStopTimer(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()
		s := dedicatedSession{cancel: cancel, Status: "Running Demo"}
		s.setStopTimer(60)
		time.Sleep(30 * time.Minute)
		s.setStopTimer(120)
		time.Sleep(45 * time.Minute)
		synctest.Wait()
		if ctx.Err() != nil {
			t.Fatal("replaced timer stopped the world")
		}
		s.setStopTimer(0)
		time.Sleep(2 * time.Hour)
		synctest.Wait()
		if s.expires != 0 || ctx.Err() != nil {
			t.Fatal("cancelled timer still active")
		}
		s.setStopTimer(15)
		time.Sleep(15 * time.Minute)
		synctest.Wait()
		if ctx.Err() == nil || s.stopTimer != nil || s.expires != 0 || !strings.HasPrefix(s.Status, "Stopping") {
			t.Fatal("timer did not initiate normal shutdown")
		}
	})
}

func TestDedicatedTimerRequest(t *testing.T) {
	home := t.TempDir()
	previous := dedicatedRuns[Palworld]
	s := &dedicatedSession{cancel: func() {}, Session: "current", Status: "Running Demo"}
	dedicatedRuns[Palworld] = s
	defer func() {
		s.setStopTimer(0)
		dedicatedRuns[Palworld] = previous
	}()
	room := HostRoom{Game: Palworld, Name: "Demo", ID: strings.Repeat("a", 32), Admin: strings.Repeat("b", 28),
		Hours: 2, Preset: "standard", Network: "lan", Settings: map[string]float64{"players": 8, "xp": 1, "capture": 1, "resources": 1}}
	s.ID = room.ID
	raw, _ := json.Marshal([]HostRoom{room})
	if err := os.WriteFile(filepath.Join(home, "dedicated-palworld.json"), raw, 0600); err != nil {
		t.Fatal(err)
	}
	change := func(session string, minutes any) error {
		payload, _ := json.Marshal(map[string]any{"Game": Palworld, "ID": room.ID, "Session": session, "Minutes": minutes})
		_, err := handleDedicated(home, "timer", string(payload))
		return err
	}
	for _, minutes := range []any{nil, -1, 999, true, "30"} {
		if change("current", minutes) == nil {
			t.Fatalf("accepted %v", minutes)
		}
	}
	if change("previous", 30) == nil || s.expires != 0 {
		t.Fatal("accepted stale session")
	}
	if err := change("current", 30); err != nil || s.expires == 0 {
		t.Fatalf("timer not set: %v", err)
	}
	if err := change("current", 0); err != nil || s.expires != 0 {
		t.Fatalf("timer not cancelled: %v", err)
	}
	s.Status = "Stopping and saving…"
	if change("current", 30) == nil {
		t.Fatal("rescheduled during shutdown")
	}
	rooms, err := dedicatedRooms(home, Palworld)
	if err != nil || rooms[0].Hours != 2 {
		t.Fatal("session change modified profile")
	}
}

func TestDedicatedProfiles(t *testing.T) {
	home := t.TempDir()
	for _, game := range []DedicatedGame{Palworld, Zomboid} {
		room := HostRoom{Game: game, Name: "Original World", Preset: "relaxed", Hours: 2, Settings: map[string]float64{"players": 8, "xp": 2, "capture": 2, "resources": 2}}
		if game == Zomboid {
			room.Settings = map[string]float64{"players": 8, "xp": 2, "zombies": .15, "day": 2}
			room.Mods = []DedicatedMod{{Workshop: "987654", ID: "Demo mod"}}
		}
		save := func() {
			b, _ := json.Marshal(room)
			ret, e := handleDedicated(home, "save", string(b))
			if e != nil {
				t.Fatal(e)
			}
			list := ret.(map[string]any)["profiles"].([]HostRoom)
			if len(list) != 1 || list[0].Admin != "" || list[0].Name != room.Name {
				t.Fatal("Invalid profile response")
			}
			room.ID = list[0].ID
		}
		save()
		load := func() HostRoom {
			b, e := os.ReadFile(filepath.Join(home, "dedicated-"+string(game)+".json"))
			if e != nil {
				t.Fatal(e)
			}
			var rooms []HostRoom
			if json.Unmarshal(b, &rooms) != nil || len(rooms) != 1 || !rooms[0].Valid() {
				t.Fatal("bad profile file")
			}
			return rooms[0]
		}
		original := load()
		room.Name = "Changed Name"
		save()
		edited := load()
		if edited.ID != original.ID || edited.Admin != original.Admin {
			t.Fatal("lost world identity")
		}
		room.Settings["players"] = 33
		b, _ := json.Marshal(room)
		if _, err := handleDedicated(home, "save", string(b)); err == nil {
			t.Fatal("invalid player count accepted")
		}
		for i := 0; i < 2; i++ {
			if prior, _, err := roomSnapshot(home, edited); err != nil || prior != "" {
				t.Fatalf("cannot retry launch %v", err)
			}
		}
		t.Run(string(game), func(t *testing.T) {
			installed := dedicatedInstall(game)
			if installed == "" {
				t.Skip("Dedicated server not installed in Steam")
			}
			for _, preset := range []string{"standard", "relaxed", "hard"} {
				edited.Preset = preset
				dir := t.TempDir()
				var err error
				var cfg, key string
				if game == Palworld {
					edited.port = 8212
					err = palworldConfig(installed, dir, edited)
					cfg = "Config/WindowsServer/PalWorldSettings.ini"
					key = "PalCaptureRate=2"
				} else {
					edited.Settings["saveMinutes"] = 11
					edited.Settings["startMonth"] = 4
					edited.Settings["multiHit"] = 1
					edited.Settings["starterKit"] = 1
					edited.Settings["pauseEmpty"] = 0
					edited.Settings["pvp"] = 1
					edited.port = 16263
					err = zomboidConfig(installed, dir, edited)
					cfg = "Server/harbor.ini"
					key = "WorkshopItems=987654"
				}
				if err != nil {
					t.Fatalf("%s: %v", preset, err)
				}
				data, e := os.ReadFile(filepath.Join(dir, cfg))
				if game == Zomboid {
					for _, option := range []string{"SaveWorldEveryMinutes=11", "PVP=true", "PauseEmpty=false"} {
						if !strings.Contains(string(data), option) {
							t.Fatal(option)
						}
					}
					lua, e := os.ReadFile(filepath.Join(dir, "Server", "harbor_SandboxVars.lua"))
					if e != nil || !strings.Contains(string(lua), "StarterKit = true") || !strings.Contains(string(lua), "MultiHitZombies = true") || !strings.Contains(string(lua), "StartMonth = 4,") {
						t.Fatal("sandbox options not applied", e)
					}
				}
				if game == Palworld && !strings.Contains(string(data), "PublicPort=8212") || game == Zomboid && (!strings.Contains(string(data), "DefaultPort=16263") || !strings.Contains(string(data), "UDPPort=16264")) {
					t.Fatal("missing fallback port")
				}
				if e != nil || !strings.Contains(string(data), key) || !strings.Contains(string(data), edited.Name) {
					t.Fatalf("missing setting %s %v", key, e)
				}
			}
		})
	}
}

func TestDedicatedPortSelection(t *testing.T) {
	for _, tc := range []struct {
		game              DedicatedGame
		first, busy, next int
	}{{Palworld, 8211, 8211, 8212}, {Palworld, 8211, 8212, 8213}, {Zomboid, 16261, 16262, 16263}, {Zomboid, 16261, 16261, 16263}} {
		if (HostRoom{Game: tc.game}).gamePort() != tc.first {
			t.Fatal("changed default port")
		}
		var opened []*net.UDPConn
		port, e := availableGamePort(tc.game, func(network string, a *net.UDPAddr) (*net.UDPConn, error) {
			if a.Port == tc.busy {
				return nil, net.ErrClosed
			}
			c, err := net.ListenUDP(network, &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1)})
			if err == nil {
				opened = append(opened, c)
			}
			return c, err
		})
		if e != nil || port != tc.next {
			t.Fatal(tc.game, port, e)
		}
		for _, c := range opened {
			if c.Close() == nil {
				t.Fatal("probe socket leaked")
			}
		}
		if _, err := availableGamePort(tc.game, func(string, *net.UDPAddr) (*net.UDPConn, error) { return nil, net.ErrClosed }); err == nil {
			t.Fatal("accepted busy ports")
		}
	}
}

func TestServerBackup(t *testing.T) {
	home := t.TempDir()
	room := HostRoom{ID: strings.Repeat("a", 32), Admin: strings.Repeat("b", 28), Name: "Local", Game: Palworld, Network: "lan", Preset: "standard", Settings: map[string]float64{"players": 8, "xp": 1, "capture": 1, "resources": 1}}
	_, next, err := roomSnapshot(home, room)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := backupDedicated(home, home, room); err == nil {
		t.Fatal("Empty backup allowed")
	}
	save := filepath.Join("SaveGames", "0", "fixture", "Level.sav")
	if err = writeOptions(filepath.Join(next, save), "saved"); err != nil {
		t.Fatal(err)
	}
	copy1, err := backupDedicated(home, home, room)
	if err != nil {
		t.Fatal(err)
	}
	copy2, err := backupDedicated(home, home, room)
	if err != nil || copy1 == copy2 {
		t.Fatal("overlapping backups", err)
	}
	for _, base := range []string{next, copy1, copy2} {
		data, e := os.ReadFile(filepath.Join(base, save))
		if e != nil || string(data) != "saved" {
			t.Fatal("missing world", e)
		}
	}
	copies, e := dedicatedCopies(home, home, room)
	if e != nil || len(copies) != 3 {
		t.Fatal("missing automatic / exported copies", copies, e)
	}
	restored := room
	restored.ID = strings.Repeat("d", 32)
	if restoreDedicated(home, home, room, restored, "../../anything") == nil {
		t.Fatal("unlisted key accepted")
	}
	if e = restoreDedicated(home, home, room, restored, "Backup-"+filepath.Base(copy1)); e != nil {
		t.Fatal(e)
	}
	prior, _, e := roomSnapshot(home, restored)
	if e != nil || !completeSave(prior, Palworld) || prior == next {
		t.Fatal("restore failed", e)
	}
	if restoreDedicated(home, home, room, restored, copies[0].Key) == nil {
		t.Fatal("replaced an existing restore")
	}
	room.Admin = strings.Repeat("c", 28)
	if _, err := backupDedicated(home, home, room); err == nil {
		t.Fatal("Foreign world allowed")
	}
}

func TestValheimBackup(t *testing.T) {
	home := t.TempDir()
	profile, err := handleValheim(home, "save", `{"Profile":{"Name":"Test","Network":"lan"}}`)
	if err != nil {
		t.Fatal(err)
	}
	p := profile.(*valheimProfile)
	raw, _ := json.Marshal(valheimRequest{Profile: *p})
	root := filepath.Join(home, "Valheim")
	if _, err = handleValheim(home, "backup", string(raw)); err == nil {
		t.Fatal("Accepted empty backup")
	}
	for _, ext := range []string{"db", "fwl"} {
		if e := writeOptions(filepath.Join(root, p.ID, "worlds_local", "Harbor."+ext), "fixture"); e != nil {
			t.Fatal(e)
		}
	}
	result, err := handleValheim(home, "backup", string(raw))
	if err != nil {
		t.Fatal(err)
	}
	if !regularFile(filepath.Join(result.(string), "Harbor.db")) {
		t.Fatal("world not backed up")
	}
	lock, err := valheimLock(root)
	if err != nil {
		t.Fatal(err)
	}
	defer lock.Close()
	if _, err = handleValheim(home, "backup", string(raw)); err == nil {
		t.Fatal("Accepted active world")
	}
}

func TestValheimAutomaticBackups(t *testing.T) {
	home := t.TempDir()
	profile, err := handleValheim(home, "save", `{"Profile":{"Name":"Test","Network":"lan"}}`)
	if err != nil {
		t.Fatal(err)
	}
	id := profile.(*valheimProfile).ID
	dir := filepath.Join(home, "Valheim", id)
	base := filepath.Join(home, "Backups", "valheim", id)
	count := func(kind string) int {
		found, _ := filepath.Glob(filepath.Join(base, "*."+kind))
		return len(found)
	}
	run := func(kind, text string) {
		t.Helper()
		if text != "" {
			// The save layout Valheim 1.0 writes.
			for _, ext := range []string{"ok", "db2", "fwl2", "chunks"} {
				path := filepath.Join(dir, "worlds_local", "Harbor", "_main.1."+ext)
				if e := errors.Join(os.MkdirAll(filepath.Dir(path), 0700), os.WriteFile(path, []byte(text), 0600)); e != nil {
					t.Fatal(e)
				}
			}
		}
		if e := valheimAutoBackup(home, dir, id, kind); e != nil {
			t.Fatal(e)
		}
	}
	run("start", "")
	if len(valheimBackups(home, id)) != 0 {
		t.Fatal("backed up a world that does not exist")
	}
	run("start", "one")
	run("start", "")
	if count("start") != 1 || count("auto") != 0 {
		t.Fatal("unchanged world copied twice")
	}
	run("auto", "") // It loaded and stopped cleanly after all.
	if count("start") != 0 || count("auto") != 1 {
		t.Fatal("clean stop did not confirm the copy")
	}
	manual, err := valheimBackup(home, dir, id, valheimSavedWorld(dir))
	if err != nil {
		t.Fatal(err)
	}
	time.Sleep(1100 * time.Millisecond) // Names sort by the second.
	for i := range 8 {
		run("auto", "session"+strconv.Itoa(i))
		run("start", "crash"+strconv.Itoa(i))
	}
	if count("auto") != valheimKeep || count("start") != valheimKeep || !regularFile(filepath.Join(manual, "Harbor", "_main.1.ok")) {
		t.Fatal("retention", count("auto"), count("start"))
	}
	if left, _ := filepath.Glob(filepath.Join(base, "*.json")); len(left) != 2*valheimKeep+1 || len(valheimBackups(home, id)) != 2*valheimKeep+1 {
		t.Fatal("leftovers", left)
	}
	copy, err := valheimRestore(home, valheimRequest{Profile: valheimProfile{ID: id}, Backup: valheimBackups(home, id)[0], CopyName: "Again"})
	if err != nil || valheimSavedWorld(filepath.Join(home, "Valheim", copy.ID)) == "" {
		t.Fatal("restore", err)
	}
}

func TestInterruptedSessionRequiresExplicitChoice(t *testing.T) {
	for _, game := range []DedicatedGame{Palworld, Zomboid} {
		t.Run(string(game), func(t *testing.T) {
			home := t.TempDir()
			room := HostRoom{ID: strings.Repeat("a", 32), Admin: strings.Repeat("b", 28), Name: "Home", Game: game, Network: "lan", Preset: "standard", Settings: map[string]float64{"players": 8, "xp": 1, "capture": 1, "resources": 1}}
			files := map[string]string{"SaveGames/0/example/Level.sav": "progress"}
			if game == Zomboid {
				room.Settings = map[string]float64{"players": 8, "xp": 1, "zombies": 1, "day": 1}
				files = map[string]string{"Saves/Multiplayer/harbor/WorldDictionary.bin": "world", "Saves/Multiplayer/harbor/players.db": "progress", "db/harbor.db": "server", "Server/harbor.ini": "ResetID=42\nServerPlayerID=99"}
			}
			prior, next, e := roomSnapshot(home, room)
			if e != nil || prior != "" {
				t.Fatal(e)
			}
			dir := filepath.Dir(filepath.Dir(next))
			interrupted := dedicatedWorld(filepath.Join(dir, "run-123"), game)
			for file, data := range files {
				if e = writeOptions(filepath.Join(interrupted, file), data); e != nil {
					t.Fatal(e)
				}
			}
			checkBlocked := func() {
				t.Helper()
				if err := runServer(context.Background(), room, home, "", nil, nil, nil, nil); err != errRecovery {
					t.Fatal("silent rollback or fresh start permitted", err)
				}
			}
			checkBlocked()
			options, e := recoveryChoices(game, prior, next)
			if e != nil || len(options) != 2 || options[0].ID == "" || options[1].source != "" {
				t.Fatal("missing recovery option for first session", e)
			}
			src, e := chooseDedicatedSave(options, options[0].ID, prior)
			if e != nil || src != interrupted {
				t.Fatal(e)
			}
			// The test mimics a clean stop recording an older snapshot.
			if err := copyServerFiles(context.Background(), src, next, false); err != nil {
				t.Fatal(err)
			}
			prior, next, e = roomSnapshot(home, room)
			if e != nil || prior == "" {
				t.Fatal(e)
			}
			checkBlocked()
			partial := dedicatedWorld(filepath.Join(dir, "run-456"), game)
			if e = writeOptions(filepath.Join(partial, "incomplete"), "partial"); e != nil {
				t.Fatal(e)
			}
			current, e := recoveryChoices(game, prior, next)
			if e != nil || len(current) != 3 || current[1].ID != "" {
				t.Fatal("missing, incomplete or stale choices", e)
			}
			for _, id := range []string{options[0].ID, "", interrupted, "../run-123"} {
				if _, err := chooseDedicatedSave(current, id, prior); err == nil {
					t.Fatal("accepted stale decision or literal path")
				}
			}
			if src, e = chooseDedicatedSave(current, current[2].ID, prior); e != nil || src != prior {
				t.Fatal("clean save must be explicitly selectable", e)
			}
			if src, e = chooseDedicatedSave(current, current[0].ID, prior); e != nil || src != interrupted {
				t.Fatal("recover selection", e)
			}
			if e = finishRecovery(current); e != nil {
				t.Fatal(e)
			}
			if choices, e := recoveryChoices(game, prior, next); e != nil || len(choices) != 0 {
				t.Fatal("resolved run still offered", e)
			}
			if !completeSave(prior, game) || !completeSave(interrupted, game) || !regularFile(filepath.Join(partial, "incomplete")) {
				t.Fatal("recovery lost originals")
			}
		})
	}
}

func TestDedicatedSettingsAndWorkshop(t *testing.T) {
	home := t.TempDir()
	room := HostRoom{ID: strings.Repeat("a", 32), Admin: strings.Repeat("b", 28), Name: "Test", Game: Palworld, Network: "lan", Preset: "standard", Settings: map[string]float64{"players": 8, "xp": 1, "capture": 1, "resources": 1, "spawn": 1.5, "daySpeed": 2, "raids": 0, "bases": 6, "deterioration": 0}}
	if !room.Valid() {
		t.Fatal("invalid profile")
	}
	writeOptions(filepath.Join(home, "DefaultPalWorldSettings.ini"), "OptionSettings=(DayTimeSpeedRate=1,bEnableInvaderEnemy=True)")
	if e := palworldConfig(home, home, room); e != nil {
		t.Fatal(e)
	}
	config, e := os.ReadFile(filepath.Join(home, "Config/WindowsServer/PalWorldSettings.ini"))
	for _, option := range []string{"DayTimeSpeedRate=2", "bEnableInvaderEnemy=False", "BaseCampMaxNumInGuild=6", "BuildObjectDeteriorationDamageRate=0", "PalSpawnNumRate=1.5"} {
		if e != nil || !strings.Contains(string(config), option) {
			t.Fatal(option, e)
		}
	}
	room.Settings["bases"] = 1.5
	if room.Valid() {
		t.Fatal("fractional guild size allowed")
	}
	for _, version := range []string{"41", "42.13"} {
		path := filepath.Join(home, "123", "mods", "Fixture", version)
		writeOptions(filepath.Join(path, "mod.info"), "name=Fixture\nid=Demo\nrequire=\\Dependency,Second\nversionMin=42.13.0")
		writeOptions(filepath.Join(path, "media", "maps", "Harbor", "map.info"), "title=Harbor")
	}
	mods := scanZomboidMods(home)
	if len(mods) != 1 || mods[0].ID != "Demo" || mods[0].Workshop != "123" || mods[0].Build != "42.13" || strings.Join(mods[0].Requires, ",") != "Dependency,Second" || strings.Join(mods[0].Maps, ",") != "Harbor" {
		t.Fatal(mods)
	}
}

func TestDedicatedPasswords(t *testing.T) {
	for _, game := range []DedicatedGame{Palworld, Zomboid} {
		t.Run(string(game), func(t *testing.T) {
			dir := t.TempDir()
			room := HostRoom{Game: game, Name: "Demo", Admin: strings.Repeat("b", 28), Preset: "standard", Settings: map[string]float64{"players": 8, "day": 1, "xp": 1}, sessionPassword: "ABCDEFGH23456789"}
			data, err := json.Marshal(room)
			if err != nil || strings.Contains(string(data), room.sessionPassword) {
				t.Fatal("session password in profile")
			}
			config, key := "Config/WindowsServer/PalWorldSettings.ini", "ServerPassword=\""+room.sessionPassword+"\""
			if game == Palworld {
				if err = writeOptions(filepath.Join(dir, "DefaultPalWorldSettings.ini"), "OptionSettings=(ServerPassword=\"old\")"); err != nil {
					t.Fatal(err)
				}
				err = palworldConfig(dir, dir, room)
			} else {
				config, key = "Server/harbor.ini", "Password="+room.sessionPassword+"\n"
				room.Resume = true
				if err = writeOptions(filepath.Join(dir, config), "Password=old\nResetID=10\n"); err != nil {
					t.Fatal(err)
				}
				if err = writeOptions(filepath.Join(dir, "media/lua/shared/Sandbox/Apocalypse.lua"), "return {\nDayLength=3,\nGlobal=1,\nPopulationMultiplier=1,\nZombies=1,\n}"); err != nil {
					t.Fatal(err)
				}
				err = zomboidConfig(dir, dir, room)
			}
			if err != nil {
				t.Fatal(err)
			}
			data, err = os.ReadFile(filepath.Join(dir, config))
			if err != nil || !strings.Contains(string(data), key) || strings.Contains(string(data), "old") {
				t.Fatal("missing or stale password", err)
			}
			previous := dedicatedRuns[game]
			defer func() { dedicatedRuns[game] = previous }()
			live := &dedicatedSession{Status: "Running Demo", Endpoint: "192.168.1.2:8211", password: room.sessionPassword, cancel: func() {}}
			dedicatedRuns[game] = live
			status := func() string {
				v, err := handleDedicated(dir, "status", `{"Game":"`+string(game)+`"}`)
				if err != nil {
					t.Fatal(err)
				}
				return v.(map[string]any)["password"].(string)
			}
			if status() != room.sessionPassword {
				t.Fatal("host lacks password")
			}
			live.saveAndStop()
			if status() != "" {
				t.Fatal("password retained after stop")
			}
		})
	}
}
