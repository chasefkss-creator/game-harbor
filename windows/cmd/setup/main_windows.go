// Game Harbor Setup contains a separate GUI application. Setup never runs a
// game server or probes Java. The desktop app handles those jobs after launch.
package main

import (
	"embed"
	"errors"
	"fmt"
	"gameharbor/windows/internal/desktop"
	"gameharbor/windows/internal/install"
	"gameharbor/windows/internal/preflight"
)

//go:embed payload/*
var bundle embed.FS

func main() {
	desktop.Run("Game Harbor Setup", func(w *desktop.Window) {
		home, err := preflight.Home()
		if err != nil {
			w.Error(err)
			w.Close()
			return
		}
		body, err := bundle.ReadFile("payload/Game Harbor.exe")
		if err != nil {
			w.Error(errors.New("This setup file is missing the desktop app. Download the complete installer from GitHub."))
			w.Close()
			return
		}
		w.Network(home, true, func() {
			target, err := install.Run(home, body)
			if err != nil {
				w.Error(fmt.Errorf("Windows could not finish installing Game Harbor. Check your app folder and Start menu, then retry.\n\n%w", err))
				return
			}
			w.Page("WINDOWS    /    INSTALLED", "Game Harbor is installed", "Open your new desktop app now or find Game Harbor in the Windows Start menu later.")
			w.Label("Ready on this PC", 36, 206, 624)
			w.Text("Your home connection and game port are saved. You can change them in Network settings inside Game Harbor.", 36, 244, 628, 78)
			w.Label("What happens next?", 36, 341, 624)
			w.Text("The app opens to My servers. No game is running yet.", 36, 378, 628, 66)
			w.Button("Finish", 332, 519, 106, false, w.Close)
			open := w.Button("Open Game Harbor", 452, 519, 220, true, func() {
				if !w.Open(target) {
					w.Error(errors.New("Windows couldn’t launch the app. Open Start and select Game Harbor."))
					return
				}
				w.Close()
			})
			desktop.Focus(open)
		}, w.Close)
	})
}
