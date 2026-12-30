package main

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"maps"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
)

// Checking for updates is read-only and covers every loader. Applying reuses
// the verified add-to-a-copy path, so it supports Fabric profiles only.

const (
	maxUpdateBatch    = 50
	maxUpdateSelected = 40
	maxUpdateItems    = 50
)

// Never offer a less stable channel than the installed release.
var updateChannels = map[string][]string{"release": {"release"}, "beta": {"release", "beta"}, "alpha": {"release", "beta", "alpha"}}

var updateLoaders = map[string][]string{"fabric": {"fabric"}, "quilt": {"quilt", "fabric"}, "forge": {"forge"}, "neoforge": {"neoforge"}}

var (
	fabricVersion = regexp.MustCompile(`^(\d+(?:\.\d+){0,5})(?:\+\S*)?$`)
	fabricRule    = regexp.MustCompile(`^(>=|<=|=|>|<|~|\^)?(\d+(?:\.\d+){0,5})(\.[xX*])?(?:\+\S*)?$`)
)

var errUpdateExpired = errors.New("Check for updates again. This review expired or the instance changed.")

type updateRow struct {
	ID     string `json:"id"`
	State  string `json:"state"`
	Number string `json:"number,omitempty"`
	To     string `json:"to,omitempty"`
	Type   string `json:"type,omitempty"`
}

type updateEntry struct{ source, project, release, target, kind, file string }

// One check's results, only for the instance and contents it looked at.
type updateCheck struct {
	at      string
	expires time.Time
	entries map[string]updateEntry
}

const lockedKey = "x-prismlauncher-lock-update"

var (
	updatesMu    sync.Mutex
	updateChecks = map[string]updateCheck{}
)

// updateState reads the profile as reviewed and names its loader.
func updateState(q prismRequest) (prismState, string, error) {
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
	if updateLoaders[loader] == nil || !sourceGame.MatchString(s.profile.Minecraft) {
		return s, "", errors.New("Update checks need a Fabric, Quilt, Forge or NeoForge instance on a supported version.")
	}
	return s, loader, nil
}

type updateRelease struct {
	modrinthRelease
	published time.Time
}

func modrinthReleases(ctx context.Context, link string, hashes []string, body map[string]any) (map[string]updateRelease, error) {
	bad := errors.New("Modrinth returned an incomplete answer. Try again later.")
	body["algorithm"], body["hashes"] = "sha512", hashes
	payload, _ := json.Marshal(body)
	ctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	raw, err := modPost(ctx, link, "", payload)
	if err != nil {
		return nil, bad
	}
	var page map[string]modrinthRelease
	if json.Unmarshal(raw, &page) != nil || page == nil {
		return nil, bad
	}
	out := map[string]updateRelease{}
	for hash, r := range page {
		published, err := time.Parse(time.RFC3339, r.Published)
		if !slices.Contains(hashes, hash) || err != nil || !modrinthID.MatchString(r.ID) ||
			!modrinthID.MatchString(r.ProjectID) || updateChannels[r.Type] == nil {
			return nil, bad
		}
		out[hash] = updateRelease{r, published}
	}
	return out, nil
}

