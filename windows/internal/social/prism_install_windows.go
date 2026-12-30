package social

import (
	"golang.org/x/sys/windows/registry"
	"path/filepath"
	"strings"
)

// PrismInstallFolder returns the local installation registered by Prism Setup.
func PrismInstallFolder() string {
	k, err := registry.OpenKey(registry.CURRENT_USER, `Software\Microsoft\Windows\CurrentVersion\Uninstall\PrismLauncher`, registry.QUERY_VALUE)
	if err != nil {
		return ""
	}
	defer k.Close()
	value, _, err := k.GetStringValue("InstallLocation")
	folder := strings.Trim(value, `"`)
	if err != nil || !filepath.IsAbs(folder) || len(filepath.VolumeName(folder)) != 2 {
		return ""
	}
	return folder
}
