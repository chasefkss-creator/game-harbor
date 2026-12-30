package packhub

import (
	"archive/zip"
	"bytes"
	"context"
	"crypto/md5"
	"crypto/sha1"
	"crypto/sha256"
	"crypto/sha512"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"html"
	"io"
	"io/fs"
	"net/url"
	"regexp"
	"strings"
	"sync"
)

const (
	atlHost = "download.nodecdn.net"
	atlBase = "https://" + atlHost + "/containers/atl/"

	adapterArchiveLimit = 256 << 20 // one compressed archive
	adapterInlineLimit  = 256 << 20 // all files unpacked for one plan
	adapterEntryLimit   = 8192
)

// Archives that must be unpacked during resolve are only read from these hosts.
var adapterArchiveHosts = []string{
	atlHost, "dist.modpacks.ch", "edge.forgecdn.net", "mediafilez.forgecdn.net", "media.forgecdn.net", "cdn.modrinth.com",
}

type atlauncher struct{ c Client }

// ATLauncher resolves public ATLauncher packs. Pack IDs are ATLauncher safe names.
func ATLauncher(c Client) Provider { return &atlauncher{c: c} }

type atlPack struct {
	Name        string `json:"name"`
	Type        string `json:"type"`
	Description string `json:"description"`
	Versions    []struct {
		Version   adapterText `json:"version"`
		Minecraft adapterText `json:"minecraft"`
	} `json:"versions"`
}

type atlLoader struct {
	Type     string `json:"type"`
	Metadata struct {
		Version    adapterText `json:"version"`
		RawVersion adapterText `json:"rawVersion"`
		Loader     adapterText `json:"loader"`
		Latest     bool        `json:"latest"`
	} `json:"metadata"`
}

type atlMod struct {
	Name          string      `json:"name"`
	Version       adapterText `json:"version"`
	URL           string      `json:"url"`
	File          string      `json:"file"`
	MD5           string      `json:"md5"`
	SHA1          string      `json:"sha1"`
	SHA512        string      `json:"sha512"`
	Size          int64       `json:"filesize"`
	Download      string      `json:"download"`
	Type          string      `json:"type"`
	ExtractTo     string      `json:"extractTo"`
	ExtractFolder string      `json:"extractFolder"`
	DecompType    string      `json:"decompType"`
	DecompFile    string      `json:"decompFile"`
	Optional      bool        `json:"optional"`
	Group         string      `json:"group"`
	Client        *bool       `json:"client"`
}

type atlVersion struct {
	Minecraft adapterText       `json:"minecraft"`
	NoConfigs bool              `json:"noConfigs"`
	Loader    *atlLoader        `json:"loader"`
	Libraries []json.RawMessage `json:"libraries"`
	MainClass json.RawMessage   `json:"mainClass"`
	Mods      []atlMod          `json:"mods"`
	Configs   struct {
		SHA1 string `json:"sha1"`
	} `json:"configs"`
	Messages struct {
		Install string `json:"install"`
	} `json:"messages"`
}

var atlUnsafeName = regexp.MustCompile(`[^A-Za-z0-9]`)

func atlSafeName(name string) string { return atlUnsafeName.ReplaceAllString(name, "") }

func (a *atlauncher) packs(ctx context.Context) ([]atlPack, error) {
	var all []atlPack
	if err := a.c.JSON(ctx, atlBase+"launcher/json/packsnew.json", &all, atlHost); err != nil {
		return nil, fmt.Errorf("ATLauncher pack list: %w", err)
	}
	var public []atlPack
	for _, p := range all {
		if strings.EqualFold(p.Type, "public") && len(p.Versions) > 0 && atlSafeName(p.Name) != "" {
			public = append(public, p)
		}
	}
	return public, nil
}

func (a *atlauncher) pack(ctx context.Context, id string) (atlPack, error) {
	packs, err := a.packs(ctx)
	if err != nil {
		return atlPack{}, err
	}
	for _, p := range packs {
		if id != "" && strings.EqualFold(atlSafeName(p.Name), id) {
			return p, nil
		}
	}
	return atlPack{}, fmt.Errorf("ATLauncher pack %q was not found or is not public", id)
}

