package social

import (
	"encoding/json"
	"os"
	"path/filepath"
	"runtime"
	"strings"
)

// PrismLibraries returns the primary followed by additional folders in Prism
// order. It deliberately retains missing folders for the local inventory.
// Callers must re-open each path with their normal link checks before use.
func PrismLibraries(base string) []string {
	if !directStore(base) {
		return nil
	}
	root, err := os.OpenRoot(base)
	if err != nil {
		return nil
	}
	defer root.Close()
	raw := prismSmall(root, "prismlauncher.cfg")
	if st, err := root.Lstat("prismlauncher.cfg"); !os.IsNotExist(err) && (err != nil || !st.Mode().IsRegular() || st.Size() != int64(len(raw))) {
		return nil
	}
	primary := prismField(raw, "InstanceDir")
	if primary == "" {
		primary = "instances"
	}
	if runtime.GOOS == "windows" {
		primary = strings.ReplaceAll(primary, `\\`, `\`)
	}
	var extra []string
	encoded := prismField(raw, "AdditionalInstanceDirs")
	if json.Unmarshal([]byte(encoded), &extra) != nil {
		// QSettings escapes JSON quotes and backslashes in INI values.
		var plain string
		if json.Unmarshal([]byte(`"`+encoded+`"`), &plain) != nil || json.Unmarshal([]byte(plain), &extra) != nil {
			extra = nil
		}
	}
	if len(extra) > 64 {
		extra = extra[:64]
	}
	paths := []string{}
	seen := map[string]bool{}
	for i, value := range append([]string{primary}, extra...) {
		if value == "" {
			continue
		}
		value = filepath.FromSlash(value)
		if runtime.GOOS == "windows" && (strings.HasPrefix(value, `\`) || !filepath.IsAbs(value) && filepath.VolumeName(value) != "") {
			if i == 0 {
				return nil
			}
			continue
		}
		if !filepath.IsAbs(value) {
			value = filepath.Join(base, value)
		}
		value = filepath.Clean(value)
		key := value
		if runtime.GOOS == "windows" {
			key = strings.ToLower(value)
		}
		if !seen[key] {
			paths = append(paths, value)
			seen[key] = true
		}
	}
	return paths
}
