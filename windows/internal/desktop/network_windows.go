package desktop

import "gameharbor/windows/internal/preflight"

// Both setup and the dashboard use the same trusted network selection.
func (w *Window) Network(home string, installer bool, done func(), cancel func()) {
	section, action := "SETTINGS    /    NETWORK", "Save network"
	intro := "Choose the home Wi-Fi or Ethernet connection you want to play on."
	detail := "Game Harbor finds an available Minecraft port automatically. Once the server is running, copy its address for players on this network."
	if installer {
		section, action = "WINDOWS    /    SETUP", "Install Game Harbor"
		intro = "Install Game Harbor for this Windows account. Pick your games in the dashboard."
		detail = "Setup adds Game Harbor to Start and installs Microsoft WebView2 if needed. Only joining a friend, or not at home? Choose Skip for now. You can pick a network later, before you host."
	}
	w.Page(section, "Choose your home network", intro)
	networks, err := preflight.Networks()
	saved, _ := preflight.Load(home)
	var names []string
	selected := -1
	if len(networks) == 1 {
		selected = 0
	}
	for i, n := range networks {
		names = append(names, n.Name+"    ·    "+n.Address.String())
		if n == saved.Network {
			selected = i
		}
	}
	if err != nil || len(names) == 0 {
		names = []string{"Connect to home Wi-Fi or Ethernet, then refresh."}
		networks = nil
		selected = 0
	}
	w.Label("Choose a home connection", 36, 189, 633)
	network := w.Combo(names, selected, 36, 220, 635)

	trusted := w.Check("I trust this home network.", 36, 271, 636)
	w.Label("Play on your home network", 36, 350, 635)
	w.Text(detail, 36, 390, 635, 99)
	w.Button("Refresh", 36, 519, 114, false, func() { w.Network(home, installer, done, cancel) })
	if installer {
		// A guest joining from an invite link never hosts, and may be on a
		// network with no private address or one they shouldn't trust.
		w.Button("Skip for now", 159, 519, 107, false, done)
	}
	w.Button("Cancel", 275, 519, 110, false, cancel)
	submit := w.Button(action, 404, 519, 268, true, func() {
		i := Index(network)
		if i < 0 || i >= len(networks) || !Checked(trusted) {
			return
		}
		settings := preflight.Settings{Network: networks[i], Port: 25565}
		if saved.Network == settings.Network {
			settings = saved
		}
		if err := settings.SaveConnection(home, true); err != nil {
			w.Error(err)
			return
		}
		done()
	})
	Enable(submit, false)
	w.Change(network, func() { Mark(trusted, false); Enable(submit, false) })
	w.Change(trusted, func() { Enable(submit, Index(network) >= 0 && len(networks) > 0 && Checked(trusted)) })
	Focus(network)
}
