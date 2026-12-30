package main

import (
	"archive/zip"
	"bytes"
	"encoding/json"
	"io"
	"os"
	"regexp"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/BurntSushi/toml"
)

// Display hints from untrusted JARs. Never use these as provider IDs, update
// inputs or export authority. A single JAR can declare several mods or loaders.
type installedDescriptor struct {
	Loader  string `json:"loader"`
	ModID   string `json:"modId"`
	Name    string `json:"name"`
	Version string `json:"version"`
}

var descriptorID = regexp.MustCompile(`^[A-Za-z0-9_][A-Za-z0-9_.+-]{0,99}$`)

const maxInstalledLabels = 16

func installedDeclarations(labels []installedDescriptor, loader string, raw []byte) []installedDescriptor {
	raw = bytes.TrimPrefix(raw, []byte("\xef\xbb\xbf"))
	if !utf8.Valid(raw) {
		return labels
	}
	key, title := "id", "name"
	var items []map[string]any
	if loader == "Forge" || loader == "NeoForge" {
		// Limit nested TOML structures and dotted keys as well as byte size.
		if bytes.Count(raw, []byte("["))+bytes.Count(raw, []byte("{"))+bytes.Count(raw, []byte(".")) > 512 {
			return labels
		}
		var meta struct {
			Mods []map[string]any `toml:"mods"`
		}
		if toml.Unmarshal(raw, &meta) != nil {
			return labels
		}
		key, title, items = "modId", "displayName", meta.Mods
	} else {
		var value any
		if json.Unmarshal(raw, &value) != nil {
			return labels
		}
		root, _ := value.(map[string]any)
		switch loader {
		case "Quilt":
			value = root["quilt_loader"]
		case "Legacy Forge":
			key = "modid"
			if list, ok := root["modList"]; ok {
				value = list
			}
		}
		switch v := value.(type) {
		case map[string]any:
			items = append(items, v)
		case []any:
			for _, item := range v {
				if obj, ok := item.(map[string]any); ok {
					items = append(items, obj)
				}
			}
		}
	}
	for _, item := range items {
		id, _ := item[key].(string)
		if !descriptorID.MatchString(id) {
			continue
		}
		meta := item
		if loader == "Quilt" {
			meta, _ = item["metadata"].(map[string]any)
		}
		name, _ := meta[title].(string)
		if name = modText(name, 100); name == "" {
			name = id
		}
		version, _ := item["version"].(string)
		if version = modText(version, 100); strings.Contains(version, "${") {
			version = ""
		}
		label := installedDescriptor{loader, id, name, version}
		if !slices.Contains(labels, label) {
			labels = append(labels, label)
			if len(labels) >= maxInstalledLabels {
				break
			}
		}
	}
	return labels
}

type fabricRequirements struct {
	Provides []string `json:"provides"`
	Requires []string `json:"requires"`
}

var fabricRequirementID = regexp.MustCompile("^[a-z][a-z0-9_-]{0,63}$")

func readFabricRequirements(raw []byte) *fabricRequirements {
	var meta struct {
		ID       string
		Provides []string
		Depends  map[string]json.RawMessage
	}
	if json.Unmarshal(bytes.TrimPrefix(raw, []byte("\xef\xbb\xbf")), &meta) != nil || len(meta.Provides)+len(meta.Depends) > 128 {
		return nil
	}
	result := &fabricRequirements{Provides: append([]string{meta.ID}, meta.Provides...), Requires: []string{}}
	for _, id := range result.Provides {
		if !fabricRequirementID.MatchString(id) {
			return nil
		}
	}
	for id := range meta.Depends {
		if !fabricRequirementID.MatchString(id) {
			return nil
		}
		result.Requires = append(result.Requires, id)
	}
	slices.Sort(result.Requires)
	return result
}

func installedDescriptors(f *os.File, size int64, isolation *installedMatch) []installedDescriptor {
	// Bound central directory work before archive/zip indexes the file.
	archive, err := zip.NewReader(&previewReader{f, 4 << 20}, size)
	if err != nil || len(archive.File) > 32768 {
		return nil
	}
	var labels []installedDescriptor
	const limit = 128 << 10
	for _, format := range []struct{ file, loader string }{
		{"fabric.mod.json", "Fabric"},
		{"quilt.mod.json", "Quilt"},
		{"META-INF/mods.toml", "Forge"},
		{"META-INF/neoforge.mods.toml", "NeoForge"},
		{"mcmod.info", "Legacy Forge"},
	} {
		if isolation != nil && format.loader != "Fabric" {
			continue
		}
		var entry *zip.File
		for _, member := range archive.File {
			if member.Name == format.file {
				if entry != nil {
					entry = nil // A duplicate declaration file is ambiguous.
					break
				}
				entry = member
			}
		}
		if entry == nil || !entry.Mode().IsRegular() || entry.Flags&1 != 0 ||
			(entry.Method != zip.Store && entry.Method != zip.Deflate) ||
			entry.CompressedSize64 > limit || entry.UncompressedSize64 > limit {
			continue
		}
		in, err := entry.Open()
		if err != nil {
			continue
		}
		raw, err := io.ReadAll(io.LimitReader(in, limit+1))
		in.Close()
		if err == nil && uint64(len(raw)) == entry.UncompressedSize64 {
			if isolation != nil {
				isolation.Fabric = readFabricRequirements(raw)
				continue
			}
			labels = installedDeclarations(labels, format.loader, raw)
			if len(labels) >= maxInstalledLabels {
				break
			}
		}
	}
	return labels
}
