package packhub

import (
	"errors"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"strings"
	"unicode"
	"unicode/utf8"
)

var reserved = regexp.MustCompile(`(?i)^(con|prn|aux|nul|com[0-9]|lpt[0-9])$`)

func safePath(name string) bool {
	if !fs.ValidPath(name) || name == "." || len(name) > 512 || strings.ContainsAny(name, `\:*?"<>|`) || !utf8.ValidString(name) || strings.IndexFunc(name, func(r rune) bool { return !unicode.IsPrint(r) }) >= 0 {
		return false
	}
	for _, part := range strings.Split(name, "/") {
		stem, _, _ := strings.Cut(part, ".")
		if len(part) > 220 || strings.Trim(part, " .") != part || reserved.MatchString(strings.TrimSpace(stem)) {
			return false
		}
	}
	return true
}
func allowFile(name string) bool {
	if !safePath(name) {
		return false
	}
	name = strings.ToLower(name)
	switch path.Ext(name) {
	case ".exe", ".msi", ".com", ".cmd", ".bat", ".vbs", ".dll", ".sh", ".so", ".dylib", ".desktop", ".ps1", ".lnk", ".url", ".scr", ".py", ".reg":
		return false
	}
	dir, _, nested := strings.Cut(name, "/")
	if !nested {
		return name == "options.txt" || name == "optionsof.txt" || name == "optionsshaders.txt"
	}
	switch dir {
	case "flan", "animation", "chocolate", "asm", "mods", "config", "defaultconfigs", "resourcepacks", "texturepacks", "shaderpacks", "scripts", "kubejs", "resources", "global_packs", "datapacks", "patchouli_books", "customnpcs", "journeymap", "structures", "ftbquests", "fancymenu", "openloader", "overrides", "coremods", "jarmods", "libraries", "local", "schematics", "paxi", "groovy", "crafttweaker", "packmenu", "globalpacks", "serverconfig":
		return true
	}
	return false
}

func checkedRoot(dir string) (*os.Root, error) {
	if !filepath.IsAbs(dir) || strings.HasPrefix(dir, `\\`) {
		return nil, errors.New("Choose a local folder.")
	}
	for p := filepath.Clean(dir); filepath.Dir(p) != p; p = filepath.Dir(p) {
		info, err := os.Lstat(p)
		if err != nil {
			return nil, err
		}
		if !info.IsDir() || info.Mode()&os.ModeSymlink != 0 {
			return nil, errors.New("Linked folders are not supported.")
		}
	}
	return os.OpenRoot(dir)
}
