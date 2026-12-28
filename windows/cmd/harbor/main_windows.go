// Game Harbor runs independently of the installer, with all owner controls
// on this PC. Only the game process can serve players on the chosen address.
package main

import (
	"context"
	"errors"
	"fmt"
	ui "gameharbor/windows/internal/desktop"
	"gameharbor/windows/internal/minecraft"
	"gameharbor/windows/internal/preflight"
	"strings"
	"time"
)

type app struct {
	*ui.Window
	home    string
	host    *minecraft.Host
	exiting bool
}

func main() {
	ui.Run("Game Harbor", func(w *ui.Window) {
		home, err := preflight.Home()
		if err != nil {
			w.Error(err)
			w.Close()
			return
		}
		a := &app{Window: w, home: home, host: minecraft.New()}
		w.BeforeClose = func() bool {
			if idle(a.host.Status()) {
				return true
			}
			if !a.exiting && a.Message("Exit Game Harbor", "Save and stop the server before leaving Game Harbor?", 0x124) == 6 {
				a.exiting = true
				_ = a.host.Stop()
				w.Page("MY SERVERS    /    CLOSING", "Saving your world", "Keep this PC on until the server stops. Game Harbor will close automatically.")
				w.Tick = func() {
					if idle(a.host.Status()) {
						w.Close()
					}
				}
			}
			return false
		}
		a.library()
	})
}
func idle(s minecraft.Status) bool { return s.State == "stopped" || s.State == "failed" }

func (a *app) network() {
	a.Network(a.home, false, a.library, a.library)
}

func (a *app) library() {
	worlds, warning := minecraft.Library(a.home)
	settings, err := preflight.Load(a.home)
	info := "Choose a connection in Network settings before starting a server."
	if err == nil {
		info = fmt.Sprintf("%s    ·    %s    ·    TCP %d", settings.Network.Name, settings.Network.Address, settings.Port)
	}
	a.Page("DESKTOP    /    WINDOWS", "My servers", info)
	if len(worlds) == 0 {
		a.Label("Your first Minecraft Java server", 36, 195, 632)
		a.Text("1.   Choose a server name, modpack and Minecraft version.", 36, 244, 635, 38)
		a.Text("2.   Add the players you want to invite and review the game terms.", 36, 294, 635, 45)
		a.Text("3.   Start when you’re ready. Game Harbor will show the address to share.", 36, 344, 635, 54)
		a.Note("Your worlds stay on this PC. Installing or opening Game Harbor never starts a server.", 442, 62)
	} else {
		names := make([]string, len(worlds))
		for i, w := range worlds {
			names[i] = fmt.Sprintf("%d.   %s   ·   %s   ·   %s", i+1, w.Name, w.Pack.Game, w.Pack.Name)
		}
		a.Label("Saved servers", 36, 183, 620)
		list := a.Combo(names, 0, 36, 216, 635)
		pack := a.Text("", 36, 271, 635, 68)
		describe := func() {
			i := ui.Index(list)
			if i < 0 {
				return
			}
			w := worlds[i]
			ui.Set(pack, fmt.Sprintf("Minecraft Java %s    ·    %s\r\n%s", w.Pack.Game, w.Pack.Name, summary(w.Pack)))
		}
		describe()
		a.Change(list, describe)
		a.Button("Open server", 36, 356, 184, true, func() {
			i := ui.Index(list)
			if i >= 0 {
				a.details(worlds[i])
			}
		})
		a.Note("Each server has its own world and version. You can run one at a time.", 443, 62)
	}
	a.Button("Network settings", 36, 519, 191, false, a.network)
	create := a.Button("Create server", 462, 519, 210, true, a.create)
	ui.Focus(create)
	if warning != nil {
		a.Error(warning)
	}
}

func summary(p minecraft.Pack) string {
	switch {
	case p.Loader == "" && p.Name == "Vanilla":
		return "No mods required. Choose the same version in Minecraft Java."
	case p.Loader == "":
		return "Client pack only. The server runs the matching vanilla version."
	default:
		return fmt.Sprintf("Fabric %s    ·    %d required server mods", p.Loader, len(p.Mods))
	}
}

