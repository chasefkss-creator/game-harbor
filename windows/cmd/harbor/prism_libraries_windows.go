package main

import (
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"

	"gameharbor/windows/internal/social"
)

type prismLibrary struct {
	Label     string         `json:"label"`
	Available bool           `json:"available"`
	Profiles  []prismProfile `json:"profiles"`
}

func prismGroups(base, primary string) map[string]string {
	groups := map[string]string{}
	for _, path := range []string{base, primary} {
		root, err := openPrismDir(path)
		if err != nil {
			break
		}
		raw, _, err := readPrismToken(root, "instgroups.json", 1<<20)
		root.Close()
		if errors.Is(err, fs.ErrNotExist) {
			continue
		}
		var file struct {
			FormatVersion any
			Groups        map[string]struct{ Instances []string }
		}
		if err == nil && json.Unmarshal(raw, &file) == nil && (file.FormatVersion == nil || fmt.Sprint(file.FormatVersion) == "1") {
			for group, row := range file.Groups {
				for _, id := range row.Instances {
					groups[id] = modText(group, 120)
				}
			}
		}
		break
	}
	return groups
}

// Keep secondary profiles out of ID-only mutation and play APIs. The editor
// resolves their opaque reference against the current root order each time.
func enrichPrismLibrary(data map[string]any) []prismLibrary {
	base := filepath.Join(os.Getenv("APPDATA"), "PrismLauncher")
	dirs := social.PrismLibraries(base)
	if len(dirs) == 0 {
		return nil
	}
	groups := prismGroups(base, dirs[0])
	label := "Windows · Primary"
	if !strings.EqualFold(dirs[0], filepath.Join(base, "instances")) {
		label = "Windows · Custom primary"
	}
	primary, _ := data["profiles"].([]prismProfile)
	for i, p := range primary {
		primary[i].Library = label
		primary[i].Group = groups[p.ID]
	}

	seen := map[string]bool{}
	var libraries []prismLibrary
	uncertain := false
	for i, dir := range dirs {
		if len(dirs) == 1 {
			break
		}
		library := prismLibrary{Label: fmt.Sprintf("Windows · Additional %d", i), Profiles: []prismProfile{}}
		root, err := openPrismDir(dir)
		if err == nil {
			var entries []fs.DirEntry
			entries, err = fs.ReadDir(root.FS(), ".")
			library.Available = err == nil
			for _, entry := range entries {
				id := entry.Name()
				if !validPrismID(id) {
					continue
				}
				if entry.Type().IsRegular() {
					continue
				}
				if entry.IsDir() {
					if _, err := root.Lstat(filepath.Join(id, "instance.cfg")); errors.Is(err, fs.ErrNotExist) {
						continue
					}
				}
				key := strings.ToLower(id)
				shadowed := seen[key]
				seen[key] = true
				if i == 0 || !entry.IsDir() {
					continue
				}
				folder, e := openPrismChild(root, id)
				if e != nil {
					continue
				}
				p, e := readPrismProfile(folder, id)
				_, token, readErr := readPrismToken(folder, "instance.cfg", 1<<20)
				folder.Close()
				if e != nil || readErr != nil {
					continue
				}
				p.Shadowed = shadowed
				p.Library = library.Label
				if !shadowed && !uncertain {
					p.Group = groups[id]
					p.Ref = fmt.Sprintf("%x", sha256.Sum256([]byte(filepath.Join(dir, id)+"\x00"+token)))
				}
				library.Profiles = append(library.Profiles, p)
			}
			root.Close()
		}
		if err != nil && !errors.Is(err, fs.ErrNotExist) {
			uncertain = true
		}
		if i > 0 {
			libraries = append(libraries, library)
		}
	}
	data["libraries"] = libraries
	return libraries
}

func resolvePrismLibrary(ref string) (string, error) {
	if len(ref) == 64 {
		for _, library := range enrichPrismLibrary(map[string]any{}) {
			for _, p := range library.Profiles {
				if p.Ref == ref {
					return p.ID, nil
				}
			}
		}
	}
	return "", errors.New("This library changed or the profile is shadowed. Refresh and select it again.")
}

func prismCopyNameFree(root *os.Root, name string) error {
	if err := prismNameFree(root, name); err != nil {
		return err
	}
	dirs := social.PrismLibraries(filepath.Join(os.Getenv("APPDATA"), "PrismLauncher"))
	if len(dirs) == 0 || !strings.EqualFold(filepath.Clean(root.Name()), dirs[0]) {
		return errPrismChanged
	}
	for _, dir := range dirs[1:] {
		extra, err := openPrismDir(dir)
		if errors.Is(err, fs.ErrNotExist) {
			continue
		}
		if err != nil {
			return err
		}
		err = prismNameFree(extra, name)
		extra.Close()
		if err != nil {
			return err
		}
	}
	return nil
}
