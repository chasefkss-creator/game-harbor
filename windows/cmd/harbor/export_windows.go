package main

import (
	"archive/zip"
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha1"
	"crypto/sha256"
	"crypto/sha512"
	_ "embed"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"gameharbor/windows/internal/minecraft"
	"io"
	"io/fs"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"
	"unicode"
	"unicode/utf8"
	"unsafe"
)

//go:embed export.js
var exportJS string

const (
	maxExportMods  = 500
	maxExportTotal = 1536 << 20
	maxExportFile  = 1 << 20 // Pack Helper's limit for GH2 files.
	exportCache    = "mod-cache"
	exportOptimize = "1KVo5zza" // Fabulously Optimized on Modrinth.
)

// exportLocalMods permits server packs with mods that have no Modrinth link.
// Using an explicit content ID keeps local mods distinct from invalid downloads.
var exportLocalMods = true

var (
	exportName   = regexp.MustCompile(`^[a-zA-Z0-9_+@() .\[\],!~-]{1,156}\.jar$`)
	exportPart   = regexp.MustCompile(`^[a-zA-Z0-9_+@() .\[\],!~&'§-]{1,160}$`)
	exportDevice = regexp.MustCompile(`(?i)^(?:CON|PRN|AUX|NUL|COM[1-9]|LPT[1-9])$`)
	exportLink   = regexp.MustCompile(`^https://cdn\.modrinth\.com/data/([a-zA-Z0-9]{8})/versions/([a-zA-Z0-9]{8}|[0-9]{1,10}(?:[.][0-9]{1,10}){1,6}(?:(?:[+]|%2[Bb])[0-9]{1,10}(?:[.][0-9]{1,10}){0,6})?)/([^/?#\\]+)$`)
	exportCDN    = regexp.MustCompile(`^/data/[A-Za-z0-9]{8}/versions/(?:[A-Za-z0-9]{8}|[0-9]{1,10}(?:[.][0-9]{1,10}){1,6}(?:[+][0-9]{1,10}(?:[.][0-9]{1,10}){0,6})?)/[^/]+$`)
	exportSlug   = regexp.MustCompile(`^[a-z0-9-]{1,100}$`)
	exportSHA1   = regexp.MustCompile(`^[0-9a-fA-F]{40}$`)
	exportSHA512 = regexp.MustCompile(`^[0-9a-fA-F]{128}$`)
	exportGame   = regexp.MustCompile(`^(?:1\.20\.[56]|1\.21(?:\.[1-9][0-9]?)?|26\.[1-9][0-9]?(?:\.[1-9][0-9]?)?)$`)
	exportLoader = regexp.MustCompile(`^0\.[0-9]{1,3}\.[0-9]{1,3}$`)

	errExportChanged = errors.New("The Prism profile changed. Review the mods again before sharing.")
	errExportSlow    = errors.New("The check took too long. Try again.")

	exportLock      sync.Mutex
	exportDownloads = downloadsFolder // Tests replace this.
)

type exportRequest struct {
	Instance, Revision, Job string
	Sides                   map[string]string
}

type exportSource struct {
	URL           string
	Project, File int64
	Slug          string
}

type exportMod struct {
	File      string `json:"file"`
	Name      string `json:"name"`
	Version   string `json:"version"`
	Enabled   bool   `json:"enabled"`
	Side      string `json:"side"`
	Fixed     bool   `json:"fixed"`
	Shared    bool   `json:"shared"` // Added to both sides for another mod.
	Available bool   `json:"available"`
	Size      int64  `json:"size"`

	id, sha1, sha512 string
	depends, aliases []string
	source           exportSource
}

type exportProfile struct {
	ID        string       `json:"id"`
	Name      string       `json:"name"`
	Minecraft string       `json:"minecraft"`
	Loader    string       `json:"loader"`
	Revision  string       `json:"revision"`
	Published bool         `json:"published"` // Prism installed this from Modrinth.
	Problem   string       `json:"problem"`
	Mods      []*exportMod `json:"mods"`

	project, release string
}

type exportResult struct {
	Path       string          `json:"path"`
	File       string          `json:"file"`
	Code       string          `json:"code"`
	Message    string          `json:"message"`
	Missing    []string        `json:"missing"`
	ClientMods int             `json:"clientMods"`
	ServerMods int             `json:"serverMods"`
	LocalMods  int             `json:"localMods"`
	Pack       *minecraft.Pack `json:"pack,omitempty"`
	Index      int             `json:"index"`
}

func (a *app) exportPack(op, raw string) (any, error) {
	var q exportRequest
	if len(raw) > 256<<10 || json.Unmarshal([]byte(raw), &q) != nil {
		return nil, errors.New("Check your pack selection and try again.")
	}
	switch op {
	case "profiles":
		return startModJob(20*time.Second, func(context.Context) (any, error) { return prismProfiles() })
	case "poll":
		value, err := a.pollModJob(q.Job)
		// Like mods, a.packs only changes here on the window thread.
		if result, ok := value.(*exportResult); ok && result.Pack != nil {
			result.Index = a.packIndex(*result.Pack)
		}
		return value, err
	case "inspect":
		return startModJob(5*time.Minute, func(ctx context.Context) (any, error) { return inspectExport(ctx, q.Instance, nil) })
	case "published":
		return startModJob(8*time.Minute, func(ctx context.Context) (any, error) {
			p, err := inspectExport(ctx, q.Instance, nil)
			if err != nil {
				return nil, err
			}
			if p.Revision != q.Revision {
				return nil, errExportChanged
			}
			return publishedExport(ctx, p)
		})
	case "export", "prepare":
		home := a.home
		return startModJob(15*time.Minute, func(ctx context.Context) (any, error) {
			return buildExport(ctx, home, q, op == "prepare")
		})
	}
	return nil, errors.New("Unsupported pack action.")
}

