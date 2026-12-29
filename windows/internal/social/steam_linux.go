//go:build linux && !android

package social

import (
	"os"
	"path/filepath"
)

func localSteam() ([]string, string) {
	var roots []string
	if h, e := os.UserHomeDir(); e == nil {
		for _, rel := range []string{".local/share/Steam", ".steam/steam", ".var/app/com.valvesoftware.Steam/.local/share/Steam", "snap/steam/common/.local/share/Steam"} {
			roots = append(roots, filepath.Join(h, rel))
		}
	}
	if dir := os.Getenv("XDG_DATA_HOME"); filepath.IsAbs(dir) {
		roots = append(roots, filepath.Join(dir, "Steam"))
	}
	for _, path := range []string{"/usr/bin/steam", "/usr/games/steam"} {
		if st, e := os.Stat(path); e == nil && st.Mode().IsRegular() {
			return roots, path
		}
	}
	return roots, ""
}
