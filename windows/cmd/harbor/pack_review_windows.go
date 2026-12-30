package main

import (
	"archive/zip"
	"context"
	"crypto/sha512"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/url"
	"os"
	"regexp"
	"slices"
	"strings"
	"time"
	"unicode"
)

// Read-only review of a managed Modrinth pack, plus a loader check for any
// instance. Nothing is extracted, installed or run. The player makes the
// reviewed change to a copy in Prism. Keep aligned with pack_review.py.

const (
	maxPackVersions = 25
	maxPackShown    = 200
	maxPackEntries  = 20000
	maxPackContents = 1 << 30
	maxPackIndex    = 8 << 20
)

var (
	packLoaderKeys = map[string]string{"fabric-loader": "fabric", "quilt-loader": "quilt", "forge": "forge", "neoforge": "neoforge"}
	packAccepts    = map[string][]string{"fabric": {"Fabric"}, "quilt": {"Quilt", "Fabric"}, "forge": {"Forge", "Legacy Forge"}, "neoforge": {"NeoForge"}}
	// NeoForge shared Forge's descriptor filename on these versions, so it proves nothing.
	packSharedNames = []string{"1.20.1", "1.20.2", "1.20.3", "1.20.4"}
	packCDN         = regexp.MustCompile(`^https://cdn\.modrinth\.com/data/([A-Za-z0-9]{8})/versions/[^/?#\\\s]+/[^/?#\\\s]+$`)
)

type packEntry struct {
	digest, project string
	optional        bool
}

type packContents struct {
	game, family, loader string
	files                map[string]packEntry
}

type packChange struct {
	From string `json:"from"`
	To   string `json:"to"`
}

type packGroup[T any] struct {
	Items []T `json:"items"`
	Total int `json:"total"`
}

func packNames(items []string) packGroup[string] {
	slices.SortFunc(items, func(a, b string) int { return strings.Compare(strings.ToLower(a), strings.ToLower(b)) })
	return packGroup[string]{append([]string{}, items[:min(len(items), maxPackShown)]...), len(items)}
}

func packReviewState(q prismRequest) (prismState, string, error) {
	var s prismState
	_, root, instance, err := openPrismInstance(q.Instance)
	if err != nil {
		return s, "", err
	}
	defer root.Close()
	defer instance.Close()
	if s, err = readPrismState(instance, q.Instance); err != nil {
		return s, "", err
	}
	if s.revision != q.Revision {
		return s, "", errPrismChanged
	}
	loader, _, _ := strings.Cut(strings.ToLower(s.profile.Loader), " ")
	if packAccepts[loader] == nil {
		return s, "", errors.New("This check needs a Fabric, Quilt, Forge or NeoForge instance.")
	}
	return s, loader, nil
}

// packReleases returns the installed release, then newer ones for this loader
// on an equally stable channel.
func packReleases(ctx context.Context, s prismState, loader string) (old modrinthRelease, newer []modrinthRelease, err error) {
	project, release := s.values["ManagedPackID"], s.values["ManagedPackVersionID"]
	if s.values["ManagedPack"] != "true" || s.values["ManagedPackType"] != "modrinth" ||
		!modrinthID.MatchString(project) || !modrinthID.MatchString(release) {
		return old, nil, errors.New("Prism has no Modrinth pack record for this instance. Check other packs in Prism.")
	}
	var rows []modrinthRelease
	if err = modrinthAPI(ctx, "project/"+project+"/version", url.Values{"include_changelog": {"false"}}, &rows); err != nil {
		return old, nil, err
	}
	when := map[string]time.Time{}
	rows = slices.DeleteFunc(rows, func(r modrinthRelease) bool {
		published, err := time.Parse(time.RFC3339, r.Published)
		if _, bad := r.archive(project, maxManualModpack); bad != nil || err != nil || updateChannels[r.Type] == nil {
			return true
		}
		when[r.ID] = published
		return false
	})
	at := slices.IndexFunc(rows, func(r modrinthRelease) bool { return r.ID == release })
	if at < 0 {
		return old, nil, errors.New("Modrinth no longer lists the installed pack version. Review this pack in Prism.")
	}
	old = rows[at]
	for _, r := range rows {
		if when[r.ID].After(when[old.ID]) && slices.Contains(r.Loaders, loader) && slices.Contains(updateChannels[old.Type], r.Type) {
			newer = append(newer, r)
		}
	}
	slices.SortStableFunc(newer, func(a, b modrinthRelease) int { return when[b.ID].Compare(when[a.ID]) })
	return old, newer[:min(len(newer), maxPackVersions)], nil
}

