package main

import (
	"encoding/json"
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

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
					edited.port = 16263
					err = zomboidConfig(installed, dir, edited)
					cfg = "Server/harbor.ini"
					key = "WorkshopItems=987654"
				}
				if err != nil {
					t.Fatalf("%s: %v", preset, err)
				}
				data, e := os.ReadFile(filepath.Join(dir, cfg))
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
	}{{Palworld, 8211, 8211, 8212}, {Zomboid, 16261, 16262, 16263}, {Zomboid, 16261, 16261, 16263}} {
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