func (a *atlauncher) Search(ctx context.Context, query string) ([]Pack, error) {
	packs, err := a.packs(ctx)
	if err != nil {
		return nil, err
	}
	found := []Pack{}
	for _, p := range packs {
		if !adapterMatches(p.Name, query) {
			continue
		}
		found = append(found, Pack{ID: atlSafeName(p.Name), Name: p.Name, Description: adapterPlain(p.Description), Author: "ATLauncher"})
		if len(found) == 50 {
			break
		}
	}
	return found, nil
}

func (a *atlauncher) Versions(ctx context.Context, id string) ([]Version, error) {
	p, err := a.pack(ctx, id)
	if err != nil {
		return nil, err
	}
	// The index is newest first. It does not name the loader.
	out := make([]Version, 0, len(p.Versions))
	for _, v := range p.Versions {
		out = append(out, Version{ID: string(v.Version), Name: string(v.Version), Game: string(v.Minecraft)})
	}
	return out, nil
}

func (a *atlauncher) Resolve(ctx context.Context, id, version string) (Plan, error) {
	p, err := a.pack(ctx, id)
	if err != nil {
		return Plan{}, err
	}
	listed := false
	for _, v := range p.Versions {
		listed = listed || string(v.Version) == version
	}
	if !listed || version == "" || version == "." || version == ".." {
		return Plan{}, fmt.Errorf("%s has no public version %q", p.Name, version)
	}
	safe := atlSafeName(p.Name)
	base := atlBase + "packs/" + safe + "/versions/" + url.PathEscape(version) + "/"
	var v atlVersion
	if err := a.c.JSON(ctx, base+"Configs.json", &v, atlHost); err != nil {
		return Plan{}, fmt.Errorf("%s %s manifest: %w", p.Name, version, err)
	}
	if v.Minecraft == "" {
		return Plan{}, fmt.Errorf("%s %s manifest has no Minecraft version", p.Name, version)
	}
	plan := Plan{
		Name: p.Name, Game: string(v.Minecraft), Loader: "vanilla",
		ManagedType: "atlauncher", ManagedID: safe, ManagedVersion: version,
	}
	if v.Loader != nil && v.Loader.Type != "" {
		if err := a.loader(ctx, v.Loader, &plan); err != nil {
			return Plan{}, err
		}
	}

	var files adapterFiles
	budget := int64(adapterInlineLimit)
	if !v.NoConfigs {
		blob, err := a.c.Bytes(ctx, base+"Configs.zip", adapterArchiveLimit, atlHost)
		if err != nil {
			return Plan{}, fmt.Errorf("%s configuration archive: %w", p.Name, err)
		}
		if hash := adapterHash(v.Configs.SHA1); hash == "" {
			plan.Warnings = append(plan.Warnings, "The provider published no checksum for the configuration archive.")
		} else if err := adapterVerify(blob, hash); err != nil {
			return Plan{}, fmt.Errorf("%s configuration archive: %w", p.Name, err)
		}
		if _, err := adapterUnzip(blob, "", "", false, &budget, &files); err != nil {
			return Plan{}, fmt.Errorf("%s configuration archive: %w", p.Name, err)
		}
	}

	groups := false
	for index, m := range v.Mods {
		if err := ctx.Err(); err != nil {
			return Plan{}, err
		}
		if m.Client != nil && !*m.Client {
			continue
		}
		kind := strings.ToLower(m.Type)
		if kind == "mcpc" { // server software
			continue
		}
		if kind == "forge" { // legacy packs list the loader as a mod
			if plan.Loader == "vanilla" {
				if m.Version == "" {
					return Plan{}, fmt.Errorf("%s does not name its Forge version", p.Name)
				}
				plan.Loader = "forge"
				plan.LoaderVersion = adapterLoaderVersion(string(m.Version), plan.Game)
			}
			continue
		}
		var batch adapterFiles
		remaining := budget
		if err := a.mod(ctx, m, kind, plan.Game, &remaining, &batch); err != nil {
			if ctx.Err() == nil && m.Optional {
				plan.Warnings = append(plan.Warnings, fmt.Sprintf("Optional mod %s was left out: %v", m.Name, err))
				continue
			}
			return Plan{}, fmt.Errorf("%s: %w", m.Name, err)
		}
		budget = remaining
		files.unverified += batch.unverified
		files.shortcuts += batch.shortcuts
		files.omitted += batch.omitted
		for _, file := range batch.list {
			if m.Optional {
				file.Group = m.Group
				file.Choice = fmt.Sprint(index + 1)
			}
			files.add(file)
		}
		groups = groups || (m.Optional && m.Group != "")
	}
	if isVanillaOverhaul164(plan) {
		if err := addVanillaOverhaulCompat(&files); err != nil {
			return Plan{}, err
		}
		plan.Warnings = append(plan.Warnings, "For Java 8 startup, Harbor selects Prism’s LWJGL 2 component, adds its Forge core plugin mods/LaunchCompat164.jar and disables broken update checks in config/wuppy29_peacefulpack.cfg and config/wuppy29_slimedungeon.cfg. These changes apply only to this new instance.")
	} else if plan.Game == "1.6.4" && plan.Loader == "forge" && plan.LoaderVersion == "9.11.1.965" {
		plan.Warnings = append(plan.Warnings, "This legacy Forge version failed to start Vanilla Overhaul with Java 8 in testing. Choose a newer release if available. Installation alone does not confirm it will launch.")
	}
	plan.Files = files.list
	if groups {
		plan.Warnings = append(plan.Warnings, "Some optional mods are alternatives. Enable only one from each set.")
	}
	custom := len(v.MainClass) > 0 && string(v.MainClass) != "null" && string(v.MainClass) != "{}"
	if len(v.Libraries) > 0 || (custom && plan.Loader == "vanilla") {
		plan.Warnings = append(plan.Warnings, "This pack lists custom launch libraries or a custom main class. They are not installed. The standard loader is used instead.")
	}
	if note := adapterPlain(v.Messages.Install); note != "" {
		plan.Warnings = append(plan.Warnings, "Pack note: "+note)
	}
	plan.Warnings = append(plan.Warnings, files.warnings()...)
	return plan, nil
}