func packVersions(ctx context.Context, q prismRequest) (any, error) {
	s, loader, err := packReviewState(q)
	if err != nil {
		return nil, err
	}
	old, newer, err := packReleases(ctx, s, loader)
	if err != nil {
		return nil, err
	}
	rows := []map[string]any{}
	for _, r := range newer {
		file, _ := r.archive(r.ProjectID, maxManualModpack)
		rows = append(rows, map[string]any{"version": r.ID, "number": modText(r.Number, 100), "type": r.Type,
			"minecraft": r.GameVersions, "size": file.Size})
	}
	return map[string]any{"title": modText(s.values["ManagedPackName"], 100), "number": modText(old.Number, 100), "versions": rows}, nil
}

// packJar returns the name of a JAR directly inside mods, without .disabled.
func packJar(path string) string {
	name, ok := strings.CutPrefix(path, "mods/")
	name = strings.TrimSuffix(name, ".disabled")
	if !ok || strings.Contains(name, "/") || !strings.HasSuffix(strings.ToLower(name), ".jar") {
		return ""
	}
	return name
}

func packPath(name string) bool {
	return fs.ValidPath(name) && name != "." && !strings.ContainsAny(name, `\:`) &&
		!strings.ContainsFunc(name, func(r rune) bool { return !unicode.IsPrint(r) })
}

// readPack downloads one pack to a private temporary file, verifies it and
// lists what it ships.
func readPack(ctx context.Context, r modrinthRelease) (packContents, error) {
	p := packContents{files: map[string]packEntry{}}
	bad := errors.New("The modpack has an unsafe or invalid file entry.")
	file, err := r.archive(r.ProjectID, maxManualModpack)
	if err != nil {
		return p, err
	}
	temp, err := stageModpack(ctx, file, "")
	if err != nil {
		return p, err
	}
	defer os.Remove(temp)
	archive, err := zip.OpenReader(temp)
	if err != nil {
		return p, bad
	}
	defer archive.Close()
	if len(archive.File) > maxPackEntries {
		return p, bad
	}
	var index *zip.File
	seen, total := map[string]bool{}, uint64(0)
	for _, f := range archive.File {
		name := strings.TrimSuffix(f.Name, "/")
		if !packPath(name) || seen[name] || f.Flags&1 != 0 || !f.Mode().IsRegular() && !f.Mode().IsDir() ||
			f.UncompressedSize64 > maxPackContents-total {
			return p, bad
		}
		seen[name] = true
		total += f.UncompressedSize64
		if f.Name == "modrinth.index.json" {
			index = f
		}
	}
	for _, prefix := range []string{"overrides/", "client-overrides/"} {
		for _, f := range archive.File {
			path, ok := strings.CutPrefix(f.Name, prefix)
			if !ok || path == "" || f.Mode().IsDir() {
				continue
			}
			entry := packEntry{digest: fmt.Sprintf("%08x:%d", f.CRC32, f.UncompressedSize64)}
			if packJar(path) != "" {
				in, err := f.Open()
				if err != nil {
					return p, bad
				}
				sum := sha512.New()
				_, err = io.Copy(sum, prismReader{ctx, in})
				in.Close()
				if err != nil {
					return p, bad
				}
				entry.digest = hex.EncodeToString(sum.Sum(nil))
			}
			p.files[path] = entry
		}
	}
	if index == nil || index.UncompressedSize64 > maxPackIndex {
		return p, bad
	}
	in, err := index.Open()
	if err != nil {
		return p, bad
	}
	defer in.Close()
	raw, err := io.ReadAll(io.LimitReader(in, maxPackIndex+1))
	var m struct {
		FormatVersion int
		Game          string
		Dependencies  map[string]string
		Files         []struct {
			Path      string
			Hashes    map[string]string
			Env       map[string]string
			Downloads []string
		}
	}
	if err != nil || json.Unmarshal(raw, &m) != nil || m.FormatVersion != 1 || m.Game != "minecraft" || len(m.Files) > 10000 {
		return p, bad
	}
	p.game = m.Dependencies["minecraft"]
	loaders := 0
	for key, family := range packLoaderKeys {
		if version, ok := m.Dependencies[key]; ok {
			loaders++
			p.family, p.loader = family, modText(version, 40)
		}
	}
	if loaders != 1 || !slices.Contains(r.Loaders, p.family) || !slices.Contains(r.GameVersions, p.game) {
		return p, errors.New("The pack’s Minecraft version or loader doesn’t match its Modrinth listing.")
	}
	listed := map[string]bool{}
	for _, f := range m.Files {
		hash := strings.ToLower(f.Hashes["sha512"])
		if !packPath(f.Path) || listed[f.Path] || !modrinthHash.MatchString(hash) || len(f.Downloads) == 0 {
			return p, bad
		}
		listed[f.Path] = true
		if f.Env["client"] == "unsupported" {
			continue
		}
		entry := packEntry{digest: hash, optional: f.Env["client"] == "optional"}
		if match := packCDN.FindStringSubmatch(f.Downloads[0]); match != nil {
			entry.project = match[1]
		}
		p.files[f.Path] = entry
	}
	return p, nil
}

