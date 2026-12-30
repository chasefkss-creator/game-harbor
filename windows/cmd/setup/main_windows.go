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
		setup := func() {
			w.Network(home, true, func() {
				ensureRuntime(w, func() {
					target, err := install.Run(home, body)
					if err != nil {
						w.Error(fmt.Errorf("Windows could not finish installing Game Harbor. Check your app folder and Start menu, then retry.\n\n%w", err))
						return
					}
					if !w.Open(target) {
						w.Error(errors.New("Game Harbor installed. Open it from the Windows Start menu."))
					}
					w.Close()
				})
			}, w.Close)
		}
		if install.Found(home) {
			installedPage(w, home, setup)
			return
		}
		setup()
	})
}