func (a *atlauncher) loader(ctx context.Context, l *atlLoader, plan *Plan) error {
	kind := strings.ToLower(l.Type)
	version := ""
	switch kind {
	case "forge", "neoforge":
		version = adapterFirst(string(l.Metadata.Version), string(l.Metadata.RawVersion))
	case "fabric", "quilt":
		version = adapterFirst(string(l.Metadata.Loader), string(l.Metadata.Version))
	default:
		return fmt.Errorf("ATLauncher loader %q is not supported", l.Type)
	}
	if version == "" {
		var err error
		if version, err = a.currentLoader(ctx, kind, plan.Game, l.Metadata.Latest); err != nil {
			return err
		}
		plan.Warnings = append(plan.Warnings, fmt.Sprintf("The pack does not pin a loader version. Selected %s %s.", kind, version))
	}
	plan.Loader, plan.LoaderVersion = kind, adapterLoaderVersion(version, plan.Game)
	return nil
}

// currentLoader handles packs that ask for "latest", "recommended" or a user choice.
func (a *atlauncher) currentLoader(ctx context.Context, kind, game string, latest bool) (string, error) {
	switch kind {
	case "forge":
		var data struct {
			Promos map[string]string `json:"promos"`
		}
		const host = "files.minecraftforge.net"
		if err := a.c.JSON(ctx, "https://"+host+"/net/minecraftforge/forge/promotions_slim.json", &data, host); err != nil {
			return "", fmt.Errorf("Forge versions: %w", err)
		}
		version := data.Promos[game+"-latest"]
		if !latest {
			version = adapterFirst(data.Promos[game+"-recommended"], version)
		}
		if version != "" {
			return version, nil
		}
	case "fabric", "quilt":
		host, api := "meta.fabricmc.net", "/v2/versions/loader/"
		if kind == "quilt" {
			host, api = "meta.quiltmc.org", "/v3/versions/loader/"
		}
		var data []struct {
			Loader struct {
				Version string `json:"version"`
				Stable  *bool  `json:"stable"` // absent from Quilt
			} `json:"loader"`
		}
		if err := a.c.JSON(ctx, "https://"+host+api+url.PathEscape(game), &data, host); err != nil {
			return "", fmt.Errorf("%s versions: %w", kind, err)
		}
		for _, v := range data {
			stable := !strings.Contains(v.Loader.Version, "-")
			if v.Loader.Stable != nil {
				stable = *v.Loader.Stable
			}
			if stable && v.Loader.Version != "" {
				return v.Loader.Version, nil
			}
		}
		if len(data) > 0 && data[0].Loader.Version != "" {
			return data[0].Loader.Version, nil
		}
	}
	return "", fmt.Errorf("the pack does not pin a %s version and none could be selected for Minecraft %s", kind, game)
}

