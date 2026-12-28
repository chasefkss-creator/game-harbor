// Game Harbor's local Windows setup wizard preview.
package main

import (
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
		wizard.Close()
	}()

	link := wizard.StartURL()
	fmt.Println("Game Harbor Setup")
	fmt.Println("Keep this window open while you set up this PC. Press Ctrl+C when finished.")
	fmt.Println(link)
	if runtime.GOOS == "windows" {
		go func() { _ = exec.Command("rundll32.exe", "url.dll,FileProtocolHandler", link).Run() }()
	}
	if err := wizard.Serve(); err != nil {
		fmt.Fprintln(os.Stderr, "Game Harbor Setup stopped:", err)
	}
}
