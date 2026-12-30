package main

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"os"
	"regexp"
	"slices"
	"strings"

	"github.com/BurntSushi/toml"
)

// Mod metadata for each loader. JARs are read, never extracted or run. Only
// definite conflicts are refused. The loader judges everything else.

type modLoader struct {
	name  string // Also CurseForge's tag for it.
	mod   string // The ID that dependency rules use for the loader itself.
	curse string // CurseForge's modLoaderType.
}

var (
	modLoaders = map[string]modLoader{
		"fabric":   {"Fabric", "fabricloader", "4"},
		"quilt":    {"Quilt", "quilt_loader", "5"},
		"forge":    {"Forge", "forge", "1"},
		"neoforge": {"NeoForge", "neoforge", "6"},
	}
	loaderDescriptors = []string{"fabric.mod.json", "quilt.mod.json", "META-INF/mods.toml", "META-INF/neoforge.mods.toml"}
	mavenPart         = regexp.MustCompile(`^([\[(])([^\[\](),]*)(?:(,)([^\[\](),]*))?([\])])(?:,|$)`)

	errMixedLoaders = errors.New("This profile needs exactly one mod loader. Check its version page in Prism.")
	errSourceLoader = errors.New("This file has no readable descriptor for the instance’s mod loader. Check the mods in Prism.")
)

type sourceID struct{ id, version string }

// sourceRule is one requirement, or one declared conflict when breaks is set.
type sourceRule struct {
	by, mod string
	breaks  bool
	judge   func(version string) int // 1 for met, -1 for not met and 0 for unsure.
}

// sourceLoaders lists the mod formats a loader runs. An empty name means Fabric.
func sourceLoaders(loader string) []string {
	if loader == "" {
		loader = "fabric"
	}
	return updateLoaders[loader]
}

// manifestLoader names the only enabled loader in mmc-pack.json. It returns
// nothing when there is none or when several are mixed.
func manifestLoader(raw []byte) string {
	var manifest struct {
		Components []struct {
			UID      string
			Disabled bool
		}
	}
	if json.Unmarshal(raw, &manifest) != nil {
		return ""
	}
	found := ""
	for _, c := range manifest.Components {
		loader := ""
		switch c.UID {
		case "net.fabricmc.fabric-loader":
			loader = "fabric"
		case "org.quiltmc.quilt-loader":
			loader = "quilt"
		case "net.minecraftforge", "net.minecraftforge.forge":
			loader = "forge"
		case "net.neoforged", "net.neoforged.neoforge":
			loader = "neoforge"
		}
		if c.Disabled || loader == "" || loader == found {
			continue
		}
		if found != "" {
			return ""
		}
		found = loader
	}
	return found
}

// mods lists every mod the file declares. Libraries declare none.
func (m sourceMeta) mods() []sourceID {
	if m.id == "" {
		return nil
	}
	return append([]sourceID{{m.id, m.version}}, m.others...)
}

// succeeds reports whether this file still holds every mod of the one it replaces.
func (m sourceMeta) succeeds(old sourceMeta) bool {
	have, had := m.mods(), old.mods()
	return (len(have) == 0) == (len(had) == 0) && !slices.ContainsFunc(had, func(o sourceID) bool {
		return !slices.ContainsFunc(have, func(n sourceID) bool { return n.id == o.id })
	})
}

// supplies reports whether the profile already has all or some of a file's mods.
func (s sourceProfile) supplies(m sourceMeta) (all, some bool) {
	mods := m.mods()
	all = len(mods) > 0
	for _, mod := range mods {
		have := s.ids[mod.id] || s.aliases[mod.id]
		all, some = all && have, some || have
	}
	return all, some
}