// modrinthUpdates takes mod IDs to SHA-512 and fills in every file Modrinth knows.
func modrinthUpdates(ctx context.Context, files map[string]string, game, loader string, rows map[string]updateRow, entries map[string]updateEntry) error {
	var hashes []string
	for _, hash := range files {
		hashes = append(hashes, hash)
	}
	slices.Sort(hashes)
	hashes = slices.Compact(hashes)
	current, err := modrinthReleases(ctx, "https://api.modrinth.com/v2/version_files", hashes, map[string]any{})
	if err != nil {
		return err
	}
	latest := map[string]updateRelease{}
	for _, kind := range []string{"release", "beta", "alpha"} {
		var wanted []string
		for _, hash := range hashes {
			if current[hash].Type == kind {
				wanted = append(wanted, hash)
			}
		}
		if len(wanted) == 0 {
			continue
		}
		page, err := modrinthReleases(ctx, "https://api.modrinth.com/v2/version_files/update", wanted, map[string]any{
			"loaders": updateLoaders[loader], "game_versions": []string{game}, "version_types": updateChannels[kind]})
		if err != nil {
			return err
		}
		for hash, r := range page {
			latest[hash] = r
		}
	}
	for hash, r := range current {
		if found, _ := releaseFile(r, hash); !found {
			return errors.New("Modrinth returned an incomplete answer. Try again later.")
		}
	}
	for id, hash := range files {
		old, ok := current[hash]
		if !ok {
			continue
		}
		entry := updateEntry{source: "modrinth", project: old.ProjectID, release: old.ID}
		row := updateRow{State: "current", Number: modText(old.Number, 100)}
		if _, primary := releaseFile(old, hash); !primary {
			// An extra file of a release. Its replacement can't be told apart safely.
			row.State = "unchecked"
		} else if next, ok := latest[hash]; ok && next.ID != old.ID {
			fits := next.ProjectID == old.ProjectID && next.Status == "listed" &&
				slices.Contains(updateChannels[old.Type], next.Type) && slices.Contains(next.GameVersions, game) &&
				slices.ContainsFunc(next.Loaders, func(l string) bool { return slices.Contains(updateLoaders[loader], l) })
			if !fits {
				row.State = "unchecked" // Don't call a filtered-out answer up to date.
			} else if next.published.After(old.published) {
				entry.target, entry.kind = next.ID, next.Type
				row.State, row.To, row.Type = "update", modText(next.Number, 100), next.Type
			}
		}
		rows[id], entries[id] = row, entry
	}
	return nil
}

// releaseFile reports whether a release holds this file, and as its main file.
func releaseFile(r updateRelease, hash string) (found, primary bool) {
	marked := false
	for _, f := range r.Files {
		marked = marked || f.Primary
	}
	for n, f := range r.Files {
		if strings.ToLower(f.Hashes["sha512"]) == hash {
			return true, f.Primary || !marked && n == 0
		}
	}
	return false, false
}

// curseUpdate compares against the exact installed file. It reports false if
// that isn't possible.
func (c sourceClient) curseUpdate(ctx context.Context, match *installedMatch, game string) (updateRow, updateEntry, bool) {
	row := updateRow{State: "current", Number: match.Number}
	entry := updateEntry{source: "curseforge", project: match.Project, release: match.Release}
	old, err := c.release(ctx, "curseforge", match.Project, match.Release, game)
	if err != nil {
		return row, entry, false
	}
	items, err := c.releases(ctx, "curseforge", match.Project, game)
	if err != nil {
		return row, entry, false
	}
	n := slices.IndexFunc(items, func(i sourceItem) bool {
		return i.release != match.Release && i.published.After(old.published) && slices.Contains(updateChannels[old.kind], i.kind)
	})
	if n < 0 {
		return row, entry, len(items) < 50 // An eligible file may be on a later page.
	}
	entry.target, entry.kind = items[n].release, items[n].kind
	row.State, row.To, row.Type = "update", items[n].number, items[n].kind
	return row, entry, true
}

