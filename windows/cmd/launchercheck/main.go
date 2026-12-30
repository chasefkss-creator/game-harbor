// Command launchercheck exercises Harbor's independent Minecraft preparation
// code without reading Prism, obtaining account tokens or launching the game.
package main

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"os/signal"
	"path/filepath"
	"runtime"
	"time"

	"gameharbor/windows/internal/launcher"
)

func main() {
	version := flag.String("version", "", "Minecraft release, for example 1.12.2 or latest-release")
	platform := flag.String("platform", runtime.GOOS, "target platform (windows or linux)")
	environment := flag.Bool("environment", false, "verify a Java runtime and prepare the client classpath without executing the game")
	full := flag.Bool("files", false, "download all client assets, libraries and Java without running the game")
	flag.Parse()
	if flag.NArg() != 0 || *version == "" {
		flag.Usage()
		os.Exit(2)
	}
	cache, err := os.UserCacheDir()
	if err != nil {
		fmt.Fprintln(os.Stderr, "No per-user cache is available.")
		os.Exit(1)
	}
	ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt)
	ctx, timeout := context.WithTimeout(ctx, 10*time.Minute)
	prepare := launcher.PrepareRelease
	if *environment {
		prepare = launcher.CheckEnvironment
	}
	if *full {
		prepare = launcher.PrepareFiles
	}
	report, err := prepare(ctx, filepath.Join(cache, "GameHarbor", "launcher"), *version, *platform, runtime.GOARCH)
	timeout()
	cancel()
	if err == nil {
		err = json.NewEncoder(os.Stdout).Encode(report)
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}