func exportDeviceName(name string) bool {
	stem, _, _ := strings.Cut(name, ".")
	return exportDevice.MatchString(strings.TrimRight(stem, " "))
}

func exportSafe(name string) bool {
	return exportName.MatchString(name) && name[0] != ' ' && name[0] != '.' && !exportDeviceName(name)
}

// parsePrismMetadata reads the flat subset of TOML that Prism and Harbor write
// in .pw.toml files. Keys include their table. Lists and inline tables are
// skipped. Anything ambiguous is an error, so the mod is treated as local.
func parsePrismMetadata(raw []byte) (map[string]any, error) {
	bad := errors.New("Unsupported Prism metadata.")
	if !utf8.Valid(raw) {
		return nil, bad
	}
	values, tables := map[string]any{}, map[string]bool{}
	table, skipping := "", false
	for i, line := range strings.Split(string(raw), "\n") {
		line = strings.TrimSpace(line)
		if skipping {
			skipping = !strings.HasSuffix(line, "]")
			continue
		}
		if line == "" || line[0] == '#' {
			continue
		}
		if strings.HasPrefix(line, "[[") {
			table = fmt.Sprintf("#%d.", i)
			continue
		}
		if line[0] == '[' {
			name, rest, ok := strings.Cut(line[1:], "]")
			name, rest = strings.TrimSpace(name), strings.TrimSpace(rest)
			if !ok || tables[name] || (rest != "" && rest[0] != '#') {
				return nil, bad
			}
			tables[name] = true
			table = name + "."
			continue
		}
		key, text, ok := strings.Cut(line, "=")
		key, text = table+strings.Trim(strings.TrimSpace(key), `"'`), strings.TrimSpace(text)
		if _, seen := values[key]; !ok || seen || text == "" || strings.HasPrefix(text, `"""`) || strings.HasPrefix(text, "'''") {
			return nil, bad
		}
		var value any
		rest := ""
		switch text[0] {
		case '\'':
			var found bool
			if value, rest, found = strings.Cut(text[1:], "'"); !found {
				return nil, bad
			}
		case '"':
			quoted, err := strconv.QuotedPrefix(text)
			if err != nil {
				return nil, bad
			}
			if value, err = strconv.Unquote(quoted); err != nil {
				return nil, bad
			}
			rest = text[len(quoted):]
		case '[':
			skipping = !strings.HasSuffix(text, "]")
		case '{':
		default:
			word, _, _ := strings.Cut(text, "#")
			word = strings.TrimSpace(word)
			if n, err := strconv.ParseInt(word, 10, 64); err == nil {
				value = n
			} else if word == "true" || word == "false" {
				value = word == "true"
			}
		}
		if rest = strings.TrimSpace(rest); rest != "" && rest[0] != '#' {
			return nil, bad
		}
		values[key] = value
	}
	return values, nil
}

// exportRecords maps JAR names to Prism metadata. Ambiguous or unreadable
// records are never used as a download source.
func exportRecords(mods *os.Root) (map[string]map[string]any, error) {
	records := map[string]map[string]any{}
	if info, err := mods.Lstat(".index"); err != nil || !info.IsDir() {
		return records, nil
	}
	folder, err := mods.OpenRoot(".index")
	if err != nil {
		return records, nil
	}
	defer folder.Close()
	entries, err := fs.ReadDir(folder.FS(), ".")
	if err != nil {
		return records, nil
	}
	if len(entries) > 2048 {
		return nil, errors.New("This profile has too many Prism metadata files.")
	}
	for _, entry := range entries {
		slug, ok := strings.CutSuffix(entry.Name(), ".pw.toml")
		if !ok {
			continue
		}
		raw, err := readPrism(folder, entry.Name(), 64<<10)
		if err != nil {
			continue
		}
		record, err := parsePrismMetadata(raw)
		if err != nil {
			continue
		}
		file, _ := record["filename"].(string)
		if !exportSafe(file) {
			continue
		}
		if _, seen := records[file]; seen {
			records[file] = nil
			continue
		}
		record["#slug"] = slug
		records[file] = record
	}
	return records, nil
}

func exportEscape(name string) string {
	var out strings.Builder
	for _, c := range []byte(name) {
		if c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || c == '_' || c == '.' || c == '-' {
			out.WriteByte(c)
		} else {
			fmt.Fprintf(&out, "%%%02X", c)
		}
	}
	return out.String()
}

// Prism identifies a release by ID, even if its old CDN URL uses the
// author's version string. Never infer that ID just from a filename.
func exactModrinthLink(link, project, release, number string) []string {
	m := exportLink.FindStringSubmatch(link)
	if m == nil || m[1] != project || !modrinthID.MatchString(release) {
		return nil
	}
	if m[2] != release {
		v, err := url.PathUnescape(m[2])
		if err != nil || modrinthID.MatchString(m[2]) || v != number {
			return nil
		}
	}
	return m
}