func (c sourceClient) checkUpdates(ctx context.Context, q prismRequest) (any, error) {
	stale := errors.New("Refresh this instance and check for updates again.")
	s, loader, err := updateState(q)
	if err != nil {
		return nil, err
	}
	enabled := map[string]prismToolMod{}
	for _, m := range s.mods {
		if m.Enabled {
			enabled[m.ID] = m
		}
	}
	if len(q.IDs) == 0 || len(q.IDs) > maxUpdateBatch {
		return nil, stale
	}
	seen := map[string]bool{}
	for _, id := range q.IDs {
		if _, ok := enabled[id]; !ok || seen[id] {
			return nil, stale
		}
		seen[id] = true
	}
	_, root, instance, err := openPrismInstance(q.Instance)
	if err != nil {
		return nil, err
	}
	defer root.Close()
	defer instance.Close()
	if q.Check != "" {
		if _, err := savedUpdates(q.Check, q.Instance, q.Revision); err != nil {
			return nil, err
		}
	}
	mods, _, err := openPrismMods(instance)
	if err != nil {
		return nil, err
	}
	if mods == nil {
		return nil, errPrismChanged
	}
	defer mods.Close()
	records, _ := exportRecords(mods)
	// One budget for the whole profile in stable order, however it is batched.
	ordered := slices.Clone(s.mods)
	slices.SortFunc(ordered, func(x, y prismToolMod) int { return strings.Compare(x.actual, y.actual) })
	remaining, allowed := int64(maxPrismTotal), map[string]bool{}
	for _, m := range ordered {
		if m.Enabled && m.Size > 0 && m.Size <= min(maxPrismJar, remaining) {
			remaining -= m.Size
			allowed[m.ID] = true
		}
	}
	rows, entries := map[string]updateRow{}, map[string]updateEntry{}
	hashed, curse := map[string]string{}, map[string]*installedMatch{}
	for _, id := range q.IDs {
		mod := enabled[id]
		if !allowed[id] {
			rows[id] = updateRow{State: "skipped"}
			continue
		}
		match, err := readInstalled(ctx, mods, mod, records, "local")
		if err != nil {
			return nil, err
		}
		if match.Source == "curseforge" {
			curse[id] = match
		} else {
			hashed[id] = match.sha512
		}
	}
	if len(hashed) > 0 {
		if err = modrinthUpdates(ctx, hashed, s.profile.Minecraft, loader, rows, entries); err != nil {
			return nil, err
		}
	}
	for id, match := range curse {
		if loader == "fabric" && validCurseKey(c.key) {
			if row, entry, ok := c.curseUpdate(ctx, match, s.profile.Minecraft); ok {
				rows[id], entries[id] = row, entry
				continue
			}
		}
		// Its identity still matters when resolving other mods' requirements.
		rows[id] = updateRow{State: "unchecked"}
		entries[id] = updateEntry{source: "curseforge", project: match.Project, release: match.Release}
	}
	out := []updateRow{}
	for _, id := range q.IDs {
		row, ok := rows[id]
		if !ok {
			row.State = "unknown"
		}
		row.ID = id
		if entry, ok := entries[id]; ok {
			if locked, _ := records[enabled[id].File][lockedKey].(bool); locked && entry.target != "" {
				entry.target, row.State = "", "locked"
			}
			entry.file = strings.ToLower(enabled[id].File)
			entries[id] = entry
		}
		out = append(out, row)
	}
	if _, _, err = updateState(q); err != nil {
		return nil, err
	}
	check, err := saveUpdateCheck(q.Check, q.Instance, q.Revision, q.IDs, entries)
	if err != nil {
		return nil, err
	}
	return map[string]any{"updates": out, "apply": loader == "fabric", "check": check}, nil
}

// savedUpdates returns a check's results. The map is never changed in place.
func savedUpdates(check, instance, revision string) (map[string]updateEntry, error) {
	updatesMu.Lock()
	defer updatesMu.Unlock()
	saved, ok := updateChecks[check]
	if !ok || time.Now().After(saved.expires) || saved.at != instance+"\x00"+revision {
		return nil, errUpdateExpired
	}
	return saved.entries, nil
}

// saveUpdateCheck records one batch. An empty check starts a new one.
func saveUpdateCheck(check, instance, revision string, ids []string, entries map[string]updateEntry) (string, error) {
	updatesMu.Lock()
	defer updatesMu.Unlock()
	now := time.Now()
	for old, saved := range updateChecks {
		if now.After(saved.expires) {
			delete(updateChecks, old)
		}
	}
	at := instance + "\x00" + revision
	saved, ok := updateChecks[check]
	if check == "" {
		for len(updateChecks) >= 8 {
			oldest := ""
			for id, other := range updateChecks {
				if oldest == "" || other.expires.Before(updateChecks[oldest].expires) {
					oldest = id
				}
			}
			delete(updateChecks, oldest)
		}
		check, saved = rand.Text(), updateCheck{at: at, expires: now.Add(15 * time.Minute)}
	} else if !ok || saved.at != at {
		return "", errUpdateExpired
	}
	// Build a new map so a review already reading the old one is unaffected.
	merged := map[string]updateEntry{}
	for id, entry := range saved.entries {
		merged[id] = entry
	}
	for _, id := range ids {
		delete(merged, id)
		if entry, ok := entries[id]; ok {
			merged[id] = entry
		}
	}
	saved.entries = merged
	updateChecks[check] = saved
	return check, nil
}

type updateInstalled struct{ release, file string }

type updatePin struct{ release, by string }