// sourceEntry reads one small file from a JAR. It returns nil if there is none.
func sourceEntry(archive *zip.Reader, name string) ([]byte, error) {
	var entry *zip.File
	for _, member := range archive.File {
		if member.Name == name {
			if entry != nil {
				return nil, errSourceJar
			}
			entry = member
		}
	}
	if entry == nil {
		return nil, nil
	}
	if !entry.Mode().IsRegular() || entry.UncompressedSize64 > 1<<20 {
		return nil, errSourceJar
	}
	body, err := entry.Open()
	if err != nil {
		return nil, errSourceJar
	}
	defer body.Close()
	raw, err := io.ReadAll(io.LimitReader(body, 1<<20+1))
	if err != nil || len(raw) > 1<<20 {
		return nil, errSourceJar
	}
	return bytes.TrimPrefix(raw, []byte("\xef\xbb\xbf")), nil
}

// describe reads the descriptor that this loader would use.
func (m *sourceMeta) describe(in io.ReaderAt, size int64, loader string) error {
	bad := errSourceLoader
	if loader == "" || loader == "fabric" {
		loader, bad = "fabric", errSourceJar
	}
	archive, err := zip.NewReader(in, size)
	if err != nil {
		return bad
	}
	m.environment = "*"
	switch loader {
	case "fabric", "quilt":
		if loader == "quilt" {
			// Quilt ignores the Fabric descriptor when a file has both.
			raw, err := sourceEntry(archive, "quilt.mod.json")
			if err != nil || raw != nil && !m.describeQuilt(raw) {
				return bad
			}
			if raw != nil {
				return nil
			}
		}
		raw, err := sourceEntry(archive, "fabric.mod.json")
		if err != nil || raw == nil || !m.describeFabric(raw, loader == "quilt") {
			return bad
		}
		return nil
	case "forge", "neoforge":
		name := "META-INF/mods.toml"
		if loader == "neoforge" {
			name = "META-INF/neoforge.mods.toml"
		}
		raw, err := sourceEntry(archive, name)
		if err != nil {
			return bad
		}
		attributes := jarAttributes(archive)
		if raw != nil && !m.describeForge(raw, attributes, loader) {
			return bad
		}
		if m.id != "" {
			return nil
		}
		// Language providers and similar libraries have no mod list.
		library := slices.Contains([]string{"LIBRARY", "GAMELIBRARY", "LANGPROVIDER"}, attributes["FMLModType"])
		for _, member := range archive.File {
			if raw == nil && slices.Contains(loaderDescriptors, member.Name) {
				return bad // Made for a different loader.
			}
			library = library || member.Name == "META-INF/jarjar/metadata.json"
		}
		if library {
			return nil
		}
	}
	return bad
}

// cleanDescriptor allows the literal line breaks some working mods have in
// their descriptions.
func cleanDescriptor(raw []byte) []byte {
	for i, b := range raw {
		if b < 0x20 {
			raw[i] = ' '
		}
	}
	return raw
}

func (m *sourceMeta) describeFabric(raw []byte, aliases bool) bool {
	// Maps keep the exact key case that Fabric requires.
	var fields, depends map[string]json.RawMessage
	if json.Unmarshal(cleanDescriptor(raw), &fields) != nil || json.Unmarshal(fields["id"], &m.id) != nil || strings.TrimSpace(m.id) == "" {
		return false
	}
	if value, ok := fields["environment"]; ok && json.Unmarshal(value, &m.environment) != nil {
		return false
	}
	if !slices.Contains([]string{"*", "client", "server"}, m.environment) {
		return false
	}
	if value, ok := fields["depends"]; ok && json.Unmarshal(value, &depends) != nil {
		return false
	}
	m.minecraft = depends["minecraft"]
	// Unreadable versions and rules are left to the loader.
	_ = json.Unmarshal(fields["version"], &m.version)
	m.depends = depends
	if json.Unmarshal(fields["breaks"], &m.breaks) != nil {
		m.breaks = nil
	}
	if aliases && json.Unmarshal(fields["provides"], &m.provides) != nil {
		m.provides = nil
	}
	return true
}

// quiltMod reads a name, or an object with an ID. IDs can include a Maven group.
func quiltMod(raw json.RawMessage) (id string, fields map[string]json.RawMessage, ok bool) {
	if json.Unmarshal(raw, &id) != nil {
		if json.Unmarshal(raw, &fields) != nil || json.Unmarshal(fields["id"], &id) != nil {
			return "", nil, false
		}
	}
	if _, name, grouped := strings.Cut(id, ":"); grouped {
		id = name
	}
	return id, fields, descriptorID.MatchString(id)
}

