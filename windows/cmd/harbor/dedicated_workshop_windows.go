package main

import (
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
)

type workshopChoice struct {
	Workshop, ID, Name, Build, Minimum, Maximum string
	Requires, Maps                              []string
}

// Read only metadata in local Steam libraries. Never load the subscribed code.
func localZomboidWorkshop(apps string) []workshopChoice {
	if apps == "" || !filepath.IsAbs(apps) {
		return []workshopChoice{}
	}
	folders := []string{apps}
	libs := filepath.Join(apps, "libraryfolders.vdf")
	if directPath(libs) && regularFile(libs) {
		data, _ := os.ReadFile(libs)
		for _, m := range regexp.MustCompile("(?im)^\\s*\"path\"\\s+\"([^\"]+)\"").FindAllStringSubmatch(string(data), -1) {
			lib := filepath.Clean(m[1])
			folder := filepath.Join(lib, "steamapps")
			if filepath.IsAbs(lib) && fixedDisk(lib) && !slices.ContainsFunc(folders, func(old string) bool { return strings.EqualFold(old, folder) }) {
				folders = append(folders, folder)
			}
		}
	}
	results := []workshopChoice{}
	for _, folder := range folders {
		results = append(results, scanZomboidMods(filepath.Join(folder, "workshop", "content", "108600"))...)
	}
	return results
}

var pzVersion = regexp.MustCompile("^42(\\.[0-9]{1,3}){0,2}$")

func scanZomboidMods(root string) []workshopChoice {
	choices := []workshopChoice{}
	children := func(folder string) []os.DirEntry {
		if !directPath(folder) {
			return nil
		}
		files, _ := os.ReadDir(folder)
		return files
	}
	for _, pack := range children(root) {
		if !pack.IsDir() || !workshopID.MatchString(pack.Name()) {
			continue
		}
		folder := filepath.Join(root, pack.Name(), "mods")
		for _, mod := range children(folder) {
			if !mod.IsDir() {
				continue
			}
			dir := filepath.Join(folder, mod.Name())
			for _, variant := range children(dir) {
				if !variant.IsDir() || !pzVersion.MatchString(variant.Name()) {
					continue
				}
				file := filepath.Join(dir, variant.Name(), "mod.info")
				if !directPath(file) {
					continue
				}
				st, e := os.Lstat(file)
				if e != nil || !st.Mode().IsRegular() || st.Size() > 65536 {
					continue
				}
				raw, e := os.ReadFile(file)
				if e != nil {
					continue
				}
				fields := map[string]string{}
				for _, line := range strings.Split(strings.TrimPrefix(string(raw), "\ufeff"), "\n") {
					key, value, ok := strings.Cut(line, "=")
					if ok && len(value) < 1000 {
						fields[strings.ToLower(strings.TrimSpace(key))] = strings.TrimSpace(value)
					}
				}
				item := workshopChoice{Workshop: pack.Name(), Build: variant.Name(), ID: fields["id"], Name: fields["name"], Minimum: fields["versionmin"], Maximum: fields["versionmax"]}
				if !validModName(item.ID) {
					continue
				}
				if item.Name == "" {
					item.Name = item.ID
				}
				if item.Minimum != "" {
					n, e := strconv.Atoi(strings.Split(item.Minimum, ".")[0])
					if e != nil || n > 42 {
						continue
					}
				}
				if item.Maximum != "" {
					n, e := strconv.Atoi(strings.Split(item.Maximum, ".")[0])
					if e != nil || n < 42 {
						continue
					}
				}
				for _, dep := range strings.Split(fields["require"], ",") {
					value := strings.TrimPrefix(strings.TrimSpace(dep), "\\")
					if validModName(value) {
						item.Requires = append(item.Requires, value)
					}
				}
				for _, version := range []string{variant.Name(), "common"} {
					path := filepath.Join(dir, version, "media", "maps")
					for _, m := range children(path) {
						if m.IsDir() && validModName(m.Name()) && !slices.Contains(item.Maps, m.Name()) && directPath(filepath.Join(path, m.Name(), "map.info")) {
							item.Maps = append(item.Maps, m.Name())
						}
					}
				}
				choices = append(choices, item)
				if len(choices) >= 500 {
					return choices
				}
			}
		}
	}
	return choices
}