func atlFolder(kind, game string) (string, bool) {
	switch kind {
	case "root":
		return "", true
	case "mods", "coremods", "plugins":
		return kind, true
	case "flan":
		return "Flan", true
	case "dependency":
		return "mods/" + game, true
	case "ic2lib":
		return "mods/ic2", true
	case "denlib":
		return "mods/denlib", true
	case "texturepack":
		return "texturepacks", true
	case "resourcepack":
		return "resourcepacks", true
	case "shaderpack":
		return "shaderpacks", true
	}
	return "", false
}

func (a *atlauncher) mod(ctx context.Context, m atlMod, kind, game string, budget *int64, files *adapterFiles) error {
	link := m.URL
	switch strings.ToLower(m.Download) {
	case "server":
		link = atlBase + strings.TrimLeft(link, "/")
	case "direct", "browser":
	default:
		return fmt.Errorf("download method %q is not supported", m.Download)
	}
	link, err := adapterURL(link)
	if err != nil {
		return err
	}
	manual := strings.EqualFold(m.Download, "browser")
	hash := adapterHash(m.SHA512, m.SHA1, m.MD5)

	folder, sub, single := "", "", ""
	switch kind {
	case "extract", "decomp":
		target := m.ExtractTo
		if kind == "decomp" {
			target, single = m.DecompType, m.DecompFile
			if single == "" {
				return errors.New("the manifest does not name the file to unpack")
			}
		} else {
			sub = strings.ReplaceAll(m.ExtractFolder, "%s%", "/")
		}
		var ok bool
		if folder, ok = atlFolder(strings.ToLower(target), game); !ok {
			return fmt.Errorf("unpacking to %q is not supported", target)
		}
	case "texturepackextract":
		folder = "texturepacks/extracted"
	case "resourcepackextract":
		folder = "resourcepacks/extracted"
	default:
		var ok bool
		if folder, ok = atlFolder(kind, game); !ok {
			return fmt.Errorf("file type %q is not supported", m.Type)
		}
		dest, err := adapterPath(folder, m.File)
		if err != nil {
			return err
		}
		f := File{Path: dest, URL: link, Hash: hash, Size: max(m.Size, 0), Optional: m.Optional}
		if manual {
			f.URL, f.Manual = "", link
		}
		files.add(f)
		return nil
	}

	if manual {
		return fmt.Errorf("this archive must be downloaded by hand from %s and unpacked, which is not supported", link)
	}
	blob, err := a.c.Bytes(ctx, link, adapterArchiveLimit, adapterArchiveHosts...)
	if err != nil {
		return err
	}
	if hash == "" {
		files.unverified++
	} else if err := adapterVerify(blob, hash); err != nil {
		return err
	}
	if single != "" {
		sub = single
	}
	count, err := adapterUnzip(blob, sub, folder, m.Optional, budget, files)
	if err == nil && count == 0 {
		err = fmt.Errorf("the archive has no files under %q", sub)
	}
	return err
}