func (m *sourceMeta) describeQuilt(raw []byte) bool {
	var root, meta, game map[string]json.RawMessage
	if json.Unmarshal(cleanDescriptor(raw), &root) != nil || json.Unmarshal(root["quilt_loader"], &meta) != nil ||
		json.Unmarshal(meta["id"], &m.id) != nil || !descriptorID.MatchString(m.id) {
		return false
	}
	_ = json.Unmarshal(meta["version"], &m.version)
	if value, ok := root["minecraft"]; ok {
		if json.Unmarshal(value, &game) != nil {
			return false
		}
		if value, ok = game["environment"]; ok && json.Unmarshal(value, &m.environment) != nil {
			return false
		}
	}
	switch m.environment {
	case "*", "client":
	case "server", "dedicated_server":
		m.environment = "server"
	default:
		return false
	}
	lists := map[string][]json.RawMessage{}
	for _, key := range []string{"provides", "depends", "breaks"} {
		var list []json.RawMessage
		if value, ok := meta[key]; ok && json.Unmarshal(value, &list) != nil {
			return false
		}
		lists[key] = list
	}
	for _, item := range lists["provides"] {
		if id, _, ok := quiltMod(item); ok {
			m.provides = append(m.provides, id)
		}
	}
	for _, key := range []string{"depends", "breaks"} {
		for _, item := range lists[key] {
			id, fields, ok := quiltMod(item)
			_, conditional := fields["unless"]
			var optional bool
			if json.Unmarshal(fields["optional"], &optional) != nil {
				optional = fields["optional"] != nil
			}
			if !ok || conditional || optional {
				continue // Alternatives and exceptions are left to Quilt.
			}
			rule := fields["versions"]
			m.rules = append(m.rules, sourceRule{m.id, id, key == "breaks", func(version string) int { return quiltRules(rule, version, 0) }})
		}
	}
	return true
}

// quiltTerm treats a bare version as unsure when it could mean "this or a later
// compatible release".
func quiltTerm(term string, actual [6]int) int {
	result := fabricTerm(term, actual)
	if match := fabricRule.FindStringSubmatch(term); result < 0 && match != nil && match[1] == "" && match[3] == "" {
		return min(0, fabricTerm("^"+term, actual))
	}
	return result
}

// quiltRules judges a string, a list of alternatives, or an "any" or "all" group.
func quiltRules(raw json.RawMessage, version string, depth int) int {
	if len(raw) == 0 {
		return 1
	}
	var rule string
	if json.Unmarshal(raw, &rule) == nil {
		if strings.TrimSpace(rule) == "*" {
			return 1
		}
		actual, ok := fabricNumber(version)
		terms := strings.Fields(rule)
		if !ok || len(terms) == 0 {
			return 0
		}
		result := 1
		for _, term := range terms {
			result = min(result, quiltTerm(term, actual))
		}
		return result
	}
	var list []json.RawMessage
	all := false
	if json.Unmarshal(raw, &list) != nil {
		var group map[string]json.RawMessage
		if json.Unmarshal(raw, &group) != nil || len(group) != 1 {
			return 0
		}
		for key, value := range group {
			if key != "any" && key != "all" || json.Unmarshal(value, &list) != nil {
				return 0
			}
			all = key == "all"
		}
	}
	if len(list) == 0 || depth >= 4 {
		return 0
	}
	result := quiltRules(list[0], version, depth+1)
	for _, item := range list[1:] {
		if next := quiltRules(item, version, depth+1); all {
			result = min(result, next)
		} else {
			result = max(result, next)
		}
	}
	return result
}

