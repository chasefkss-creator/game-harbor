package social

import (
	"archive/zip"
	"bytes"
	"crypto/sha512"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"path/filepath"
	"strings"

	"gameharbor.local/pack-helper/packcheck"
)

// CompareArchive reads the user-selected local pack's index only. Its URLs,
// overrides and scripts are never used. A match has no publisher guarantee.
func CompareArchive(profileID string, archive []byte) (ModComparison, error) {
	t, e := comparisonIndex(archive)
	if e != nil {
		return ModComparison{}, e
	}
	return compareLocal(profileID, t)
}

var errCompareIndex = errors.New("Choose a Minecraft .mrpack up to 4 MB with a readable Modrinth index and one supported loader.")

func comparisonIndex(data []byte) (compareTarget, error) {
	var t compareTarget
	if len(data) > 4<<20 || bytes.Count(data, []byte("PK\x01\x02")) > 2000 {
		return t, errCompareIndex
	}
	z, e := zip.NewReader(bytes.NewReader(data), int64(len(data)))
	if e != nil || len(z.File) > 2000 {
		return t, errCompareIndex
	}
	var index *zip.File
	embeddedMods := false
	for _, file := range z.File {
		lower := strings.ToLower(file.Name)
		if !file.FileInfo().IsDir() && (strings.HasPrefix(lower, "overrides/mods/") || strings.HasPrefix(lower, "client-overrides/mods/")) {
			embeddedMods = true
		}
		if !strings.EqualFold(file.Name, "modrinth.index.json") {
			continue
		}
		if index != nil || file.Name != "modrinth.index.json" || !file.Mode().IsRegular() || file.UncompressedSize64 > 1<<20 || file.Flags&1 != 0 {
			return t, errCompareIndex
		}
		index = file
	}
	if index == nil {
		return t, errCompareIndex
	}
	r, e := index.Open()
	if e != nil {
		return t, errCompareIndex
	}
	raw, e := io.ReadAll(io.LimitReader(r, (1<<20)+1))
	r.Close()
	if e != nil || len(raw) > 1<<20 {
		return t, errCompareIndex
	}
	var m struct {
		FormatVersion         int
		Name, VersionID, Game string
		Dependencies          map[string]string
		Files                 []packcheck.Entry
	}
	if json.Unmarshal(raw, &m) != nil || m.FormatVersion != 1 || m.Game != "minecraft" || !componentVersion.MatchString(m.Dependencies["minecraft"]) || len(m.Dependencies) != 2 || !valid(m.Name, 180) || !valid(m.VersionID, 180) {
		return t, errCompareIndex
	}
	t.required = Installation{Pack: prismLabel(m.Name + " " + m.VersionID), Version: m.Dependencies["minecraft"]}
	for k, v := range m.Dependencies {
		if k == "minecraft" {
			continue
		}
		loader := map[string]string{"fabric-loader": "fabric", "quilt-loader": "quilt", "forge": "forge", "neoforge": "neoforge"}[k]
		if loader == "" || !validLoader(loader, v) {
			return t, errCompareIndex
		}
		t.required.Loader, t.required.LoaderVersion = loader, v
	}
	if !checkIndexPaths(m.Files) {
		return t, errCompareIndex
	}
	t.receipt = fmt.Sprintf("%x", sha512.Sum512(data))
	t.localArchive = true
	t.files = m.Files
	if embeddedMods {
		t.guidance = "This archive also bundles mods outside its file list. Check those with the host."
	}
	if normalized, note := packcheck.LocalMagicFiles(data); normalized != nil {
		t.files = normalized
		t.notice = note
	}
	return t, nil
}

// Accept only a single basename in each client asset directory. In particular,
// even the optional entries of an untrusted file must never make us probe
// unrelated paths in an instance.
func checkIndexPaths(files []packcheck.Entry) bool {
	if len(files) == 0 || len(files) > 1500 {
		return false
	}
	seen := map[string]bool{}
	var total int64
	for _, item := range files {
		for k, v := range item.Env {
			if k != "server" && k != "client" || v != "optional" && v != "unsupported" && v != "required" {
				return false
			}
		}
		if item.Env["client"] == "unsupported" {
			continue
		}
		kind, file, ok := strings.Cut(item.Path, "/")
		if !ok || !valid(file, 220) || !fs.ValidPath(item.Path) || !filepath.IsLocal(item.Path) || strings.ContainsAny(file, "/\\:*?\"<>|") || strings.Trim(file, " .") != file {
			return false
		}
		name := strings.ToLower(item.Path)
		switch kind {
		case "mods":
			if !strings.HasSuffix(strings.TrimSuffix(name, ".disabled"), ".jar") {
				return false
			}
		case "resourcepacks", "shaderpacks":
			if !strings.HasSuffix(name, ".zip") {
				return false
			}
		default:
			return false
		}
		key := strings.TrimSuffix(name, ".disabled")
		if seen[key] || item.Size <= 0 || item.Size > 256<<20 || !packHashFormat.MatchString(strings.ToLower(item.Hashes.SHA512)) || len(item.Hashes.SHA1) != 40 {
			return false
		}
		if _, e := hex.DecodeString(item.Hashes.SHA1); e != nil {
			return false
		}
		seen[key] = true
		total += item.Size
		if total > 2<<30 {
			return false
		}
	}
	return true
}