// exportOrigin accepts a record only when it identifies the exact local bytes.
func exportOrigin(record map[string]any, sha1Hash, sha512Hash string) (exportSource, bool) {
	text := func(key string) string { s, _ := record[key].(string); return s }
	number := func(key string) int64 { n, _ := record[key].(int64); return n }
	format, hash := text("download.hash-format"), strings.ToLower(text("download.hash"))
	if !(format == "sha512" && hash == sha512Hash) && !(format == "sha1" && hash == sha1Hash) {
		return exportSource{}, false
	}
	switch mode := text("download.mode"); {
	case mode == "metadata:curseforge":
		s := exportSource{Project: number("update.curseforge.project-id"), File: number("update.curseforge.file-id")}
		if s.Project <= 0 || s.File <= 0 || s.Project >= 1<<31 || s.File >= 1<<31 {
			return exportSource{}, false
		}
		slug, set := record["update.curseforge.slug"].(string)
		if !set {
			slug = text("#slug")
		}
		if exportSlug.MatchString(slug) {
			s.Slug = slug
		}
		return s, true
	case mode == "url" && format == "sha512":
		m := exactModrinthLink(text("download.url"), text("update.modrinth.mod-id"), text("update.modrinth.version"), text("x-prismlauncher-version-number"))
		if m == nil {
			return exportSource{}, false
		}
		leaf, err := url.PathUnescape(m[3])
		if err != nil || !exportSafe(leaf) {
			return exportSource{}, false
		}
		return exportSource{URL: "https://cdn.modrinth.com/data/" + m[1] + "/versions/" + m[2] + "/" + exportEscape(leaf)}, true
	}
	return exportSource{}, false
}

// openExportProfile never follows a linked profile or mods folder. The mods
// root is nil if the profile has none. Close both roots.
func openExportProfile(id string) (instance, mods *os.Root, err error) {
	if id == "" || len(id) > 255 || strings.HasPrefix(id, ".") || strings.ContainsAny(id, "/\\:") ||
		strings.ContainsFunc(id, func(r rune) bool { return !unicode.IsPrint(r) }) {
		return nil, nil, errors.New("Choose a Prism profile from the list.")
	}
	missing := errors.New("This Prism profile is unavailable. Refresh the list.")
	dir, err := prismInstances()
	if err != nil {
		return nil, nil, err
	}
	root, err := os.OpenRoot(dir)
	if err != nil {
		return nil, nil, missing
	}
	defer root.Close()
	if info, err := root.Lstat(id); err != nil || !info.IsDir() {
		return nil, nil, missing
	}
	if instance, err = root.OpenRoot(id); err != nil {
		return nil, nil, missing
	}
	game := "minecraft"
	if _, err := instance.Lstat(game); errors.Is(err, fs.ErrNotExist) {
		game = ".minecraft"
	}
	for _, path := range []string{game, game + "/mods"} {
		info, err := instance.Lstat(path)
		if errors.Is(err, fs.ErrNotExist) {
			return instance, nil, nil
		}
		if err != nil || !info.IsDir() {
			instance.Close()
			return nil, nil, errors.New("This profile’s mods folder is a link or is unreadable.")
		}
	}
	if mods, err = instance.OpenRoot(game + "/mods"); err != nil {
		instance.Close()
		return nil, nil, missing
	}
	return instance, mods, nil
}

// exportVersions accepts only plain Minecraft with Fabric. Other components
// can't be described in a shared pack.
func exportVersions(raw []byte) (game, loader string, err error) {
	bad := errors.New("Choose a Fabric profile for Minecraft 1.20.5–1.21.x or 26.x with no other loaders or custom components.")
	var manifest struct {
		FormatVersion *int
		Components    []struct {
			UID, Version string
			Disabled     bool
		}
	}
	if json.Unmarshal(raw, &manifest) != nil || (manifest.FormatVersion != nil && *manifest.FormatVersion != 1) {
		return "", "", bad
	}
	found := map[string]string{}
	for _, c := range manifest.Components {
		_, seen := found[c.UID]
		if seen || c.Disabled || !slices.Contains([]string{"net.minecraft", "net.fabricmc.fabric-loader", "net.fabricmc.intermediary", "org.lwjgl3", "org.lwjgl"}, c.UID) {
			return "", "", bad
		}
		found[c.UID] = c.Version
	}
	game, loader = found["net.minecraft"], found["net.fabricmc.fabric-loader"]
	mapping, mapped := found["net.fabricmc.intermediary"]
	if !exportGame.MatchString(game) || !exportLoader.MatchString(loader) || (mapped && mapping != game) {
		return "", "", bad
	}
	return game, loader, nil
}

func readExportMod(mods *os.Root, row *exportMod, record map[string]any, optimized bool) error {
	f, size, err := openPrism(mods, row.File, maxPrismJar)
	if err != nil {
		return errors.New(row.File + " is a link, is unreadable or exceeds 256 MB.")
	}
	defer f.Close()
	before, err := f.Stat()
	if err != nil || size == 0 {
		return errors.New(row.File + " is empty or unreadable.")
	}
	short, long := sha1.New(), sha512.New()
	n, err := io.Copy(io.MultiWriter(short, long), io.LimitReader(f, size+1))
	if err != nil {
		return errors.New("Could not read " + row.File + ".")
	}
	var described prismMod
	if err := describeMod(mods, &described, row.File); err != nil {
		return fmt.Errorf("%s: %w", row.File, err)
	}
	after, err := mods.Lstat(row.File)
	if err != nil || n != size || !os.SameFile(before, after) || after.Size() != size || !after.ModTime().Equal(before.ModTime()) {
		return errExportChanged
	}
	row.Size, row.Version, row.id = size, described.Version, described.ID
	if row.Name = described.Name; row.Name == "" {
		row.Name = described.ID
	}
	row.depends, row.aliases = described.depends, described.aliases
	row.sha1, row.sha512 = hex.EncodeToString(short.Sum(nil)), hex.EncodeToString(long.Sum(nil))
	source, matched := exportOrigin(record, row.sha1, row.sha512)
	row.source, row.Available = source, source.URL != ""

	hint := ""
	if matched {
		hint, _ = record["side"].(string)
	}
	locked, _ := record["x-prismlauncher-lock-update"].(bool)
	// A client mod never goes to a dedicated server, even by override.
	switch {
	case described.Side == "Server only" && hint == "client":
		return errors.New(row.File + " is a server mod with client metadata. Check its source in Prism.")
	case described.Side == "Client only" || hint == "client":
		row.Side, row.Fixed = "client", true
	case described.Side == "Server only":
		row.Side, row.Fixed = "server", true
	case matched && !(optimized && locked) && (hint == "server" || hint == "both"):
		row.Side = hint
	default:
		// Unknown mods reach the server only when chosen or required.
		row.Side = "client"
	}
	return nil
}