// Helpers shared by the FTB and ATLauncher adapters.

// adapterText accepts a JSON string or number.
type adapterText string

func (t *adapterText) UnmarshalJSON(data []byte) error {
	if string(data) == "null" {
		return nil
	}
	if len(data) > 0 && data[0] == '"' {
		var s string
		if err := json.Unmarshal(data, &s); err != nil {
			return err
		}
		*t = adapterText(s)
		return nil
	}
	var n json.Number
	if err := json.Unmarshal(data, &n); err != nil {
		return err
	}
	*t = adapterText(n)
	return nil
}

// adapterFiles keeps one file per case-insensitive path. Later files win, except
// that an optional file never replaces a required one.
type adapterFiles struct {
	omitted    int
	list       []File
	index      map[string]int
	shortcuts  int
	unverified int // archives unpacked without a published checksum
}

func (a *adapterFiles) add(f File) {
	key := strings.ToLower(f.Path)
	if key == "servers.dat" || key == "servers.dat_old" || strings.HasPrefix(key, "plugins/") {
		a.omitted++
		return
	}
	if strings.HasSuffix(key, "/.gitignore") || key == ".gitignore" {
		return
	}
	if strings.HasSuffix(key, ".url") && safePath(f.Path) {
		a.shortcuts++
		return
	}
	if i, ok := a.index[key]; ok {
		if !f.Optional || a.list[i].Optional {
			a.list[i] = f
		}
		return
	}
	if a.index == nil {
		a.index = map[string]int{}
	}
	a.index[key] = len(a.list)
	a.list = append(a.list, f)
}

func (a *adapterFiles) warnings() []string {
	manual, unverified := 0, a.unverified
	for _, f := range a.list {
		if f.Manual != "" {
			manual++
		}
		if f.Hash == "" {
			unverified++
		}
	}
	var out []string
	if a.omitted > 0 {
		out = append(out, fmt.Sprintf("Left out %d server list or plugin files.", a.omitted))
	}
	if a.shortcuts > 0 {
		out = append(out, fmt.Sprintf("Skipped %d web shortcuts.", a.shortcuts))
	}
	if manual > 0 {
		out = append(out, fmt.Sprintf("Files to download by hand from their author pages: %d.", manual))
	}
	if unverified > 0 {
		out = append(out, fmt.Sprintf("Downloads without a published checksum: %d.", unverified))
	}
	return out
}

// adapterPath joins provider paths and rejects anything that is unsafe on Windows.
func adapterPath(parts ...string) (string, error) {
	raw := strings.ReplaceAll(strings.Join(parts, "/"), `\`, "/")
	bad := fmt.Errorf("unsafe file path %q", raw)
	if len(parts) == 0 || strings.Trim(parts[len(parts)-1], `./\ `) == "" {
		return "", bad
	}
	var out []string
	for _, seg := range strings.Split(raw, "/") {
		if seg == "" || seg == "." {
			continue
		}
		if strings.HasSuffix(seg, ".") || strings.HasSuffix(seg, " ") || strings.ContainsAny(seg, `<>:"|?*`) ||
			strings.ContainsFunc(seg, func(r rune) bool { return r < 32 }) {
			return "", bad
		}
		out = append(out, seg)
	}
	return strings.Join(out, "/"), nil
}

// adapterURL escapes a provider link and upgrades it to HTTPS.
func adapterURL(raw string) (string, error) {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || u.Hostname() == "" || u.User != nil || (u.Scheme != "https" && u.Scheme != "http") {
		return "", fmt.Errorf("invalid download link %q", raw)
	}
	u.Scheme = "https"
	return u.String(), nil
}

// adapterHash returns the first well-formed digest, in lowercase.
func adapterHash(values ...string) string {
	for _, v := range values {
		v = strings.ToLower(strings.TrimSpace(v))
		if b, err := hex.DecodeString(v); err == nil {
			switch len(b) {
			case md5.Size, sha1.Size, sha256.Size, sha512.Size:
				return v
			}
		}
	}
	return ""
}

