package desktop

import (
	"errors"
	"fmt"
	"gameharbor/windows/internal/preflight"
	"strconv"
	"strings"
)

// Network is the installer's only form. The installed application can also
// open this same form to move to a different connection without reinstalling.
func (w *Window) Network(home string, installer bool, done func(), cancel func()) {
	section, action, back := "SETTINGS    /    NETWORK", "Save network", "Back"
	intro := "Choose the connection and game port your servers will use."
	if installer {
		section, action, back = "WINDOWS    /    SETUP", "Install Game Harbor", "Cancel"
		intro = "Setup includes the desktop app. Create servers there after installation."
	}
	w.Page(section, "Choose your home network", intro)
	networks, err := preflight.Networks()
	saved, _ := preflight.Load(home)
	if saved.Port == 0 {
		saved.Port = 25565
	}
	names := []string{}
	selected := 0
	for i, n := range networks {
		names = append(names, n.Name+"    ·    "+n.Address.String())
		if n == saved.Network {
			selected = i
		}
	}
	if err != nil || len(names) == 0 {
		names = []string{"No home connection found. Connect Wi-Fi or Ethernet."}
	}
	w.Label("Home connection", 36, 182, 430)
	w.Label("Game port (TCP)", 503, 182, 169)
	network := w.Combo(names, selected, 36, 211, 444)
	port := w.Edit(strconv.Itoa(saved.Port), 503, 211, 169, 5)
	trusted := w.Check("I trust this home network.", 36, 255, 636)
	w.Label("Where will friends play?", 36, 306, 632)
	mode := w.Combo([]string{"On my home network   ·   No port forwarding needed", "From another home   ·   Show manual port forwarding steps"}, 0, 36, 335, 636)
	if saved.Forward {
		Select(mode, 1)
	}
	info := w.Text("", 36, 384, 636, 70)
	guide := w.Button("Router instructions", 36, 460, 212, false, func() {
		idx := Index(network)
		p, _ := strconv.Atoi(strings.TrimSpace(Read(port)))
		if idx < 0 || idx >= len(networks) || !preflight.ValidPort(p) {
			w.Error(errors.New("Choose your connection and game port first."))
			return
		}
		addr := networks[idx].Address.String()
		w.Message("Manual port forwarding", fmt.Sprintf("Only needed for friends outside your home. Check that your router has a public IPv4 address.\n\n1. Reserve %s for this PC in your router’s DHCP settings.\n\n2. Find Port Forwarding in your router. On ASUS, open WAN → Virtual Server / Port Forwarding.\n\n3. Add one rule for the game.\n\n    Protocol     TCP\n    Internal IP     %s\n    Internal and external port     %d\n\n4. After starting a server in the app, have a trusted friend test your public address and port from outside your Wi-Fi.\n\nForwarding exposes the game to the internet. Keep the firewall on. Never forward management ports or enable DMZ. Remove the rule when you finish. Game Harbor does not change your router or test public access.", addr, addr, p), 0x40)
	})
	w.Button("Refresh", 36, 519, 114, false, func() { w.Network(home, installer, done, cancel) })
	w.Button(back, 312, 519, 112, false, cancel)
	submit := w.Button(action, 442, 519, 230, true, func() {
		idx := Index(network)
		p, _ := strconv.Atoi(strings.TrimSpace(Read(port)))
		if idx < 0 || idx >= len(networks) {
			return
		}
		settings := preflight.Settings{Network: networks[idx], Port: p, Forward: Index(mode) == 1}
		if err := settings.Save(home, Checked(trusted)); err != nil {
			if errors.Is(err, preflight.ErrBusy) {
				if alt := preflight.Suggest(settings.Network); alt != 0 && alt != p {
					if w.Message("Port already in use", fmt.Sprintf("Port %d is in use. Switch to available port %d? Review your settings and click %s again. If you use a router rule, change both ports to %d.", p, alt, action, alt), 0x24) == 6 {
						Set(port, strconv.Itoa(alt))
					}
					return
				}
			}
			w.Error(err)
			return
		}
		done()
	})
	update := func() {
		idx := Index(network)
		p, _ := strconv.Atoi(strings.TrimSpace(Read(port)))
		ok := idx >= 0 && idx < len(networks)
		Enable(submit, ok && Checked(trusted))
		Enable(guide, ok && Index(mode) == 1)
		switch {
		case !ok:
			Set(info, "Connect to a private home network and click Refresh. Public or guest Wi-Fi is unsuitable for hosting.")
		case !preflight.ValidPort(p):
			Set(info, "Choose an available game port from 1024 to 65535. Leave the management ports private.")
		case Index(mode) == 1:
			rule := preflight.Settings{Network: networks[idx], Port: p}
			Set(info, rule.Rule()+"\r\nApply this rule yourself on your router. Public access is unverified.")
		default:
			Set(info, "Friends can join on the same network. Setup checks the local game port and leaves your router and Windows Firewall unchanged.")
		}
	}
	w.Change(network, func() { Mark(trusted, false); update() })
	w.Change(trusted, update)
	w.Change(port, update)
	w.Change(mode, update)
	update()
	Focus(network)
}