func (a *app) create() {
	a.Page("MY SERVERS    /    NEW", "Create a server", "Minecraft Java    /    Each new server gets its own world. You can start it later.")
	a.Label("Server name", 36, 177, 610)
	name := a.Edit("", 36, 205, 636, 60)
	a.Label("Modpack", 36, 257, 416)
	a.Label("Minecraft version", 466, 257, 210)
	packs := append([]minecraft.Pack{minecraft.Vanilla("")}, minecraft.Presets()...)
	names := []string{"Vanilla   ·   No mods"}
	for _, p := range packs[1:] {
		names = append(names, p.Name)
	}
	pack := a.Combo(names, 0, 36, 284, 408)
	var versions []string
	for _, v := range minecraft.Releases {
		versions = append(versions, v.Version)
	}
	version := a.Combo(versions, 0, 466, 284, 206)
	explanation := a.Text("", 36, 333, 636, 72)
	refresh := func() {
		i, j := ui.Index(pack), ui.Index(version)
		if i < 0 || j < 0 {
			return
		}
		p := packs[i]
		ui.Enable(version, i == 0)
		if i > 0 {
			for k, v := range versions {
				if v == p.Game {
					ui.Select(version, k)
					j = k
					break
				}
			}
		}
		detail := summary(p)
		if i == 2 {
			detail = "Fabric 0.20.1 with Lithium and FerriteCore on the server."
		}
		v := minecraft.Releases[j]
		match := "Choose a release."
		if i > 0 {
			match = "Version matched to pack."
		}
		ui.Set(explanation, fmt.Sprintf("%s\r\n%s   Minecraft %s needs Java %d or newer.", detail, match, v.Version, v.Java))
	}
	a.Change(pack, refresh)
	a.Change(version, refresh)
	refresh()
	a.Button("Import .mrpack", 36, 419, 190, false, func() {
		file := a.PickPack()
		if file == "" {
			return
		}
		p, err := minecraft.Import(file)
		if err != nil {
			a.Error(err)
			return
		}
		packs = append(packs, p)
		ui.Add(pack, p.Name)
		ui.Select(pack, len(packs)-1)
		refresh()
	})
	a.Text("Use a trusted Fabric pack from Modrinth. Server overrides and other loaders are unsupported.", 246, 415, 426, 80)
	a.Button("Back", 36, 519, 110, false, a.library)
	a.Button("Create server", 462, 519, 210, true, func() {
		i, j := ui.Index(pack), ui.Index(version)
		if i < 0 || j < 0 {
			return
		}
		p := packs[i]
		if i == 0 {
			p = minecraft.Vanilla(versions[j])
		}
		server, err := minecraft.Create(a.home, ui.Read(name), p)
		if err != nil {
			a.Error(err)
			return
		}
		a.details(server)
	})
	ui.Focus(name)
}

