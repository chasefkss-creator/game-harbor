package packhub

import (
	"crypto/sha256"
	_ "embed"
	"fmt"
	"regexp"
	"strings"
)

// Source and deterministic build instructions live beside the embedded plugin.
//
//go:embed launchcompat164/LaunchCompat164.jar
var launchCompat164 string

func isVanillaOverhaul164(p Plan) bool {
	return p.ManagedType == "atlauncher" && p.ManagedID == "VanillaOverhaul" && p.ManagedVersion == "1.1.5b" &&
		p.Game == "1.6.4" && p.Loader == "forge" && p.LoaderVersion == "9.11.1.965"
}

// Only touch the two bundled Forge settings. In particular, don't replace a
// provider's JAR or change the contents of a remote, checksummed download.
func addVanillaOverhaulCompat(files *adapterFiles) error {
	const plugin = "mods/LaunchCompat164.jar"
	if _, exists := files.index[strings.ToLower(plugin)]; exists {
		return fmt.Errorf("Vanilla Overhaul already contains %s. Review the changed release before installing.", plugin)
	}
	update := regexp.MustCompile(`(?m)^[ \t]*B:"Check Updates"=(true|false)[ \t]*\r?$`)
	for _, path := range []string{"config/wuppy29_peacefulpack.cfg", "config/wuppy29_slimedungeon.cfg"} {
		i, ok := files.index[path]
		if !ok || files.list[i].Data == nil || files.list[i].Optional {
			return fmt.Errorf("Vanilla Overhaul is missing the bundled settings in %s.", path)
		}
		file := &files.list[i]
		matches := update.FindAllSubmatchIndex(file.Data, 2)
		if len(matches) != 1 {
			return fmt.Errorf("Vanilla Overhaul changed the Check Updates setting in %s.", path)
		}
		start, end := matches[0][2], matches[0][3]
		file.Data = append(append(file.Data[:start:start], "false"...), file.Data[end:]...)
		file.Size = int64(len(file.Data))
		file.Hash = fmt.Sprintf("%x", sha256.Sum256(file.Data))
	}
	data := []byte(launchCompat164)
	files.add(File{Path: plugin, Data: data, Size: int64(len(data)), Hash: fmt.Sprintf("%x", sha256.Sum256(data))})
	return nil
}
