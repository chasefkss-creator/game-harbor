package main

import (
	"encoding/json"
	"gameharbor/windows/internal/social"
	"strings"
	"testing"
)

func TestCustomLoadersFromHost(t *testing.T) {
	const dir = "/srv/harbor/world/mods"
	for _, v := range []struct{ version, loader, number, want string }{
		{"1.20.1", "forge", "47.2.17", dir},
		{"1.21.1", "neoforge", "21.1.90", dir},
		{"1.21.1", "forge", "47.2.17", ""},
		{"1.21.1", "quilt", "0.27.1", dir},
		{"26.3", "quilt", "0.27.1", ""},
	} {
		w := world{Room: social.Room{Game: "Minecraft", Session: "demo", Version: v.version, Loader: v.loader, LoaderVersion: v.number, CustomSync: true}, ModsDir: dir}
		w.markCustom()
		if w.ModsDir != v.want || w.CustomSync != (v.want != "") {
			t.Fatal("unexpected mods folder", v, w.ModsDir)
		}
	}
}

func TestCustomModsFromHost(t *testing.T) {
	const dir = "/srv/harbor/world/mods"
	pin := "GH1.1KVo5zza.TB8JallB.26.3.0.20.1." + strings.Repeat("a", 128)
	for _, v := range []struct {
		name, game, loader, version, code, dir, want string
	}{
		{"custom", "Minecraft", "fabric", "0.20.1", "GH2." + strings.Repeat("a", 128), dir, dir},
		{"modified", "Minecraft", "fabric", "0.20.1", "", dir, dir},
		{"published", "Minecraft", "fabric", "0.20.1", pin, dir, ""},
		{"vanilla", "Minecraft", "vanilla", "", "", dir, ""},
		{"forge", "Minecraft", "forge", "47.2.17", "", dir, ""},
		{"no loader version", "Minecraft", "fabric", "", "", dir, ""},
		{"other game", "Terraria", "fabric", "0.20.1", "", dir, ""},
		{"relative", "Minecraft", "fabric", "0.20.1", "", "world/mods", ""},
		{"unclean", "Minecraft", "fabric", "0.20.1", "", "/srv/harbor/../mods", ""},
		{"unmarked", "Minecraft", "fabric", "0.20.1", "", "", ""},
	} {
		line, err := json.Marshal(map[string]any{"Rooms": []any{map[string]string{
			"Game": v.game, "Session": "demo", "Version": "26.3", "Loader": v.loader,
			"LoaderVersion": v.version, "SyncCode": v.code, "ModsDir": v.dir}}})
		if err != nil {
			t.Fatal(err)
		}
		var c companion
		var session string
		for range 2 {
			c.follow(strings.NewReader(string(line)))
			w := c.current().Rooms[0]
			if w.ModsDir != v.want {
				t.Fatalf("%s: got %q", v.name, w.ModsDir)
			}
			if session != "" && w.Session != session {
				t.Fatalf("%s: session changed", v.name)
			}
			session = w.Session
			out, err := json.Marshal(social.Screen{Rooms: []social.Room{w.Room}})
			if err != nil || strings.Contains(string(out), "/srv/harbor") {
				t.Fatalf("%s: local path in page data", v.name)
			}
		}
	}
}