// packChanges compares either the mods or everything else.
func packChanges(before, after map[string]packEntry, mods bool) map[string]any {
	changed, removed, added := []packChange{}, []string{}, []string{}
	oldProjects, newProjects := map[string][]string{}, map[string][]string{}
	for path, old := range before {
		if strings.HasPrefix(path, "mods/") != mods {
			continue
		}
		if next, ok := after[path]; !ok {
			removed = append(removed, path)
			oldProjects[old.project] = append(oldProjects[old.project], path)
		} else if next.digest != old.digest {
			changed = append(changed, packChange{path, path})
		}
	}
	for path, next := range after {
		if _, ok := before[path]; !ok && strings.HasPrefix(path, "mods/") == mods {
			added = append(added, path)
			newProjects[next.project] = append(newProjects[next.project], path)
		}
	}
	// A new filename for the same project is an update. Only pair it when that is unambiguous.
	for project, from := range oldProjects {
		to := newProjects[project]
		if project == "" || len(from) != 1 || len(to) != 1 {
			continue
		}
		changed = append(changed, packChange{from[0], to[0]})
		removed = slices.DeleteFunc(removed, func(p string) bool { return p == from[0] })
		added = slices.DeleteFunc(added, func(p string) bool { return p == to[0] })
	}
	slices.SortFunc(changed, func(a, b packChange) int { return strings.Compare(strings.ToLower(a.From), strings.ToLower(b.From)) })
	return map[string]any{"changed": packGroup[packChange]{changed[:min(len(changed), maxPackShown)], len(changed)},
		"added": packNames(added), "removed": packNames(removed)}
}

// packLocal lists how the installed mods differ from the release Prism recorded.
func packLocal(ctx context.Context, q prismRequest, s prismState, files map[string]packEntry) (any, error) {
	type shipped struct {
		packEntry
		file string
		off  bool
	}
	base, seen := map[string]shipped{}, map[string]bool{}
	for path, entry := range files {
		if name := packJar(path); name != "" {
			base[strings.ToLower(name)] = shipped{entry, name, strings.HasSuffix(path, ".disabled")}
		}
	}
	var added, changed, off, missing []string
	if len(s.mods) > 0 {
		_, root, instance, err := openPrismInstance(q.Instance)
		if err != nil {
			return nil, err
		}
		defer root.Close()
		defer instance.Close()
		mods, _, err := openPrismMods(instance)
		if err != nil {
			return nil, err
		}
		if mods == nil {
			return nil, errPrismChanged
		}
		defer mods.Close()
		remaining := int64(maxPrismTotal)
		for _, m := range s.mods {
			key := strings.ToLower(m.File)
			seen[key] = true
			original, ok := base[key]
			if !ok {
				added = append(added, m.File)
				continue
			}
			if remaining -= m.Size; remaining < 0 {
				return nil, errors.New("The installed mods exceed 1.5 GiB in total.")
			}
			match, err := readInstalled(ctx, mods, m, nil, "local")
			if err != nil {
				return nil, err
			}
			if match.sha512 != original.digest {
				changed = append(changed, m.File)
			} else if !m.Enabled && !original.off && !original.optional {
				off = append(off, m.File)
			}
		}
	}
	for key, original := range base {
		if !seen[key] && !original.optional {
			missing = append(missing, original.file)
		}
	}
	return map[string]any{"added": packNames(added), "changed": packNames(changed), "off": packNames(off), "missing": packNames(missing)}, nil
}