func (a *app) details(w minecraft.World) {
	a.Page("MY SERVERS    /    START", w.Name, "Minecraft Java "+w.Pack.Game+"    ·    "+w.Pack.Name)
	r, _ := minecraft.FindRelease(w.Pack.Game)
	s, err := preflight.Load(a.home)
	address := "Check Network settings before hosting."
	if err == nil {
		address = fmt.Sprintf("Home address   %s:%d     ·     Java %d or newer", s.Network.Address, s.Port, r.Java)
	}
	a.Label(address, 36, 175, 635)
	a.Label("Who can join?", 36, 222, 630)
	players := a.Edit(strings.Join(w.Players, ", "), 36, 252, 635, 150)
	a.Note("List your Minecraft Java name and up to seven friends, separated by commas.", 293, 52)
	a.Button("Read Minecraft EULA", 36, 348, 225, false, func() { a.Open("https://www.minecraft.net/en-us/eula") })
	a.Button("Get Java", 277, 348, 136, false, func() { a.Open("https://adoptium.net/temurin/releases/") })
	accept := a.Check("I accept the Minecraft EULA for this server.", 36, 404, 633)
	note := "Starting downloads the official server if needed. Keep this PC awake during play."
	if len(w.Pack.Mods) > 0 {
		note = fmt.Sprintf("Starting downloads and runs Fabric and %d server mods on this PC. Only start packs you trust.", len(w.Pack.Mods))
	}
	a.Note(note, 449, 64)
	a.Button("Back", 36, 519, 110, false, a.library)
	a.Button("Network settings", 164, 519, 191, false, a.network)
	start := a.Button("Start server", 462, 519, 210, true, func() {
		if !ui.Checked(accept) {
			return
		}
		names, e := minecraft.Players(ui.Read(players))
		if e != nil {
			a.Error(e)
			return
		}
		conf, e := preflight.Load(a.home)
		if e != nil || preflight.ValidateNetwork(conf.Network) != nil {
			a.Error(errors.New("Your connection changed. Choose your current home connection in Network settings."))
			return
		}
		if len(w.Pack.Mods) > 0 && a.Message("Trust server mods?", fmt.Sprintf("Run %s with Fabric %s and %d downloaded mods? Mods can access files as your Windows user. Continue only if you trust the pack and its authors.", w.Pack.Name, w.Pack.Loader, len(w.Pack.Mods)), 0x134) != 6 {
			return
		}
		w.Players = names
		if e := w.Store(a.home); e != nil {
			a.Error(e)
			return
		}
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		java, major := preflight.JavaVersion(ctx, r.Java)
		if major < r.Java {
			a.Error(fmt.Errorf("Minecraft %s needs Java %d or newer. Choose Get Java, install it with the PATH option, then reopen Game Harbor from Start. Your server is saved.", r.Version, r.Java))
			return
		}
		if e := a.host.Start(minecraft.Launch{DataDirectory: a.home, World: w, Java: java, Address: conf.Network.Address.String(), Port: conf.Port, Name: w.Name, Players: names}); e != nil {
			a.Error(e)
			return
		}
		a.monitor(w, conf)
	})
	ui.Enable(start, false)
	a.Change(accept, func() { ui.Enable(start, ui.Checked(accept)) })
	ui.Focus(players)
}

func (a *app) monitor(w minecraft.World, conf preflight.Settings) {
	a.Page("MY SERVERS    /    PLAY", w.Name, "Minecraft Java "+w.Pack.Game+"    ·    "+w.Pack.Name)
	state := a.Label("Preparing", 36, 184, 633)
	msg := a.Text("", 36, 218, 633, 94)
	a.Label("Join on this network", 36, 325, 630)
	address := a.Address("", 36, 364, 428)
	copyBtn := a.Button("Copy address", 484, 359, 188, false, func() { ui.Copy(address) })
	hint := "Share the address with approved players on this network. In Minecraft Java, open Multiplayer → Direct Connection."
	if conf.Forward {
		hint = "This address is for home use. Outside friends need your public address and forwarded port. Internet access has not been tested."
	}
	a.Note(hint, 421, 76)
	save := a.Button("Save now", 36, 519, 149, false, func() {
		if e := a.host.Save(); e != nil {
			a.Error(e)
		}
	})
	stop := a.Button("Save and stop", 450, 519, 222, true, func() {
		if idle(a.host.Status()) {
			a.library()
			return
		}
		_ = a.host.Stop()
	})
	a.Tick = func() {
		status := a.host.Status()
		labels := map[string]string{"preparing": "Preparing files", "starting": "Starting", "running": "Running", "failed": "Could not start", "needs-attention": "Check players", "stopping": "Saving and stopping", "stopped": "Stopped"}
		ui.Set(state, labels[status.State])
		ui.Set(msg, status.Message)
		ui.Set(address, status.Address)
		ui.Enable(copyBtn, status.Address != "")
		ui.Enable(save, status.State == "running")
		ui.Enable(stop, status.State != "stopping")
		if idle(status) {
			ui.Set(stop, "My servers")
		} else if status.State == "preparing" {
			ui.Set(stop, "Cancel start")
		} else {
			ui.Set(stop, "Save and stop")
		}
	}
	a.Tick()
}
