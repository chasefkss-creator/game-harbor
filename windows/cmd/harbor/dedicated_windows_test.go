package main

import (
	"encoding/json"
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
					err = palworldConfig(installed, dir, edited)
					cfg = "Config/WindowsServer/PalWorldSettings.ini"
					key = "PalCaptureRate=2"
				} else {
					err = zomboidConfig(installed, dir, edited)
					cfg = "Server/harbor.ini"
					key = "WorkshopItems=987654"
				}
				if err != nil {
					t.Fatalf("%s: %v", preset, err)
				}
				data, e := os.ReadFile(filepath.Join(dir, cfg))
				if e != nil || !strings.Contains(string(data), key) || !strings.Contains(string(data), edited.Name) {
					t.Fatalf("missing setting %s %v", key, e)
				}
			}
		})
	}
}
