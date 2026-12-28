// Game Harbor's local Windows setup wizard preview.
package main

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"os/signal"
	"runtime"

	"gameharbor/windows/internal/setup"
)

func main() {
	wizard, err := setup.New()
	if err != nil {
		fmt.Fprintln(os.Stderr, "Game Harbor couldn’t open the setup wizard. Check that loopback access is available.")
		os.Exit(1)
	}
	defer wizard.Close()

	interrupted := make(chan os.Signal, 1)
	signal.Notify(interrupted, os.Interrupt)
	defer signal.Stop(interrupted)
	go func() {
		<-interrupted
		fmt.Println("Waiting for Minecraft to save before closing…")
		_ = wizard.StopHosting(context.Background())
		wizard.Close()
	}()

	link := wizard.StartURL()
	fmt.Println("Game Harbor Host Preview")
	fmt.Println("Keep this window open while hosting. Press Ctrl+C to save and stop Minecraft before closing.")
	fmt.Println(link)
	if runtime.GOOS == "windows" {
		go func() { _ = exec.Command("rundll32.exe", "url.dll,FileProtocolHandler", link).Run() }()
	}
	if err := wizard.Serve(); err != nil {
		fmt.Fprintln(os.Stderr, "Game Harbor Setup stopped:", err)
	}
}