// inspectExport reads and hashes every enabled mod. It never runs, extracts or
// changes one, and never contacts a service.
func inspectExport(ctx context.Context, id string, sides map[string]string) (*exportProfile, error) {
	instance, mods, err := openExportProfile(id)
	if err != nil {
		return nil, err
	}
	defer instance.Close()
	unreadable := errors.New("Could not read this profile’s settings. Open it in Prism and try again.")
	cfg, err := readPrism(instance, "instance.cfg", 1<<20)
	if err != nil {
		return nil, unreadable
	}
	raw, err := readPrism(instance, "mmc-pack.json", 2<<20)
	if err != nil {
		return nil, unreadable
	}
	p := &exportProfile{ID: id, Name: modText(prismSetting(cfg, "name"), 100), Mods: []*exportMod{}}
	if p.Name == "" {
		p.Name = id
	}
	if p.Minecraft, p.Loader, err = exportVersions(raw); err != nil {
		return nil, err
	}
	p.project, p.release = prismSetting(cfg, "ManagedPackID"), prismSetting(cfg, "ManagedPackVersionID")
	fromModrinth := prismSetting(cfg, "ManagedPackType") == "modrinth"
	p.Published = fromModrinth && prismSetting(cfg, "ManagedPack") == "true" && modrinthID.MatchString(p.project) && modrinthID.MatchString(p.release)

	enabled := map[string]*exportMod{}
	if mods != nil {
		defer mods.Close()
		records, err := exportRecords(mods)
		if err != nil {
			return nil, err
		}
		entries, err := fs.ReadDir(mods.FS(), ".")
		if err != nil {
			return nil, errors.New("Could not read this profile’s mods folder.")
		}
		var total int64
		for _, entry := range entries {
			name, disabled := strings.CutSuffix(entry.Name(), ".disabled")
			if entry.IsDir() || !strings.HasSuffix(strings.ToLower(name), ".jar") {
				continue
			}
			if ctx.Err() != nil {
				return nil, errExportSlow
			}
			if len(p.Mods) == maxPrismMods {
				return nil, errors.New("This profile has over 1,000 mods. Use a smaller profile.")
			}
			row := &exportMod{File: name, Name: name, Enabled: !disabled, Side: "client", Fixed: true}
			p.Mods = append(p.Mods, row)
			if disabled {
				continue
			}
			if !exportSafe(name) {
				return nil, errors.New("Rename " + modText(name, 160) + " with plain letters, numbers and a lowercase .jar ending before sharing.")
			}
			row.Fixed = false
			if err := readExportMod(mods, row, records[name], fromModrinth && p.project == exportOptimize); err != nil {
				return nil, err
			}
			enabled[name] = row
			if total += row.Size; len(enabled) > maxExportMods || total > maxExportTotal {
				return nil, errors.New("Share up to 500 enabled mods and 1.5 GB in total.")
			}
		}
	}

	// The fingerprint covers contents and sources, before any side choices. It
	// stays on this PC and is never part of the exported file.
	snapshot := []any{id, p.Minecraft, p.Loader, p.project, p.release, p.Published}
	for _, m := range p.Mods {
		snapshot = append(snapshot, []any{m.File, m.Enabled, m.sha512, m.Side, m.Fixed, m.source})
	}
	encoded, err := json.Marshal(snapshot)
	if err != nil {
		return nil, err
	}
	sum := sha256.Sum256(encoded)
	p.Revision = hex.EncodeToString(sum[:])

	for file, side := range sides {
		row := enabled[file]
		if row == nil {
			return nil, errExportChanged
		}
		if side != "client" && side != "server" && side != "both" {
			return nil, errors.New("Choose players, server or both for each mod.")
		}
		if row.Fixed && row.Side != side {
			return nil, errors.New(file + " only works on its original side.")
		}
		row.Side = side
	}
	p.assign(sides)
	return p, nil
}

// assign checks for duplicates and adds required libraries to the side that
// needs them.
func (p *exportProfile) assign(sides map[string]string) {
	providers, seen := map[string]*exportMod{}, map[string]*exportMod{}
	var rows []*exportMod
	for _, row := range p.Mods {
		if !row.Enabled {
			continue
		}
		rows = append(rows, row)
		for _, key := range []string{"id:" + row.id, "file:" + strings.ToLower(row.File), "hash:" + row.sha512} {
			if other := seen[key]; other != nil && p.Problem == "" {
				p.Problem = row.File + " and " + other.File + " are copies of the same mod. Turn one off in Prism."
			}
			seen[key] = row
		}
		providers[row.id] = row
	}
	// Real IDs take precedence over aliases. Shared aliases are not duplicates.
	for _, row := range rows {
		for _, alias := range row.aliases {
			if strings.TrimSpace(alias) != "" && providers[alias] == nil {
				providers[alias] = row
			}
		}
	}
	for _, side := range []string{"client", "server"} {
		var queue []*exportMod
		for _, row := range rows {
			if row.Side == side || row.Side == "both" {
				queue = append(queue, row)
			}
		}
		for i := 0; i < len(queue); i++ {
			for _, name := range queue[i].depends {
				dep := providers[name]
				if dep == nil && strings.HasPrefix(name, "fabric-") {
					dep = providers["fabric-api"] // It bundles the fabric-* libraries.
				}
				if dep == nil || dep.Side == side || dep.Side == "both" {
					continue // Built-in and bundled libraries have no row.
				}
				if _, chosen := sides[dep.File]; chosen || dep.Fixed {
					if p.Problem == "" {
						where := map[string]string{"client": "players’ PCs", "server": "server"}[side]
						p.Problem = queue[i].File + " needs " + dep.File + " on the " + where + ". Review where they run."
					}
					continue
				}
				dep.Side, dep.Shared = "both", true
				queue = append(queue, dep)
			}
		}
	}
}

