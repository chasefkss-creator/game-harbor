package social

import (
	"golang.org/x/sys/windows/registry"
	"os"
	"path/filepath"
)

func localSteam() ([]string, string) {
	var roots []string
	if k, e := registry.OpenKey(registry.CURRENT_USER, "Software\\Valve\\Steam", registry.QUERY_VALUE); e == nil {
		defer k.Close()
		if root, _, e := k.GetStringValue("SteamPath"); e == nil && filepath.IsAbs(root) && len(filepath.VolumeName(root)) == 2 {
			roots = append(roots, root)
		}
	}
	if base := os.Getenv("ProgramFiles(x86)"); filepath.IsAbs(base) {
		roots = append(roots, filepath.Join(base, "Steam"))
	}
	for _, dir := range roots {
		path := filepath.Join(dir, "steam.exe")
		if st, e := os.Stat(path); e == nil && st.Mode().IsRegular() {
			return roots, path
		}
	}
	return roots, ""
}
