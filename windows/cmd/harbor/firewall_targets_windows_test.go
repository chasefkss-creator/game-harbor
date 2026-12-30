package main

import (
	"encoding/json"
	"net/netip"
	"slices"
	"strings"
	"testing"

	"gameharbor/windows/internal/minecraft"
)

func TestFirewallTargetsUseLivePorts(t *testing.T) {
	const java = "C:\\Server Java\\bin\\java.exe"
	const terraria = "C:\\Games\\TerrariaServer.exe"
	const zomboid = "C:\\Data\\run-123\\jre64\\bin\\java.exe"
	const palworld = "C:\\Data\\run-456\\PalServer-Win64-Shipping-Cmd.exe"
	const harbor = "C:\\Program Files\\Game Harbor\\Harbor.exe"
	home := netip.MustParseAddr("192.168.1.23")
	live := firewallServers{
		minecraft: minecraft.Status{State: "running", Address: "192.168.1.23:25568", Program: java},
		terraria:  terrariaSession{terrariaState: terrariaState{Active: true, Ready: true, Address: "192.168.1.23:7783"}, program: terraria},
		valheim:   valheimState{ID: strings.Repeat("a", 24), Session: "s", Status: "Running", Join: "192.168.1.23:2462"},
		zomboid:   dedicatedSession{Status: "Running Cabin", Endpoint: "192.168.1.23:16267", program: zomboid, cancel: func() {}},
		palworld:  dedicatedSession{Status: "Running Island", Endpoint: "192.168.1.23:8214", program: palworld, cancel: func() {}},
		nightURL:  "http://192.168.1.23:18887", harbor: harbor,
	}
	want := []firewallTarget{
		{"Minecraft", java, "TCP", 25568},
		{"Terraria", terraria, "TCP", 7783},
		{"Valheim", "", "UDP", 2462},
		{"Valheim", "", "UDP", 2463},
		{"Project Zomboid", zomboid, "UDP", 16267},
		{"Project Zomboid", zomboid, "UDP", 16268},
		{"Palworld", palworld, "UDP", 8214},
		{"Game Night", harbor, "TCP", 18887},
	}
	if got := live.targets(home); !slices.Equal(got, want) {
		t.Fatalf("unexpected target list: %+v", got)
	}
	if got := live.targets(netip.MustParseAddr("192.168.1.24")); len(got) != 0 {
		t.Fatalf("targets on an old network: %+v", got)
	}
	if data, err := json.Marshal(live.minecraft); err != nil || strings.Contains(string(data), "java.exe") {
		t.Fatal("executable path should stay out of dashboard replies")
	}

	live.minecraft.State = "trial"
	live.terraria.Stopping = true
	live.valheim.Join = "Join code 123456"
	live.zomboid.cancel = nil
	live.palworld.Status = "Stopping and saving…"
	live.nightURL = ""
	if got := live.targets(home); len(got) != 0 {
		t.Fatalf("inactive servers or Crossplay offered: %+v", got)
	}
}

func TestFirewallTargetsRejectInvalidEndpoints(t *testing.T) {
	home := netip.MustParseAddr("192.168.1.23")
	live := firewallServers{
		minecraft: minecraft.Status{State: "running", Address: "127.0.0.1:25565"},
		terraria:  terrariaSession{terrariaState: terrariaState{Active: true, Ready: true, Address: "192.168.1.23:7777"}, program: "relative.exe"},
		valheim:   valheimState{ID: strings.Repeat("b", 24), Session: "s", Status: "Running", Join: "192.168.1.23:2495"},
		zomboid:   dedicatedSession{Status: "Running Cabin", Endpoint: "192.168.1.23:16262", cancel: func() {}},
		palworld:  dedicatedSession{Status: "Running Island", Endpoint: "192.168.1.23:7234", cancel: func() {}},
		nightURL:  "http://192.168.1.23:18879",
	}
	if got := live.targets(home); len(got) != 0 {
		t.Fatalf("unexpected endpoint: %+v", got)
	}
	for _, join := range []string{"0.0.0.0:2456", "192.168.1.23:2457", "192.168.1.23:80", "example.org:2456", "192.168.1.23:2456/"} {
		live.valheim.Join = join
		if got := live.targets(home); len(got) != 0 {
			t.Fatalf("accepted invalid Valheim endpoint %q: %+v", join, got)
		}
	}
}