type exportHashes struct {
	SHA1   string `json:"sha1"`
	SHA512 string `json:"sha512"`
}

type exportFile struct {
	Path      string            `json:"path"`
	Hashes    exportHashes      `json:"hashes"`
	Env       map[string]string `json:"env,omitempty"`
	Size      int64             `json:"fileSize"`
	Downloads []string          `json:"downloads"`
}

type exportIndex struct {
	Format       int               `json:"formatVersion"`
	Game         string            `json:"game"`
	Name         string            `json:"name"`
	Version      string            `json:"versionId"`
	Dependencies map[string]string `json:"dependencies"`
	Files        []exportFile      `json:"files"`
}

// The names match game-harbor.missing.json from the Linux host.
type exportMissing struct {
	Name         string `json:"name"`
	Side         string `json:"side"`
	Size         int64  `json:"size"`
	SHA512       string `json:"sha512"`
	CurseProject int64  `json:"curseProject,omitempty"`
	CurseFile    int64  `json:"curseFile,omitempty"`
	CurseSlug    string `json:"curseSlug,omitempty"`
}

// archive contains references only. It has no JARs, profile name or settings.
func (p *exportProfile) archive() ([]byte, []exportMissing, error) {
	files, missing := []exportFile{}, []exportMissing{}
	for _, m := range p.Mods {
		if !m.Enabled {
			continue
		}
		if !m.Available {
			missing = append(missing, exportMissing{m.File, m.Side, m.Size, m.sha512, m.source.Project, m.source.File, m.source.Slug})
			continue
		}
		env := map[string]string{"client": "unsupported", "server": "unsupported"}
		for side := range env {
			if m.Side == side || m.Side == "both" {
				env[side] = "required"
			}
		}
		files = append(files, exportFile{"mods/" + m.File, exportHashes{m.sha1, m.sha512}, env, m.Size, []string{m.source.URL}})
	}
	if len(files)+len(missing) == 0 {
		return nil, nil, errors.New("Turn on at least one mod in Prism to make a pack.")
	}
	deps := map[string]string{"minecraft": p.Minecraft, "fabric-loader": p.Loader}
	version, err := json.Marshal([]any{deps, files, missing})
	if err != nil {
		return nil, nil, err
	}
	sum := sha256.Sum256(version)
	var out bytes.Buffer
	z := zip.NewWriter(&out)
	add := func(name string, value any) error {
		data, err := json.Marshal(value)
		if err != nil {
			return err
		}
		// No timestamp, so the same mods always produce the same code.
		w, err := z.CreateHeader(&zip.FileHeader{Name: name, Method: zip.Deflate})
		if err != nil {
			return err
		}
		_, err = w.Write(data)
		return err
	}
	err = add("modrinth.index.json", exportIndex{1, "minecraft", "Game Harbor", hex.EncodeToString(sum[:])[:16], deps, files})
	if err == nil && len(missing) > 0 {
		err = add("game-harbor.missing.json", missing)
	}
	if err = errors.Join(err, z.Close()); err != nil {
		return nil, nil, err
	}
	if out.Len() > maxExportFile {
		return nil, nil, errors.New("This pack has too many mod references to share.")
	}
	return out.Bytes(), missing, nil
}

func buildExport(ctx context.Context, home string, q exportRequest, prepare bool) (*exportResult, error) {
	if !exportLock.TryLock() {
		return nil, errors.New("Another pack is already being checked.")
	}
	defer exportLock.Unlock()
	p, err := inspectExport(ctx, q.Instance, q.Sides)
	if err != nil {
		return nil, err
	}
	if p.Revision != q.Revision {
		return nil, errExportChanged
	}
	if p.Problem != "" {
		return nil, errors.New(p.Problem)
	}
	data, missing, err := p.archive()
	if err != nil {
		return nil, err
	}
	digest := sha512.Sum512(data)
	code := hex.EncodeToString(digest[:])
	result := &exportResult{Code: "GH2." + code, Missing: []string{}}
	for _, m := range p.Mods {
		if m.Enabled && m.Side != "server" {
			result.ClientMods++
		}
		if m.Enabled && m.Side != "client" {
			result.ServerMods++
		}
	}
	for _, m := range missing {
		if m.Side != "server" {
			result.Missing = append(result.Missing, m.Name)
		}
	}
	if prepare {
		pack, local, err := p.serverPack(code[:8])
		if err != nil {
			return nil, err
		}
		if len(local) > 0 {
			if err := stageExport(ctx, home, p.ID, local); err != nil {
				return nil, err
			}
		}
		result.Pack, result.LocalMods = &pack, len(local)
	}
	again, err := inspectExport(ctx, q.Instance, nil)
	if err != nil {
		return nil, err
	}
	if again.Revision != q.Revision {
		return nil, errExportChanged
	}
	folder, err := exportDownloads()
	if err != nil {
		return nil, errors.New("Could not find your Downloads folder.")
	}
	if result.Path, err = saveExport(folder, "Game-Harbor-"+p.Minecraft+"-"+code[:12], data); err != nil {
		return nil, err
	}
	result.File = filepath.Base(result.Path)
	result.Message = exportMessage(p, result.Code, len(result.Missing) > 0)
	return result, nil
}