// jarAttributes reads the main section of a JAR manifest. It is only used for
// versions and library labels, so an unreadable one counts as empty.
func jarAttributes(archive *zip.Reader) map[string]string {
	values := map[string]string{}
	raw, err := sourceEntry(archive, "META-INF/MANIFEST.MF")
	if err != nil {
		return values
	}
	text := strings.NewReplacer("\r\n", "\n", "\r", "\n").Replace(string(raw))
	for _, line := range strings.Split(strings.ReplaceAll(text, "\n ", ""), "\n") {
		if line == "" {
			break
		}
		if key, value, ok := strings.Cut(line, ":"); ok {
			values[key] = strings.TrimSpace(value)
		}
	}
	return values
}

// tomlTables accepts [[name]] tables and inline arrays of tables.
func tomlTables(value any) ([]map[string]any, bool) {
	switch rows := value.(type) {
	case nil:
		return nil, true
	case []map[string]any:
		return rows, true
	case []any:
		var tables []map[string]any
		for _, row := range rows {
			table, ok := row.(map[string]any)
			if !ok {
				return nil, false
			}
			tables = append(tables, table)
		}
		return tables, true
	}
	return nil, false
}

func (m *sourceMeta) describeForge(raw []byte, attributes map[string]string, loader string) bool {
	// Limit nested structures and dotted keys as well as byte size.
	if len(raw) > 256<<10 || bytes.Count(raw, []byte("["))+bytes.Count(raw, []byte("{"))+bytes.Count(raw, []byte(".")) > 4096 {
		return false
	}
	var root map[string]any
	if toml.Unmarshal(raw, &root) != nil {
		return false
	}
	mods, ok := tomlTables(root["mods"])
	owners, valid := root["dependencies"].(map[string]any)
	if !ok || len(mods) > 128 || !valid && root["dependencies"] != nil {
		return false
	}
	seen := map[string]bool{}
	for n, mod := range mods {
		id, _ := mod["modId"].(string)
		version, _ := mod["version"].(string)
		if !descriptorID.MatchString(id) || seen[id] {
			return false
		}
		seen[id] = true
		version = strings.ReplaceAll(version, "${file.jarVersion}", attributes["Implementation-Version"])
		if strings.Contains(version, "${") {
			version = ""
		}
		if n == 0 {
			m.id, m.version = id, version
		} else {
			m.others = append(m.others, sourceID{id, version})
		}
		depends, ok := tomlTables(owners[id])
		if !ok {
			return false
		}
		for _, dep := range depends {
			other, _ := dep["modId"].(string)
			kind, _ := dep["type"].(string)
			side, _ := dep["side"].(string)
			spec, _ := dep["versionRange"].(string)
			kind = strings.ToLower(kind)
			if !descriptorID.MatchString(other) {
				return false
			}
			// Only NeoForge has conflict types. Prism always runs the client.
			if strings.EqualFold(side, "SERVER") || kind == "discouraged" || kind == "incompatible" && loader != "neoforge" {
				continue
			}
			m.rules = append(m.rules, sourceRule{id, other, kind == "incompatible", func(version string) int { return mavenRange(spec, version) }})
		}
	}
	return true
}

// mavenRange judges Forge and NeoForge ranges such as "[1.21,1.22)". A bare
// version is only a recommendation, so it is left to the loader.
func mavenRange(spec, version string) int {
	spec = strings.Join(strings.Fields(spec), "")
	if spec == "" {
		return 1
	}
	best := -1
	for spec != "" {
		part := mavenPart.FindStringSubmatch(spec)
		if part == nil {
			return 0
		}
		spec = spec[len(part[0]):]
		low, high := part[2], part[4]
		if part[3] == "" {
			if part[1] != "[" || part[5] != "]" || low == "" {
				return 0
			}
			high = low
		}
		best = max(best, min(mavenBound(version, low, part[1] == "[", 1), mavenBound(version, high, part[5] == "]", -1)))
	}
	return best
}

// mavenBound checks one end of a range. The side is 1 for the lower end and -1
// for the upper end.
func mavenBound(version, bound string, inclusive bool, side int) int {
	if bound == "" {
		return 1
	}
	actual, known := fabricNumber(version)
	limit, valid := fabricNumber(bound)
	if !known || !valid {
		return 0
	}
	order := slices.Compare(actual[:], limit[:]) * side
	switch {
	case order > 0:
		return 1
	case order < 0:
		return -1
	case strings.Contains(version+bound, "+"):
		return 0 // Maven orders build labels, which fabricNumber ignores.
	case inclusive:
		return 1
	}
	return -1
}

