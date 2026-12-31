package main

import (
	"errors"
	"fmt"
	"io"
	"os"
	"strings"

	"gameharbor/windows/internal/customsync"
)

const curseEnv = "GAME_HARBOR_CURSEFORGE_KEY"

// curseKey reads the key only after an explicit opt-in. A flag would expose it
// in process listings and shell history. Never include the value in errors.
func curseKey(enabled bool) (string, error) {
	key := strings.TrimSpace(os.Getenv(curseEnv))
	if err := os.Unsetenv(curseEnv); err != nil {
		return "", errors.New("Could not clear the CurseForge key from the environment.")
	}
	if !enabled {
		return "", nil
	}
	if !customsync.ValidCurseKey(key) {
		return "", errors.New("-check-curseforge needs your approved CurseForge API key in " + curseEnv + ". Do not pass it as an option.")
	}
	return key, nil
}

func printReport(w io.Writer, r customsync.Report) {
	counts := map[customsync.State]int{}
	for _, o := range r.Outcomes {
		counts[o.State]++
		fmt.Fprintf(w, "[%s] %q\n  %s\n", o.State, o.File.Name, o.Reason)
		if o.State == customsync.StateVerified || o.State == customsync.StateServerOnly {
			continue
		}
		if o.Page != "" {
			fmt.Fprintf(w, "  Page: %s\n", o.Page)
		}
		if o.Filename != "" {
			fmt.Fprintf(w, "  Published file: %q\n", o.Filename)
		}
		// Let a person confirm that a manual download is the host's exact file.
		fmt.Fprintf(w, "  Size: %d bytes\n  SHA-512: %s\n", o.File.Size, o.File.SHA512)
	}
	fmt.Fprintf(w, "Checked %d mods: %d verified, %d server-only, %d manual required, %d unknown, %d conflicts.\n", len(r.Outcomes),
		counts[customsync.StateVerified], counts[customsync.StateServerOnly], counts[customsync.StateManual],
		counts[customsync.StateUnknown], counts[customsync.StateConflict])
	if r.Incomplete {
		fmt.Fprintln(w, "The CurseForge check did not finish. Unknown files may still be published there.")
	}
}