// exportMessage uses the Linux host's wording. Pack Helper finds the code in
// the pasted text, so the message must contain exactly one.
func exportMessage(p *exportProfile, code string, missing bool) string {
	lines := []string{"Let’s play Minecraft Java " + p.Minecraft + " with Fabric " + p.Loader + "."}
	if strings.HasPrefix(code, "GH2.") {
		lines = append(lines, "Paste this message into Game Harbor Pack Helper and select the attached .mrpack.", code)
	} else {
		lines = append(lines, "Paste this message into Game Harbor Pack Helper and choose Download and check pack.", code)
	}
	if missing {
		lines = append(lines, "If prompted, get the exact JARs from their authors and select them in Pack Helper.")
	}
	return strings.Join(append(lines, "Review the pack before importing into Prism. I’ll send the game address separately."), "\n")
}

// serverPack returns the pack and any mods that must be staged from this PC.
func (p *exportProfile) serverPack(label string) (minecraft.Pack, []*exportMod, error) {
	if _, ok := minecraft.FindRelease(p.Minecraft); !ok {
		return minecraft.Pack{}, nil, errors.New("This build can’t host Minecraft " + p.Minecraft + ". You can still save the pack for friends.")
	}
	pack := minecraft.Pack{Name: "Custom pack · " + label, Game: p.Minecraft}
	var local []*exportMod
	var names []string
	for _, m := range p.Mods {
		if !m.Enabled || m.Side == "client" {
			continue
		}
		pack.Loader = p.Loader // Client-only packs use a plain Minecraft server.
		source := m.source.URL
		if !m.Available {
			source = "harbor-local:" + m.sha512
		}
		pack.Mods = append(pack.Mods, minecraft.Mod{URL: source, SHA512: m.sha512, Size: m.Size})
		if !m.Available {
			local = append(local, m)
			names = append(names, m.File)
		}
	}
	if len(local) > 0 && !exportLocalMods {
		more := ""
		if len(names) > 5 {
			more = fmt.Sprintf(" and %d more", len(names)-5)
			names = names[:5]
		}
		return minecraft.Pack{}, nil, errors.New("This build can only host server mods with a verified Modrinth source. Reinstall these from Modrinth in Prism, or set them to Players if the server doesn’t need them: " + strings.Join(names, ", ") + more + ".")
	}
	return pack, local, nil
}

func exportMatches(root *os.Root, name string, m *exportMod) bool {
	f, size, err := openPrism(root, name, maxPrismJar)
	if err != nil {
		return false
	}
	defer f.Close()
	sum := sha512.New()
	n, err := io.Copy(sum, io.LimitReader(f, size+1))
	return err == nil && n == m.Size && hex.EncodeToString(sum.Sum(nil)) == m.sha512
}

// stageExport copies verified server mods to Harbor's data folder. Files are
// named by hash and only appear under that name once complete.
func stageExport(ctx context.Context, home, id string, mods []*exportMod) error {
	failed := errors.New("Could not store the server mods. Check disk space and the Game Harbor data folder.")
	root, err := os.OpenRoot(home)
	if err != nil {
		return failed
	}
	defer root.Close()
	if err = root.Mkdir(exportCache, 0700); err != nil && !errors.Is(err, fs.ErrExist) {
		return failed
	}
	if info, err := root.Lstat(exportCache); err != nil || !info.IsDir() {
		return failed
	}
	cache, err := root.OpenRoot(exportCache)
	if err != nil {
		return failed
	}
	defer cache.Close()
	instance, folder, err := openExportProfile(id)
	if err != nil {
		return err
	}
	defer instance.Close()
	if folder == nil {
		return errExportChanged
	}
	defer folder.Close()
	for _, m := range mods {
		if ctx.Err() != nil {
			return errExportSlow
		}
		name := m.sha512 + ".jar"
		if exportMatches(cache, name, m) {
			continue
		}
		part := "." + rand.Text() + ".part"
		if err := copyExport(folder, cache, part, m); err != nil {
			cache.Remove(part)
			if errors.Is(err, errExportChanged) {
				return err
			}
			return failed
		}
		// Only a damaged cache entry can already have this name.
		if err := cache.Remove(name); err != nil && !errors.Is(err, fs.ErrNotExist) {
			cache.Remove(part)
			return failed
		}
		if err := cache.Rename(part, name); err != nil {
			cache.Remove(part)
			return failed
		}
		if !exportMatches(cache, name, m) {
			return failed
		}
	}
	return nil
}