func adapterVerify(data []byte, want string) error {
	var got string
	switch len(want) / 2 {
	case md5.Size:
		got = fmt.Sprintf("%x", md5.Sum(data))
	case sha1.Size:
		got = fmt.Sprintf("%x", sha1.Sum(data))
	case sha256.Size:
		got = fmt.Sprintf("%x", sha256.Sum256(data))
	case sha512.Size:
		got = fmt.Sprintf("%x", sha512.Sum512(data))
	}
	if got == "" || got != want {
		return errors.New("checksum does not match the provider manifest")
	}
	return nil
}

// adapterUnzip adds the entries below sub, or the single entry named sub, to files
// as inline data under dest. It returns the number of entries added.
func adapterUnzip(blob []byte, sub, dest string, optional bool, budget *int64, files *adapterFiles) (int, error) {
	r, err := zip.NewReader(bytes.NewReader(blob), int64(len(blob)))
	if err != nil {
		return 0, err
	}
	if len(r.File) > adapterEntryLimit {
		return 0, errors.New("the archive has too many files")
	}
	sub = strings.TrimPrefix(strings.ReplaceAll(sub, `\`, "/"), "./")
	sub = strings.Trim(sub, "/")
	count := 0
	for _, entry := range r.File {
		name := strings.ReplaceAll(entry.Name, `\`, "/")
		if strings.HasSuffix(name, "/") || entry.FileInfo().IsDir() {
			continue
		}
		if sub != "" {
			if name == sub {
				name = name[strings.LastIndex(name, "/")+1:]
			} else if rest, ok := strings.CutPrefix(name, sub+"/"); ok {
				name = rest
			} else {
				continue
			}
		}
		if entry.Mode()&fs.ModeType != 0 {
			return count, fmt.Errorf("the archive entry %q is not a regular file", entry.Name)
		}
		target, err := adapterPath(dest, name)
		if err != nil {
			return count, err
		}
		rc, err := entry.Open()
		if err != nil {
			return count, err
		}
		data, err := io.ReadAll(io.LimitReader(rc, *budget+1))
		rc.Close()
		if err != nil {
			return count, err
		}
		if int64(len(data)) > *budget {
			return count, errors.New("the unpacked files are too large")
		}
		*budget -= int64(len(data))
		// ReadAll never returns nil, so empty files stay distinct from remote ones.
		files.add(File{Path: target, Data: data, Size: int64(len(data)), Hash: fmt.Sprintf("%x", sha256.Sum256(data)), Optional: optional})
		count++
	}
	return count, nil
}

// adapterEach runs fn for 0..n-1 with a small number of workers.
func adapterEach(ctx context.Context, n int, fn func(int)) error {
	var wg sync.WaitGroup
	slots := make(chan struct{}, 6)
	for i := 0; i < n && ctx.Err() == nil; i++ {
		slots <- struct{}{}
		wg.Add(1)
		go func() {
			defer func() { <-slots; wg.Done() }()
			fn(i)
		}()
	}
	wg.Wait()
	return ctx.Err()
}

// adapterLoaderVersion removes the Minecraft version from Maven-style loader versions.
func adapterLoaderVersion(version, game string) string {
	return strings.TrimSuffix(strings.TrimPrefix(version, game+"-"), "-"+game)
}

func adapterFirst(values ...string) string {
	for _, v := range values {
		if v != "" {
			return v
		}
	}
	return ""
}

func adapterMatches(name, query string) bool {
	name = strings.ToLower(name)
	for _, word := range strings.Fields(strings.ToLower(query)) {
		if !strings.Contains(name, word) {
			return false
		}
	}
	return true
}

var adapterTags = regexp.MustCompile(`<[^>]*>`)

// adapterPlain turns provider HTML into short plain text. Callers must still escape it.
func adapterPlain(s string) string {
	s = strings.Join(strings.Fields(html.UnescapeString(adapterTags.ReplaceAllString(s, " "))), " ")
	if r := []rune(s); len(r) > 600 {
		s = string(r[:600]) + "…"
	}
	return s
}
