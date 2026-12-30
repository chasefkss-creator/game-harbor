package main

import (
	"net/netip"
	"os"
	"path/filepath"
	"strings"

	"gameharbor/windows/internal/minecraft"
	"gameharbor/windows/internal/preflight"
)

// The dashboard requests a review without supplying any addresses, ports or
// executable names. Snapshot managed sessions while the dashboard gate is held.
func (a *app) firewallTargets() []firewallTarget {
	conf, err := preflight.Load(a.home)
	if err != nil {
		return nil
	}
	live := firewallServers{minecraft: a.host.Status(), valheim: valheimStatus(filepath.Join(a.home, "Valheim"))}
	if a.night.server != nil && a.night.bound.Address == conf.Network.Address {
		live.nightURL = a.night.url
		live.harbor, _ = os.Executable()
	}
	terra.Lock()
	live.terraria = terra.current
	terra.Unlock()
	dedicatedMu.Lock()
	if s := dedicatedRuns[Zomboid]; s != nil {
		live.zomboid = *s
	}
	if s := dedicatedRuns[Palworld]; s != nil {
		live.palworld = *s
	}
	dedicatedMu.Unlock()
	return live.targets(conf.Network.Address)
}

type firewallServers struct {
	minecraft         minecraft.Status
	terraria          terrariaSession
	valheim           valheimState
	zomboid, palworld dedicatedSession
	nightURL, harbor  string
}

func (live firewallServers) targets(home netip.Addr) []firewallTarget {
	if !home.Is4() || !home.IsPrivate() {
		return nil
	}
	var targets []firewallTarget
	add := func(label, endpoint, program, protocol string, first, last, count int) {
		addr, err := netip.ParseAddrPort(endpoint)
		if err != nil || addr.Addr() != home || program != "" && !filepath.IsAbs(program) {
			return
		}
		port := int(addr.Port())
		if port < first || port+count-1 > last || (port-first)%count != 0 || !preflight.ValidPort(port) {
			return
		}
		for i := range count {
			targets = append(targets, firewallTarget{Label: label, Program: program, Protocol: protocol, Port: port + i})
		}
	}
	if s := live.minecraft; s.State == "running" {
		add("Minecraft", s.Address, s.Program, "TCP", 1024, 65535, 1)
	}
	if s := live.terraria; s.Active && s.Ready && !s.Stopping {
		add("Terraria", s.Address, s.program, "TCP", 7777, 7876, 1)
	}
	if s := live.valheim; s.Status == "Running" && s.Session != "" && vhID.MatchString(s.ID) {
		// The worker communicates through status.json. Resolve the actual
		// socket owner during review, never accept a program path from disk.
		add("Valheim", s.Join, "", "UDP", 2456, 2495, 2)
	}
	if s := live.zomboid; s.cancel != nil && strings.HasPrefix(s.Status, "Running ") {
		add("Project Zomboid", s.Endpoint, s.program, "UDP", 16261, 16300, 2)
	}
	if s := live.palworld; s.cancel != nil && strings.HasPrefix(s.Status, "Running ") {
		// The adjacent port is for Steam queries. Direct joins use gameplay only.
		add("Palworld", s.Endpoint, s.program, "UDP", 8211, 8249, 1)
	}
	if endpoint, ok := strings.CutPrefix(live.nightURL, "http://"); ok {
		add("Game Night", endpoint, live.harbor, "TCP", 18880, 18889, 1)
	}
	return targets
}