func copyExport(from, to *os.Root, part string, m *exportMod) error {
	in, size, err := openPrism(from, m.File, maxPrismJar)
	if err != nil || size != m.Size {
		if err == nil {
			in.Close()
		}
		return errExportChanged
	}
	defer in.Close()
	out, err := to.OpenFile(part, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if err != nil {
		return err
	}
	sum := sha512.New()
	n, err := io.Copy(io.MultiWriter(out, sum), io.LimitReader(in, size+1))
	if err == nil {
		err = out.Sync()
	}
	if err = errors.Join(err, out.Close()); err != nil {
		return err
	}
	if n != size || hex.EncodeToString(sum.Sum(nil)) != m.sha512 {
		return errExportChanged
	}
	return nil
}

func downloadsFolder() (string, error) {
	id := syscall.GUID{Data1: 0x374de290, Data2: 0x123f, Data3: 0x4565, Data4: [8]byte{0x91, 0x64, 0x39, 0xc4, 0x92, 0x5e, 0x46, 0x7b}}
	const create = 0x8000
	var path *uint16
	result, _, _ := syscall.NewLazyDLL("shell32.dll").NewProc("SHGetKnownFolderPath").Call(uintptr(unsafe.Pointer(&id)), create, 0, uintptr(unsafe.Pointer(&path)))
	defer syscall.NewLazyDLL("ole32.dll").NewProc("CoTaskMemFree").Call(uintptr(unsafe.Pointer(path)))
	if int32(result) < 0 {
		return "", syscall.Errno(result)
	}
	if path == nil {
		return "", errors.New("Downloads folder unavailable")
	}
	length := 0
	for *(*uint16)(unsafe.Add(unsafe.Pointer(path), length*2)) != 0 {
		length++
	}
	return syscall.UTF16ToString(unsafe.Slice(path, length)), nil
}

// saveExport reuses an identical file and never replaces a different one.
func saveExport(folder, stem string, data []byte) (string, error) {
	failed := errors.New("Could not save the pack in Downloads. Check disk space and folder access.")
	for n := 1; n <= 50; n++ {
		path := filepath.Join(folder, stem+".mrpack")
		if n > 1 {
			path = filepath.Join(folder, fmt.Sprintf("%s-%d.mrpack", stem, n))
		}
		out, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
		if errors.Is(err, fs.ErrExist) {
			info, err := os.Lstat(path)
			if err == nil && info.Mode().IsRegular() && info.Size() == int64(len(data)) {
				if old, err := os.ReadFile(path); err == nil && bytes.Equal(old, data) {
					return path, nil
				}
			}
			continue
		}
		if err != nil {
			return "", failed
		}
		_, err = out.Write(data)
		if err == nil {
			err = out.Sync()
		}
		if errors.Join(err, out.Close()) != nil {
			os.Remove(path)
			return "", failed
		}
		return path, nil
	}
	return "", errors.New("Downloads has too many copies of this pack. Remove some and try again.")
}

// The functions below apply Pack Helper's rules for GH1, so a code is offered
// only for releases that a friend's helper should accept.

func exportHelperPath(name string) bool {
	if len(name) > 220 || !filepath.IsLocal(name) {
		return false
	}
	for _, part := range strings.Split(name, "/") {
		if !exportPart.MatchString(part) || strings.Trim(part, " .") != part || exportDeviceName(part) {
			return false
		}
	}
	return true
}

func exportCDNPath(link string) string {
	u, err := url.Parse(link)
	if err != nil || strings.ContainsAny(link, "#\\") || u.Scheme != "https" || u.Host != "cdn.modrinth.com" || u.User != nil ||
		u.RawQuery != "" || u.ForceQuery || !exportCDN.MatchString(u.Path) || !exportHelperPath(u.Path[1:]) {
		return ""
	}
	return u.Path
}

func exportHelperOption(name string) bool {
	folder, key, _ := strings.Cut(name, "/")
	if folder != "overrides" && folder != "client-overrides" {
		return false
	}
	if key == "options.txt" || key == "optionsof.txt" || key == "optionsshaders.txt" {
		return true
	}
	switch key {
	case "data/fabric_default_resource_packs.json", "data/serilum/cache/config/mod_toggles.json", "config/punchy_moves/tutorial_seen_v1":
		return true
	}
	if strings.HasPrefix(key, "shaderpacks/") && strings.Count(key, "/") == 1 && strings.HasSuffix(key, ".zip.txt") {
		return true
	}
	if !strings.HasPrefix(key, "config/") || strings.Contains(key, "/scripts/") || strings.Contains(key, "/hooks/") {
		return false
	}
	return slices.Contains([]string{".json", ".json5", ".jsonc", ".properties", ".toml", ".cfg", ".ini", ".yml", ".yaml", ".txt", ".conf"}, filepath.Ext(key))
}

// Pack Helper omits these three reviewed files from these two releases.
func exportHelperSkips(project, release, name string) bool {
	return project == exportOptimize && (release == "TB8JallB" || release == "WeBjFcra") && slices.Contains([]string{
		"overrides/config/crash_assistant/scripts/log_analysis/blame-mods.jexl",
		"overrides/config/modpack_defaults/config/crash_assistant/scripts/log_analysis/blame-mods.jexl",
		"overrides/resourcepacks/ModMenuHelper.zip"}, name)
}

// publishedMods returns the hashes of client mods, with true for required ones.
func publishedMods(raw []byte, p *exportProfile) (map[string]bool, error) {
	unsupported := errors.New("Pack Helper doesn’t support some files in this published release. Save the pack for friends instead.")
	if bytes.Count(raw, []byte("PK\x01\x02")) > 2000 {
		return nil, unsupported
	}
	z, err := zip.NewReader(bytes.NewReader(raw), int64(len(raw)))
	if err != nil || len(z.File) > 2000 {
		return nil, unsupported
	}
	var manifest []byte
	var total uint64
	seen := map[string]bool{}
	for _, f := range z.File {
		name := strings.TrimSuffix(f.Name, "/")
		key := strings.ToLower(name)
		if !exportHelperPath(name) || seen[key] || f.Flags&1 != 0 {
			return nil, unsupported
		}
		seen[key] = true
		if f.FileInfo().IsDir() {
			continue
		}
		index, limit := name == "modrinth.index.json", uint64(2<<20)
		if index {
			limit = 8 << 20
		}
		if total += f.UncompressedSize64; !f.Mode().IsRegular() || f.UncompressedSize64 > limit || total > 24<<20 {
			return nil, unsupported
		}
		if exportHelperSkips(p.project, p.release, name) {
			continue
		}
		if !index && !exportHelperOption(key) {
			return nil, unsupported
		}
		in, err := f.Open()
		if err != nil {
			return nil, unsupported
		}
		data, err := io.ReadAll(io.LimitReader(in, int64(limit)+1))
		in.Close()
		if err != nil || uint64(len(data)) != f.UncompressedSize64 || !utf8.Valid(data) || bytes.IndexByte(data, 0) >= 0 {
			return nil, unsupported
		}
		if index {
			manifest = data
		}
	}
	var m exportIndex
	if manifest == nil || json.Unmarshal(manifest, &m) != nil || m.Format != 1 || m.Game != "minecraft" || len(m.Dependencies) != 2 || len(m.Files) > 1500 {
		return nil, unsupported
	}
	if m.Dependencies["minecraft"] != p.Minecraft || m.Dependencies["fabric-loader"] != p.Loader {
		return nil, errors.New("Your profile uses a different Minecraft or Fabric version than the published pack. Save the pack for friends instead.")
	}
	mods, paths := map[string]bool{}, map[string]bool{}
	var size int64
	usable := 0
	for _, f := range m.Files {
		path := strings.ToLower(f.Path)
		target := path
		if strings.HasPrefix(path, "mods/") && strings.HasSuffix(path, ".jar.disabled") {
			target = strings.TrimSuffix(path, ".disabled")
		}
		if paths[target] || !exportHelperPath(f.Path) || strings.Count(f.Path, "/") != 1 || f.Size <= 0 || f.Size > 256<<20 ||
			!exportSHA1.MatchString(f.Hashes.SHA1) || !exportSHA512.MatchString(f.Hashes.SHA512) || len(f.Downloads) != 1 {
			return nil, unsupported
		}
		paths[target] = true
		if size += f.Size; size > 2<<30 {
			return nil, unsupported
		}
		ext, mod := ".jar", strings.HasPrefix(path, "mods/")
		if strings.HasPrefix(path, "resourcepacks/") || strings.HasPrefix(path, "shaderpacks/") {
			ext = ".zip"
		} else if !mod {
			return nil, unsupported
		}
		if !strings.HasSuffix(target, ext) || !strings.HasSuffix(strings.ToLower(exportCDNPath(f.Downloads[0])), ext) {
			return nil, unsupported
		}
		for side, rule := range f.Env {
			if (side != "client" && side != "server") || (rule != "required" && rule != "optional" && rule != "unsupported") {
				return nil, unsupported
			}
		}
		if f.Env["client"] == "unsupported" || path != target {
			continue
		}
		usable++
		if mod {
			mods[strings.ToLower(f.Hashes.SHA512)] = f.Env["client"] != "optional"
		}
	}
	if usable == 0 {
		return nil, unsupported
	}
	return mods, nil
}

// publishedExport makes a GH1 code. Only the public project and release IDs are
// sent to Modrinth.
func publishedExport(ctx context.Context, p *exportProfile) (any, error) {
	if !p.Published {
		return nil, errors.New("Prism didn’t install this profile from a Modrinth pack. Save the pack for friends instead.")
	}
	invalid := errors.New("This release is no longer available as a public Fabric pack. Save the pack for friends instead.")
	var project struct {
		ID, Status, Title string
		ProjectType       string `json:"project_type"`
	}
	if err := modrinthAPI(ctx, "project/"+p.project, nil, &project); err != nil {
		return nil, err
	}
	if project.ID != p.project || project.Status != "approved" || project.ProjectType != "modpack" || project.Title == "" {
		return nil, invalid
	}
	var release modrinthRelease
	if err := modrinthAPI(ctx, "version/"+p.release, nil, &release); err != nil {
		return nil, err
	}
	if release.ID != p.release || release.ProjectID != p.project || release.Status != "listed" ||
		!slices.Contains(release.Loaders, "fabric") || !slices.Contains(release.GameVersions, p.Minecraft) {
		return nil, invalid
	}
	// release.download excludes client packs, which GH1 supports.
	var file packDownload
	for _, f := range release.Files {
		if !f.Primary {
			continue
		}
		hash := strings.ToLower(f.Hashes["sha512"])
		if file.URL != "" || !strings.HasSuffix(f.Filename, ".mrpack") || !modrinthHash.MatchString(hash) || f.Size <= 0 ||
			exportCDNPath(f.URL) != "/data/"+p.project+"/versions/"+p.release+"/"+f.Filename {
			return nil, invalid
		}
		if f.Size > maxModpack {
			return nil, errors.New("This published pack is larger than 64 MB. Save the pack for friends instead.")
		}
		file = packDownload{URL: f.URL, SHA512: hash, Size: f.Size}
	}
	if file.URL == "" {
		return nil, invalid
	}
	var raw bytes.Buffer
	if err := modTransfer(ctx, "Modrinth", "GET", file.URL, nil, file.Size, &raw); err != nil {
		return nil, err
	}
	sum := sha512.Sum512(raw.Bytes())
	if int64(raw.Len()) != file.Size || hex.EncodeToString(sum[:]) != file.SHA512 {
		return nil, errors.New("The pack did not match its published checksum and was discarded.")
	}
	published, err := publishedMods(raw.Bytes(), p)
	if err != nil {
		return nil, err
	}
	added, removed, installed := 0, 0, map[string]bool{}
	for _, m := range p.Mods {
		if !m.Enabled {
			continue
		}
		installed[m.sha512] = true
		if _, ok := published[m.sha512]; !ok {
			added++
		}
	}
	for hash, required := range published {
		if required && !installed[hash] {
			removed++
		}
	}
	code := strings.Join([]string{"GH1", p.project, p.release, p.Minecraft, p.Loader, file.SHA512}, ".")
	return map[string]any{"title": modText(project.Title, 128), "code": code, "message": exportMessage(p, code, false),
		"added": added, "removed": removed}, nil
}
