// Command syncpack is the Preview 28 developer entry point. It does not run
// a server or publish invitations. Only an explicit lookup sends hashes.
package main

import (
	"context"
	"flag"
	"fmt"
	"net/http"
	"os"
	"os/signal"
	"time"

	"gameharbor/windows/internal/customsync"
)

func main() {
	if err := run(); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

func run() error {
	dir := flag.String("mods", "", "server mods directory")
	game := flag.String("minecraft", "", "exact Minecraft version")
	fabric := flag.String("fabric", "", "exact Fabric loader version")
	forge := flag.String("forge", "", "exact Forge version, for Minecraft 1.20.1")
	neoforge := flag.String("neoforge", "", "exact NeoForge version, for Minecraft 1.20.6 and 1.21.x")
	quilt := flag.String("quilt", "", "exact Quilt loader version, for Minecraft 1.20.1 through 1.21.x")
	output := flag.String("out", "", "new .mrpack file for Pack Helper")
	online := flag.Bool("check-modrinth", false, "send enabled mod hashes to Modrinth to create a client pack")
	report := flag.Bool("report", false, "with -check-modrinth, list the result for every mod without creating a pack")
	curse := flag.Bool("check-curseforge", false, "also send fingerprints of mods missing from Modrinth to CurseForge (reads your approved API key from "+curseEnv+")")
	flag.Parse()
	key, err := curseKey(*curse)
	if err != nil {
		return err
	}
	if *dir == "" || flag.NArg() != 0 {
		return fmt.Errorf("Specify a server mods folder with -mods. Use -help for options.")
	}
	if (*report || *curse) && !*online {
		return fmt.Errorf("-report and -check-curseforge need -check-modrinth.")
	}
	if *report && *output != "" {
		return fmt.Errorf("Use either -report or -out.")
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()
	if !*online {
		if *output != "" {
			return fmt.Errorf("Export needs -check-modrinth to send hashes to Modrinth.")
		}
		files, err := customsync.Scan(ctx, *dir)
		if err != nil {
			return err
		}
		fmt.Printf("Offline scan found %d enabled JARs. No hashes sent.\n", len(files))
		return nil
	}
	loader, version, chosen := "", "", 0
	for _, v := range [][2]string{{"fabric", *fabric}, {"forge", *forge}, {"neoforge", *neoforge}, {"quilt", *quilt}} {
		if v[1] != "" {
			loader, version = v[0], v[1]
			chosen++
		}
	}
	if *report && chosen == 0 {
		loader = "fabric"
		chosen = 1
	}
	if (!*report && *output == "") || chosen != 1 || *game == "" {
		return fmt.Errorf("Export needs -minecraft, -out and one of -fabric, -forge, -neoforge or -quilt.")
	}
	ctx, cancel := context.WithTimeout(ctx, 5*time.Minute)
	defer cancel()
	client := &http.Client{Timeout: 45 * time.Second}
	if *report {
		r, err := customsync.Inspect(ctx, client, *dir, *game, loader, key)
		if err != nil {
			return err
		}
		printReport(os.Stdout, r)
		if !r.Ready() {
			return fmt.Errorf("This setup is not ready to share.")
		}
		return nil
	}
	result, err := customsync.PrepareFor(ctx, client, *dir, *game, loader, version)
	if err != nil {
		// Explain every blocked file, not only the first. Nothing is exported.
		if r, e := customsync.Inspect(ctx, client, *dir, *game, loader, key); e == nil {
			printReport(os.Stdout, r)
		}
		return fmt.Errorf("No pack created. %w", err)
	}
	f, err := os.OpenFile(*output, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if err != nil {
		return err
	}
	_, err = f.Write(result.Archive)
	if closeErr := f.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		os.Remove(*output)
		return err
	}
	fmt.Printf("Included %d required and %d optional client mods. Excluded %d server-only mods.\nReview the pack before sharing. Use this code with the matching file in Pack Helper.\n%s\n", result.Required, result.Optional, result.ServerOnly, result.Code)
	return nil
}