// resolveUpdates chooses the approved releases, then whatever they require.
// Exact pins win. Pins found along the way can change what gets chosen, and so
// what else is required, so it starts over with them until they stop changing.
func (c sourceClient) resolveUpdates(ctx context.Context, game string, selected []updateEntry, installed map[string]updateInstalled) (keys []string, chosen map[string]sourceItem, why map[string]string, held []string, pinned map[string]updatePin, err error) {
	loaded := map[string]sourceItem{}
	load := func(source, project, release string) (sourceItem, error) {
		id := source + "/" + project + "/" + release
		if item, ok := loaded[id]; ok {
			return item, nil
		}
		item, err := c.release(ctx, source, project, release, game)
		if err == nil {
			loaded[id] = item
		}
		return item, err
	}
	pins := map[string]updatePin{}
	for range 8 {
		keys, chosen, why, held = nil, map[string]sourceItem{}, map[string]string{}, nil
		found, queue, conflict := map[string]updatePin{}, []string{}, ""
		take := func(source, project, release, reason string) error {
			item, err := load(source, project, release)
			if err != nil {
				return err
			}
			key := source + "/" + project
			keys, queue = append(keys, key), append(queue, key)
			chosen[key], why[key] = item, reason
			if len(chosen) > maxUpdateItems {
				return errors.New("This needs over 50 downloads. Select fewer updates.")
			}
			return nil
		}
		takePinned := func(source, project, release, reason, title string) error {
			if take(source, project, release, reason) != nil {
				return errors.New(title + " needs a specific version of another mod that doesn’t fit Minecraft " + game + ". Deselect it.")
			}
			return nil
		}
		for _, e := range selected {
			key, release, by := e.source+"/"+e.project, e.target, ""
			if p, ok := pins[key]; ok {
				release, by = p.release, p.by
			}
			switch {
			case installed[key].release == release:
				var item sourceItem
				if item, err = load(e.source, e.project, e.target); err == nil {
					held = append(held, item.title+" stays as it is, because "+by+" needs that version.")
				}
			case release == e.target:
				err = take(e.source, e.project, release, "")
			default:
				err = takePinned(e.source, e.project, release, "Needed by "+by, by)
			}
			if err != nil {
				return
			}
		}
		for len(queue) > 0 {
			item := chosen[queue[0]]
			queue = queue[1:]
			if item.manual() {
				continue
			}
			for _, dep := range item.deps {
				other := item.source + "/" + dep.project
				old, have := installed[other]
				_, taken := chosen[other]
				if dep.release != "" {
					first, ok := found[other]
					if !ok {
						first = updatePin{dep.release, item.title}
						found[other] = first
					}
					if first.release != dep.release {
						conflict = first.by + " and " + item.title + " need different versions of the same mod. Deselect one."
					}
					release := dep.release
					if p, ok := pins[other]; ok {
						release = p.release
					}
					if !taken && (!have || old.release != release) {
						reason := "New, needed by "
						if have {
							reason = "Needed by "
						}
						if err = takePinned(item.source, dep.project, release, reason+item.title, item.title); err != nil {
							return
						}
					}
				} else if !taken && !have {
					fabricAPI := []string{"modrinth/P7dR8mSH", "curseforge/306612"}
					if slices.Contains(fabricAPI, other) && slices.ContainsFunc(fabricAPI, func(k string) bool {
						_, a := installed[k]
						_, b := chosen[k]
						_, p := pins[k]
						return a || b || p
					}) {
						continue
					}
					release := pins[other].release
					if release == "" {
						var choices []sourceItem
						if choices, err = c.releases(ctx, item.source, dep.project, game); err != nil {
							return
						}
						if n := slices.IndexFunc(choices, func(i sourceItem) bool { return i.kind == "release" }); n >= 0 {
							release = choices[n].release
						}
					}
					if release == "" {
						err = errors.New(item.title + " needs a mod with no stable release for this version. Deselect it.")
						return
					}
					if err = take(item.source, dep.project, release, "New, needed by "+item.title); err != nil {
						return
					}
				}
			}
		}
		if maps.EqualFunc(found, pins, func(x, y updatePin) bool { return x.release == y.release }) {
			if conflict != "" {
				err = errors.New(conflict)
			}
			pinned = pins
			return
		}
		pins = found
	}
	err = errors.New("These updates need conflicting versions. Select fewer of them.")
	return
}