func comparePack(ctx context.Context, q prismRequest) (any, error) {
	s, loader, err := packReviewState(q)
	if err != nil {
		return nil, err
	}
	if s.linked > 0 {
		return nil, errors.New("Some mods are links or unreadable. Fix them in Prism before comparing.")
	}
	old, newer, err := packReleases(ctx, s, loader)
	if err != nil {
		return nil, err
	}
	at := slices.IndexFunc(newer, func(r modrinthRelease) bool { return r.ID == q.Target })
	if at < 0 {
		return nil, errors.New("Choose a newer version from the list.")
	}
	before, err := readPack(ctx, old)
	if err != nil {
		return nil, err
	}
	after, err := readPack(ctx, newer[at])
	if err != nil {
		return nil, err
	}
	if before.family != loader || after.family != loader {
		return nil, errors.New("This version uses a different mod loader. Add it as a separate instance in Prism.")
	}
	local, err := packLocal(ctx, q, s, before.files)
	if err != nil {
		return nil, err
	}
	if _, _, err = packReviewState(q); err != nil {
		return nil, err
	}
	_, installed, _ := strings.Cut(s.profile.Loader, " ")
	return map[string]any{"title": modText(s.values["ManagedPackName"], 100),
		"number":    []string{modText(old.Number, 100), modText(newer[at].Number, 100)},
		"minecraft": []string{before.game, after.game}, "loader": []string{before.loader, after.loader},
		"edited": s.profile.Minecraft != before.game || installed != before.loader,
		"mods":   packChanges(before.files, after.files, true), "files": packChanges(before.files, after.files, false), "local": local}, nil
}

func checkPackLoaders(ctx context.Context, q prismRequest) (any, error) {
	s, loader, err := packReviewState(q)
	if err != nil {
		return nil, err
	}
	wrong, unknown, checked := []map[string]any{}, []string{}, 0
	_, root, instance, err := openPrismInstance(q.Instance)
	if err != nil {
		return nil, err
	}
	defer root.Close()
	defer instance.Close()
	mods, _, err := openPrismMods(instance)
	if err != nil {
		return nil, err
	}
	if mods != nil {
		defer mods.Close()
	}
	for _, m := range s.mods {
		if !m.Enabled {
			continue
		}
		if ctx.Err() != nil {
			return nil, errors.New("This took too long and was cancelled.")
		}
		if mods == nil {
			return nil, errPrismChanged
		}
		f, size, token, err := openPrismToken(mods, m.actual, maxPrismJar)
		if err != nil {
			return nil, err
		}
		found := []string{}
		if token == m.ID {
			for _, d := range installedDescriptors(f, size, nil) {
				if !slices.Contains(found, d.Loader) {
					found = append(found, d.Loader)
				}
			}
		}
		f.Close()
		if token != m.ID {
			return nil, errPrismChanged
		}
		checked++
		slices.Sort(found)
		if slices.ContainsFunc(found, func(l string) bool { return slices.Contains(packAccepts[loader], l) }) {
			continue
		}
		shared := loader == "neoforge" && slices.Contains(found, "Forge") && slices.Contains(packSharedNames, s.profile.Minecraft)
		if len(found) == 0 || shared {
			unknown = append(unknown, m.File)
		} else {
			wrong = append(wrong, map[string]any{"file": m.File, "loaders": found})
		}
	}
	if _, _, err = packReviewState(q); err != nil {
		return nil, err
	}
	return map[string]any{"checked": checked, "wrong": wrong, "unknown": unknown, "linked": s.linked}, nil
}