func (m sourceMeta) requirements() []sourceRule {
	rules := slices.Clone(m.rules)
	for _, set := range []struct {
		rules  map[string]json.RawMessage
		breaks bool
	}{{m.depends, false}, {m.breaks, true}} {
		for _, other := range slices.Sorted(maps.Keys(set.rules)) {
			if other == "minecraft" {
				continue // checkSourceVersion covers this for Fabric files.
			}
			raw := set.rules[other]
			rules = append(rules, sourceRule{m.id, other, set.breaks, func(version string) int { return fabricRules(raw, version) }})
		}
	}
	return rules
}

// checkModSet refuses definite conflicts that involve a new JAR. The loader
// judges everything else.
func checkModSet(kept, added []sourceMeta, loader, game string) error {
	family, number, _ := strings.Cut(loader, " ")
	owners, versions, fresh := map[string]int{}, map[string]string{}, map[string]bool{}
	twice := func(id string) error {
		return errors.New("Two files would provide " + modText(id, 100) + ". Change your selection, or update these in Prism.")
	}
	mods := append(slices.Clone(kept), added...)
	for n, m := range mods {
		for _, mod := range m.mods() {
			if _, taken := owners[mod.id]; taken && n >= len(kept) {
				return twice(mod.id)
			}
			owners[mod.id], versions[mod.id] = n, mod.version
			if n >= len(kept) {
				fresh[mod.id] = true
			}
		}
	}
	for n, m := range mods {
		for _, alias := range m.provides {
			if other, taken := owners[alias]; taken && other != n && max(n, other) >= len(kept) {
				return twice(alias)
			}
		}
	}
	versions["minecraft"] = game
	versions[modLoaders[strings.ToLower(family)].mod] = number
	for _, m := range mods {
		for _, rule := range m.requirements() {
			version, known := versions[rule.mod]
			broken := -1
			if rule.breaks {
				broken = 1
			}
			if !known || !fresh[rule.by] && !fresh[rule.mod] || rule.judge(version) != broken {
				continue
			}
			name := modText(rule.mod, 100)
			if name == "minecraft" {
				name = "Minecraft"
			}
			return errors.New(modText(rule.by, 100) + " doesn’t work with " + strings.TrimSpace(name+" "+modText(version, 100)) +
				". Change your selection, or update these in Prism.")
		}
	}
	return nil
}

// extendPrismLoader adds verified files to an unpublished Quilt, Forge or
// NeoForge copy, then checks the finished set.
func extendPrismLoader(ctx context.Context, target *os.Root, s prismState, extras map[string][]byte) error {
	loader := manifestLoader(s.manifest)
	read := func(name string) (sourceMeta, error) {
		var m sourceMeta
		if ctx.Err() != nil {
			return m, errors.New("This took too long and was cancelled.")
		}
		f, size, _, err := openPrismToken(target, name, maxPrismJar)
		if err != nil {
			return m, err
		}
		defer f.Close()
		if err = m.describe(f, size, loader); err != nil {
			return m, fmt.Errorf("%s: %w", modText(name, 160), err)
		}
		return m, nil
	}
	var kept, added []sourceMeta
	for _, row := range s.mods {
		if !row.Enabled {
			continue
		}
		meta, err := read(row.File)
		if err != nil {
			return err
		}
		kept = append(kept, meta)
	}
	for _, key := range slices.Sorted(maps.Keys(extras)) {
		if err := writePrismBytes(ctx, target, key, extras[key]); err != nil {
			return err
		}
		if strings.HasPrefix(key, ".index/") {
			continue
		}
		meta, err := read(key)
		if err != nil {
			return err
		}
		if err = checkSourceVersion(meta.minecraft, s.profile.Minecraft); err != nil {
			return err
		}
		added = append(added, meta)
	}
	return checkModSet(kept, added, s.profile.Loader, s.profile.Minecraft)
}