func (c sourceClient) planUpdates(ctx context.Context, q prismRequest) (any, error) {
	entries, err := savedUpdates(q.Check, q.Instance, q.Revision)
	if err != nil {
		return nil, err
	}
	invalid := errors.New("Select 1–40 available updates.")
	if len(q.IDs) == 0 || len(q.IDs) > maxUpdateSelected {
		return nil, invalid
	}
	var selected []updateEntry
	seen := map[string]bool{}
	for _, id := range q.IDs {
		entry := entries[id]
		if entry.target == "" || seen[id] {
			return nil, invalid
		}
		seen[id] = true
		selected = append(selected, entry)
	}
	_, loader, err := updateState(q)
	if err != nil {
		return nil, err
	}
	if loader != "fabric" {
		return nil, errors.New("Making an updated copy supports Fabric instances only for now.")
	}
	s, err := inspectSources(ctx, q.Instance)
	if err != nil {
		return nil, err
	}
	records, err := updateRecords(q.Instance)
	if err != nil {
		return nil, err
	}
	// Project to the installed files that belong to it, with their release.
	owners := map[string]map[string]string{}
	own := func(project, file, release string) {
		if owners[project] == nil {
			owners[project] = map[string]string{}
		}
		owners[project][file] = release
	}
	for file, jar := range s.jars {
		if jar.project != "" {
			own(jar.project, file, jar.release)
		}
	}
	for _, entry := range entries {
		if _, ok := s.jars[entry.file]; ok {
			own(entry.source+"/"+entry.project, entry.file, entry.release)
		}
	}
	installed := map[string]updateInstalled{}
	for project, files := range owners {
		file := slices.Min(slices.Collect(maps.Keys(files)))
		installed[project] = updateInstalled{files[file], file}
	}
	keys, chosen, why, held, pinned, err := c.resolveUpdates(ctx, s.Minecraft, selected, installed)
	if err != nil {
		return nil, err
	}
	var items []sourceItem
	drop, shown, manual := map[string]bool{}, []map[string]any{}, false
	for _, key := range keys {
		item := chosen[key]
		if len(owners[key]) > 1 {
			return nil, errors.New("Two installed files belong to " + item.title + ". Update it in Prism.")
		}
		old := installed[key].file
		if locked, _ := records[s.jars[old].file][lockedKey].(bool); old != "" && locked {
			return nil, errors.New(item.title + " is locked in Prism, but these updates need to change it. Deselect the mod that needs it.")
		}
		// An exact requirement is never met by some other copy of the same mod.
		_, exact := pinned[key]
		item.reuse, item.replaces = old == "" && !exact, old
		if old != "" {
			drop[old] = true
		}
		items = append(items, item)
		manual = manual || item.manual()
		shown = append(shown, map[string]any{"title": item.title, "file": item.file, "old": s.jars[old].file, "number": item.number,
			"type": item.kind, "why": why[key], "size": item.size, "manual": item.manual()})
	}
	for _, e := range selected {
		// A stable offer must not turn into a beta between the check and this review.
		if item, ok := chosen[e.source+"/"+e.project]; ok && item.release == e.target && item.kind != e.kind {
			return nil, errUpdateExpired
		}
	}
	if len(drop) == 0 {
		if len(held) > 0 {
			return nil, errors.New(strings.Join(held, " "))
		}
		return nil, errUpdateExpired
	}
	// Everything above must describe the instance that was checked.
	if _, _, err = updateState(q); err != nil {
		return nil, err
	}
	s.reviewed = q.Revision
	message := "The copy gets your enabled mods, mod settings and game options. Worlds, resource packs, shader packs and turned-off mods stay in the original."
	if manual {
		message = "Some authors require a separate download. Deselect those, or update them from their pages."
	}
	message = strings.Join(append(held, message), " ")
	reply, err := savePlan(s.without(drop), items, message)
	if err != nil {
		return nil, err
	}
	result := reply.(map[string]any)
	result["mods"], result["message"] = shown, message
	return result, nil
}

// updateRecords reads the instance's mod records, including true and false values.
func updateRecords(id string) (map[string]map[string]any, error) {
	_, root, instance, err := openPrismInstance(id)
	if err != nil {
		return nil, err
	}
	defer root.Close()
	defer instance.Close()
	mods, _, err := openPrismMods(instance)
	if err != nil || mods == nil {
		return nil, errPrismChanged
	}
	defer mods.Close()
	return exportRecords(mods)
}

// fabricNumber reads a plain release number, ignoring build metadata. Anything
// else is left to Fabric.
func fabricNumber(text string) (parts [6]int, ok bool) {
	match := fabricVersion.FindStringSubmatch(text)
	if match == nil {
		return parts, false
	}
	for n, part := range strings.Split(match[1], ".") {
		value, err := strconv.Atoi(part)
		if err != nil {
			return parts, false
		}
		parts[n] = value
	}
	return parts, true
}

// fabricTerm and fabricRules return 1 for met, -1 for not met and 0 for unsure.
func fabricTerm(term string, actual [6]int) int {
	answer := func(met bool) int {
		if met {
			return 1
		}
		return -1
	}
	if term == "*" {
		return 1
	}
	match := fabricRule.FindStringSubmatch(term)
	if match == nil {
		return 0
	}
	op, wanted := match[1], [6]int{}
	wanted, ok := fabricNumber(match[2])
	if !ok {
		return 0
	}
	if match[3] != "" {
		if op != "" {
			return 0
		}
		length := strings.Count(match[2], ".") + 1
		return answer(slices.Equal(actual[:length], wanted[:length]))
	}
	order := slices.Compare(actual[:], wanted[:])
	switch op {
	case "~":
		return answer(order >= 0 && slices.Equal(actual[:2], wanted[:2]))
	case "^":
		return answer(order >= 0 && actual[0] == wanted[0])
	case "<":
		return answer(order < 0)
	case ">":
		return answer(order > 0)
	case "<=":
		return answer(order <= 0)
	case ">=":
		return answer(order >= 0)
	}
	return answer(order == 0)
}

// fabricRules judges a string, or an array of alternatives.
func fabricRules(raw json.RawMessage, version string) int {
	actual, ok := fabricNumber(version)
	var rules []string
	if json.Unmarshal(raw, &rules) != nil {
		var rule string
		if json.Unmarshal(raw, &rule) != nil {
			return 0
		}
		rules = []string{rule}
	}
	if !ok || len(rules) == 0 {
		return 0
	}
	best := -1
	for _, rule := range rules {
		terms := strings.Fields(rule)
		if len(terms) == 0 {
			return 0
		}
		result := 1
		for _, term := range terms {
			switch fabricTerm(term, actual) {
			case -1:
				result = -1
			case 0:
				result = min(result, 0)
			}
		}
		best = max(best, result)
	}
	return best
}

// checkFabricSet refuses definite conflicts that involve a new JAR. Fabric
// judges everything else.
func checkFabricSet(kept, added []sourceMeta, loader string) error {
	versions, fresh := map[string]string{}, map[string]bool{}
	mods := append(slices.Clone(kept), added...)
	for _, m := range mods {
		versions[m.id] = m.version
	}
	versions["fabricloader"] = loader
	for _, m := range added {
		fresh[m.id] = true
	}
	for _, m := range mods {
		for _, set := range []struct {
			rules  map[string]json.RawMessage
			broken int
		}{{m.depends, -1}, {m.breaks, 1}} {
			for _, other := range slices.Sorted(maps.Keys(set.rules)) {
				version, known := versions[other]
				if other == "minecraft" || !known || !fresh[m.id] && !fresh[other] || fabricRules(set.rules[other], version) != set.broken {
					continue
				}
				return errors.New(modText(m.id, 100) + " doesn’t work with " + modText(other, 100) + " " + modText(version, 100) +
					". Change your selection, or update these in Prism.")
			}
		}
	}
	return nil
}

// takeUpdatePlan consumes an approval. Each one works once.
func takeUpdatePlan(q prismRequest) (sourcePlan, error) {
	base, _, _ := strings.Cut(q.Name, ".")
	if q.Name != strings.TrimSpace(q.Name) || !sourceName.MatchString(q.Name) || sourceDevice.MatchString(base) {
		return sourcePlan{}, errors.New("Use 1–48 letters, numbers, spaces, plus signs, underscores or hyphens for the profile name.")
	}
	sourcePlansMu.Lock()
	defer sourcePlansMu.Unlock()
	plan, ok := sourcePlans[q.Plan]
	delete(sourcePlans, q.Plan)
	if !ok || len(plan.drop) == 0 || plan.instance != q.Instance || time.Now().After(plan.expires) {
		return sourcePlan{}, errUpdateExpired
	}
	return plan, nil
}
