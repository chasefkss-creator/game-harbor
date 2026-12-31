package minecraft

import (
	"archive/zip"
	"bytes"
	"context"
	"crypto/sha256"
	"crypto/sha512"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"time"
	"unicode"
)

func Vanilla(v string) Pack { return Pack{Name: "Vanilla", Game: v} }

// Fabulously Optimized is installed on the players' clients. Its server
// counterpart is the matching vanilla version. The second preset runs Fabric.
func Presets() []Pack {
	return []Pack{
		{Name: "Fabulously Optimized 15.0.0 (client)", Game: "26.3", SyncCode: optimizedCode},
		{Name: "Fabric performance", Game: "26.3", Loader: "0.20.1", Mods: []Mod{
			{"https://cdn.modrinth.com/data/gvQqBUqZ/versions/W9og9eYF/lithium-fabric-0.26.6%2Bmc26.3.jar", "4c607a6088867b424d3b1ada329dc073090c617f85ca4eb8311bf415e57a499d4c0b02d6fbe3a54cadbe57b36cca6e16871371982dc4316bf37075fa95558403", 924614},
			{"https://cdn.modrinth.com/data/uXXizFIs/versions/d5ddUdiB/ferritecore-9.0.0-fabric.jar", "d81fa97e11784c19d42f89c2f433831d007603dd7193cee45fa177e4a6a9c52b384b198586e04a0f7f63cd996fed713322578bde9a8db57e1188854ae5cbe584", 72677},
		}},
	}
}

var loaderID = regexp.MustCompile(`^0\.\d{1,3}\.\d{1,3}$`)
var shaPattern = regexp.MustCompile("^[0-9a-f]{128}$")
var cdn = regexp.MustCompile(`^https://cdn\.modrinth\.com/data/[a-zA-Z0-9]{8}/versions/(?:[a-zA-Z0-9]{8}|[0-9]{1,10}(?:[.][0-9]{1,10}){1,6}(?:(?:[+]|%2[Bb])[0-9]{1,10}(?:[.][0-9]{1,10}){0,6})?)/[A-Za-z0-9._+%()\-]+\.jar$`)

func validURL(u string) bool {
	if len(u) > 1024 || !cdn.MatchString(u) {
		return false
	}
	decoded, err := url.PathUnescape(u[strings.LastIndexByte(u, '/')+1:])
	return err == nil && !strings.ContainsAny(decoded, "/\\%\x00\r\n")
}

var clientReleaseID = regexp.MustCompile("^[A-Za-z0-9]{8}[.][A-Za-z0-9]{8}$")

func (p Pack) validate() error {
	if p.technic() != nil {
		return nil // An exact built-in release with its own pinned archive.
	}
	if p.ClientRelease != "" && (!clientReleaseID.MatchString(p.ClientRelease) || p.LoaderFamily != "" || p.Loader != "" || len(p.Mods) != 0 || p.SyncCode != "") {
		return errors.New("A client pack must use a matching vanilla server.")
	}
	if _, ok := FindRelease(p.Game); !ok {
		return errors.New("This Minecraft version isn’t in this build. Select a supported release.")
	}
	if !validTitle(p.Name) {
		return errors.New("Invalid pack name.")
	}
	crazy := p.Game == "1.16.5"
	if p.LoaderFamily != "" && p.loaderRelease() == nil && (!p.quilt() || p.SyncCode != "") || p.Family() == "fabric" && !SupportsLoader(p.Game, "fabric") ||
		crazy && (p.loaderRelease() == nil || p.SyncCode != crazyCode) {
		return errors.New("Unsupported Minecraft loader and game version.")
	}
	if len(p.Mods) == 0 && p.Loader == "" {
		return nil
	}
	if len(p.Mods) == 0 || len(p.Mods) > 500 || (!loaderID.MatchString(p.Loader) && p.loaderRelease() == nil) {
		return errors.New("Use a supported pack with 1–500 required server mods.")
	}
	var total int64
	seen := map[string]bool{}
	for _, m := range p.Mods {
		total += m.Size
		allowCrazy := crazy && (crazyCDN.MatchString(m.URL) || embeddedMod(strings.TrimPrefix(m.URL, embedded)) && strings.HasPrefix(m.URL, embedded))
		if (!validURL(m.URL) && !allowCrazy && (p.loaderRelease() != nil || p.quilt() || m.URL != "harbor-local:"+m.SHA512)) || !shaPattern.MatchString(m.SHA512) || seen[m.SHA512] || m.Size <= 0 || m.Size > 256<<20 || total > 1536<<20 {
			return errors.New("A server mod is missing a supported Modrinth link or checksum, is duplicated, or exceeds the download limit.")
		}
		seen[m.SHA512] = true
	}
	return nil
}

// Clean member names before classifying them. Nothing from a pack is extracted:
// only required, enabled mod JARs from the pinned CDN enter the server.
func safePackPath(name string) bool {
	if len(name) > 1024 || !fs.ValidPath(name) || name == "." || strings.ContainsAny(name, "\\:") {
		return false
	}
	return strings.IndexFunc(name, unicode.IsControl) < 0
}

func ignorableExtra(name string) bool {
	folder, key, has := strings.Cut(strings.ToLower(name), "/")
	if !has {
		return folder == "readme.md" || folder == "readme.txt" || folder == "license" || folder == "license.txt" || folder == "icon.png"
	}
	switch folder {
	case "client-overrides":
		return true
	case "overrides":
		switch key {
		case "credits.txt", "config/controlify/profile-1.lock", "config/axiom/.axiom.json.backup", "modlist.md", "essential/config.toml", "options.txt", "optionsof.txt", "optionsshaders.txt", "icon.png", "servers.dat", "config/punchy_moves/tutorial_seen_v1":
			return true
		}
		// Panorama screenshots are never extracted or sent to the server.
		if strings.HasPrefix(key, "mods/.panorama/") && (strings.HasSuffix(key, "/panorama_name.txt") || path.Ext(key) == ".png") {
			return true
		}
		root, _, _ := strings.Cut(key, "/")
		switch root {
		case "resourcepacks", "shaderpacks", "screenshots", "icons", "assets":
			return true
		case "config", "data", "defaultconfigs":
			if key == "config/server.conf" || strings.Contains(key, "/scripts/") || strings.Contains(key, "/hooks/") {
				return false
			}
			switch path.Ext(key) {
			case ".html", ".bak", ".jpg", ".jpeg", ".config", ".lewidget", ".md", ".db", ".local", ".mcmeta", ".unpack_finished", ".json", ".json5", ".jsonc", ".toml", ".properties", ".cfg", ".ini", ".txt", ".yaml", ".yml", ".conf", ".png", ".lang", ".xml", ".snbt":
				return true
			}
		}
	}
	return false
}

func checkPackArchive(z *zip.Reader) (*zip.File, bool, error) {
	return checkServerArchive(z, false)
}

func checkServerArchive(z *zip.Reader, exactCrazy bool) (*zip.File, bool, error) {
	var manifest *zip.File
	var defaults bool
	if len(z.File) > 8192 {
		return nil, false, errors.New("Too many files in this Modrinth pack.")
	}
	seen := make(map[string]bool)
	for _, f := range z.File {
		name := strings.TrimSuffix(f.Name, "/")
		key := strings.ToLower(name)
		if !safePackPath(name) || seen[key] || f.Flags&1 != 0 || (!f.Mode().IsRegular() && !f.Mode().IsDir()) {
			return nil, false, errors.New("Invalid or duplicate file in the Modrinth pack.")
		}
		seen[key] = true
		if f.FileInfo().IsDir() {
			continue
		}
		if name == "modrinth.index.json" {
			manifest = f
		} else if exactCrazy || ignorableExtra(name) {
			defaults = true
		} else {
			return nil, false, fmt.Errorf("This pack includes %q, which Game Harbor can’t install on a server. Choose its dedicated server version.", name)
		}
	}
	if manifest == nil {
		return nil, false, errors.New("Missing Modrinth manifest.")
	}
	return manifest, defaults, nil
}

func Import(file string) (Pack, error) {
	info, err := os.Stat(file)
	if err != nil || !info.Mode().IsRegular() || info.Size() > crazySize {
		return Pack{}, errors.New("Choose a .mrpack file up to 64 MB.")
	}
	f, err := os.Open(file)
	if err != nil {
		return Pack{}, err
	}
	defer f.Close()
	exactCrazy := false
	if info.Size() > HostingPackLimit {
		exactCrazy = info.Size() == crazySize && verifyArchiveDigest(f, info.Size(), crazyDigest)
		if !exactCrazy {
			return Pack{}, errors.New("Only the verified Crazy Craft release can exceed the 64 MiB hosting limit.")
		}
	}
	z, err := zip.NewReader(f, info.Size())
	if err != nil {
		return Pack{}, errors.New("Could not open this Modrinth pack.")
	}
	manifest, defaults, err := checkServerArchive(z, exactCrazy)
	if err != nil {
		return Pack{}, err
	}
	raw, err := readMember(manifest, 2<<20)
	if err != nil {
		return Pack{}, err
	}
	var idx struct {
		FormatVersion         int
		Name, Game, VersionID string
		Dependencies          map[string]string
		Files                 []struct {
			Path      string
			Env       map[string]string
			Downloads []string
			Hashes    map[string]string
			FileSize  int64
		}
	}
	if json.Unmarshal(raw, &idx) != nil || idx.Game != "minecraft" || idx.FormatVersion != 1 || len(idx.Dependencies) != 2 {
		return Pack{}, errors.New("Choose a supported Minecraft Java pack with one mod loader.")
	}
	p := Pack{Name: idx.Name, Game: idx.Dependencies["minecraft"], Loader: idx.Dependencies["fabric-loader"], ServerDefaults: defaults}
	if v := strings.TrimSpace(idx.VersionID); v != "" && !strings.Contains(p.Name, v) && validTitle(p.Name+" · "+v) {
		p.Name += " · " + v
	}
	if p.Loader != "" && !SupportsLoader(p.Game, "fabric") {
		return Pack{}, errors.New("Choose a Fabric release compatible with automatic guest setup.")
	}
	if loader, ok := idx.Dependencies["quilt-loader"]; ok {
		p.LoaderFamily, p.Loader = "quilt", loader
		if !p.quilt() {
			return Pack{}, errors.New("Quilt hosting requires Minecraft 1.21.1 and Quilt Loader 0.27.1.")
		}
	} else if p.Loader == "" {
		for _, family := range []string{"forge", "neoforge"} {
			if v := idx.Dependencies[family]; v != "" {
				p.LoaderFamily = family
				p.Loader = v
			}
		}
		r := p.loaderRelease()
		if r == nil || (!exactCrazy || r.archive != crazyDigest) && !r.verifyArchive(f, info.Size()) {
			return Pack{}, errors.New("Game Harbor can’t host this release. Choose a pack marked for server setup.")
		}
		p.Name = r.title
		p.SyncCode = "GH1." + r.project + "." + r.release + "." + r.game + "." + r.version + "." + r.archive
	}
	spec := p.loaderRelease()
	if len(idx.Files) > 5000 {
		return Pack{}, errors.New("Too many entries in the Modrinth manifest.")
	}
	seen := make(map[string]bool)
	clientMods := false
	for _, f := range idx.Files {
		key := strings.ToLower(f.Path)
		target := key
		if strings.HasPrefix(key, "mods/") && strings.HasSuffix(key, ".jar.disabled") {
			target = strings.TrimSuffix(key, ".disabled")
		}
		if !safePackPath(f.Path) || seen[target] {
			return Pack{}, errors.New("Invalid or duplicate path in the pack manifest.")
		}
		seen[target] = true
		for side, rule := range f.Env {
			if (side != "client" && side != "server") || (rule != "required" && rule != "optional" && rule != "unsupported") {
				return Pack{}, errors.New("This pack has an unrecognized client or server rule.")
			}
		}
		folder, base, _ := strings.Cut(key, "/")
		jar := folder == "mods" && !strings.Contains(base, "/") && strings.HasSuffix(base, ".jar")
		if side := f.Env["server"]; side == "unsupported" || side == "optional" {
			if jar && f.Env["client"] != "unsupported" {
				clientMods = true
			}
			continue
		}
		// Launchers can mark textures, shaders and explicitly disabled mods as
		// required on both sides. They are never executable server dependencies.
		if ((folder == "resourcepacks" || folder == "shaderpacks") && (strings.HasSuffix(base, ".zip") || strings.HasSuffix(base, ".zip.disabled"))) ||
			(folder == "mods" && !strings.Contains(base, "/") && strings.HasSuffix(base, ".jar.disabled")) {
			p.ServerDefaults = true
			continue
		}
		if !jar {
			return Pack{}, fmt.Errorf("This pack requires %q. Game Harbor only installs supported server mods.", f.Path)
		}
		m := Mod{SHA512: strings.ToLower(f.Hashes["sha512"]), Size: f.FileSize}
		for _, link := range f.Downloads {
			if validURL(link) || exactCrazy && crazyCDN.MatchString(link) {
				m.URL = link
				break
			}
		}
		if m.URL == "" {
			return Pack{}, fmt.Errorf("No verified Modrinth download is available for %q.", f.Path)
		}
		if !spec.omit(m.URL) {
			p.Mods = append(p.Mods, m)
		}
	}
	if exactCrazy {
		if err := appendCrazyMods(&p, z); err != nil {
			return Pack{}, err
		}
	}
	if clientMods && !p.quilt() && len(p.Mods) == 0 && loaderID.MatchString(p.Loader) {
		p.Loader = ""
	}
	if err := p.validate(); err != nil {
		return Pack{}, err
	}
	return p, nil
}

func readMember(f *zip.File, max int64) ([]byte, error) {
	if !f.Mode().IsRegular() || f.UncompressedSize64 > uint64(max) {
		return nil, errors.New("Unsupported archive entry.")
	}
	in, err := f.Open()
	if err != nil {
		return nil, err
	}
	defer in.Close()
	data, err := io.ReadAll(io.LimitReader(in, max+1))
	if err != nil || int64(len(data)) > max {
		return nil, errors.New("Could not verify archive contents.")
	}
	return data, nil
}

// The official Fabric server endpoint adds install.properties to the 2.0.1
// server installer. Verify the exact versions plus every other member.
func verifyFabric(data []byte, p Pack) bool {
	z, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
	if err != nil || len(z.File) > 4096 {
		return false
	}
	sort.Slice(z.File, func(i, j int) bool { return z.File[i].Name < z.File[j].Name })
	h := sha256.New()
	left := int64(4 << 20)
	matched := false
	for i, f := range z.File {
		if i > 0 && f.Name == z.File[i-1].Name {
			return false
		}
		var b []byte
		if !f.FileInfo().IsDir() {
			b, err = readMember(f, left)
			if err != nil {
				return false
			}
			left -= int64(len(b))
		} else if f.UncompressedSize64 != 0 {
			return false
		}
		if f.Name == "install.properties" {
			matched = string(b) == "fabric-loader-version="+p.Loader+"\ngame-version="+p.Game
			continue
		}
		h.Write([]byte(f.Name + "\x00"))
		sum := sha256.Sum256(b)
		h.Write(sum[:])
	}
	return matched && hex.EncodeToString(h.Sum(nil)) == "bf3803b5b9c3d2b9ce9858d30702d758bcb8d6d57b0eed0290e0dbe447491a77"
}

func fetch(ctx context.Context, link string, max int64) ([]byte, error) {
	req, err := http.NewRequestWithContext(ctx, "GET", link, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", "GameHarbor/0.1 (https://github.com/chasefkss-creator/game-harbor)")
	resp, err := downloader.Do(req)
	if err != nil {
		return nil, downloadFailure(err, "Couldn’t reach the pack provider. Check your connection and try again.")
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 || resp.ContentLength > max {
		return nil, errors.New("The pack provider didn’t return the expected file.")
	}
	raw, err := io.ReadAll(io.LimitReader(resp.Body, max+1))
	if err != nil || int64(len(raw)) > max {
		return nil, errors.New("The pack download was interrupted or too large.")
	}
	return raw, nil
}

// A distribution's server flag can disagree with the actual Fabric descriptor.
// Check bytes first. A client-only JAR is skippable, a damaged JAR never is.
func inspectMod(raw []byte, m Mod, quilt bool) (client bool, err error) {
	bad := errors.New("Invalid Fabric mod metadata or download checksum.")
	if quilt {
		bad = errors.New("Invalid Quilt or Fabric mod metadata or download checksum.")
	}
	if int64(len(raw)) != m.Size || fmt.Sprintf("%x", sha512.Sum512(raw)) != m.SHA512 {
		return false, bad
	}
	z, err := zip.NewReader(bytes.NewReader(raw), int64(len(raw)))
	if err != nil {
		return false, bad
	}
	var descriptor, quiltDescriptor *zip.File
	for _, f := range z.File {
		if quilt && f.Name == "quilt.mod.json" {
			if quiltDescriptor != nil {
				return false, bad
			}
			quiltDescriptor = f
		}
		if f.Name == "fabric.mod.json" {
			if descriptor != nil {
				return false, bad
			}
			descriptor = f
		}
	}
	if quiltDescriptor != nil {
		raw, err := readMember(quiltDescriptor, 1<<20)
		if err != nil {
			return false, bad
		}
		return quiltSide(raw)
	}
	if descriptor == nil {
		return false, bad
	}
	b, err := readMember(descriptor, 1<<20)
	if err != nil {
		return false, bad
	}
	b = bytes.TrimPrefix(b, []byte("\xef\xbb\xbf"))
	for i, c := range b {
		if c < 0x20 {
			b[i] = ' '
		}
	}
	var desc struct{ ID, Environment string }
	if json.Unmarshal(b, &desc) != nil || strings.TrimSpace(desc.ID) == "" {
		return false, bad
	}
	switch desc.Environment {
	case "client":
		return true, nil
	case "", "*", "server":
		return false, nil
	default:
		return false, bad
	}
}
func verifyMod(raw []byte, m Mod) bool {
	client, err := inspectMod(raw, m, false)
	return err == nil && !client
}

func stageRemoteMod(ctx context.Context, mods string, m Mod, quilt bool) error {
	name := m.SHA512[:32] + ".jar"
	if _, ok := verifiedSide(mods, name, m, false, quilt); ok {
		return nil
	}
	// Keep a client-only download outside mods, under its complete digest.
	// Recheck its bytes and side every time. A forged skip marker must never
	// cause a required server mod to be left out of an existing world.
	cache := filepath.Join(filepath.Dir(mods), ".harbor-client-cache")
	cached := m.SHA512 + ".bin"
	target := filepath.Join(mods, name)
	if _, err := os.Lstat(target); os.IsNotExist(err) {
		if _, ok := verifiedSide(cache, cached, m, true, quilt); ok {
			return nil
		}
	}
	if info, err := os.Lstat(target); err == nil && (!info.Mode().IsRegular() || info.Size() > m.Size) {
		return errors.New("A cached mod needs attention. Check " + name + ".")
	} else if err != nil && !os.IsNotExist(err) {
		return err
	}
	raw, err := fetch(ctx, m.URL, m.Size)
	if err != nil {
		return err
	}
	client, err := inspectMod(raw, m, quilt)
	if err != nil {
		return err
	}
	if client {
		// Never leave an old or unverified file under a skipped JAR's name.
		if _, err := os.Lstat(target); !os.IsNotExist(err) {
			return errors.New("Move the unexpected client mod out of the server folder first.")
		}
		if err := os.Mkdir(cache, 0700); err != nil && !os.IsExist(err) {
			return err
		}
		info, err := os.Lstat(cache)
		if err != nil || !info.IsDir() || info.Mode()&os.ModeSymlink != 0 {
			return errors.New("The client cache must be a local folder.")
		}
		return writeText(cache, cached, string(raw))
	}
	return writeText(mods, name, string(raw))
}
func ensureArtifact(ctx context.Context, dir, name, link string, max int64, verify func([]byte) bool) error {
	path := filepath.Join(dir, name)
	if info, err := os.Lstat(path); err == nil {
		if !info.Mode().IsRegular() || info.Size() > max {
			return errors.New("A cached file needs attention. Check " + name + ".")
		}
		if raw, err := os.ReadFile(path); err == nil && verify(raw) {
			return nil
		}
	}
	raw, err := fetch(ctx, link, max)
	if err != nil {
		return err
	}
	if !verify(raw) {
		return errors.New("A download did not pass verification. Check the loader, version and dedicated server compatibility.")
	}
	return writeText(dir, name, string(raw))
}

// Local JARs come only from a reviewed export. Never use a file path supplied
// by a pack or a URL. Recheck the pinned bytes even on subsequent launches.
func stageLocalMod(dir, mods string, m Mod) error {
	bad := errors.New("A local server mod is missing or changed. Prepare the server pack again from the original Prism profile.")
	if !shaPattern.MatchString(m.SHA512) || m.Size <= 0 || m.Size > 256<<20 {
		return bad
	}
	name := m.SHA512[:32] + ".jar"
	if b, ok := verifiedLocal(mods, name, m); ok && len(b) > 0 {
		return nil
	}
	base := filepath.Dir(dir)
	if filepath.Base(base) == "trials" {
		base = filepath.Dir(base)
	}
	b, ok := verifiedLocal(filepath.Join(base, "mod-cache"), m.SHA512+".jar", m)
	if !ok {
		return bad
	}
	return writeText(mods, name, string(b))
}
func verifiedLocal(dir, name string, m Mod) ([]byte, bool) {
	return verifiedSide(dir, name, m, false, false)
}
func verifiedSide(dir, name string, m Mod, wantClient, quilt bool) ([]byte, bool) {
	st, err := os.Lstat(dir)
	if err != nil || !st.IsDir() || st.Mode()&os.ModeSymlink != 0 {
		return nil, false
	}
	root, err := os.OpenRoot(dir)
	if err != nil {
		return nil, false
	}
	defer root.Close()
	info, err := root.Lstat(name)
	if err != nil || !info.Mode().IsRegular() || info.Size() != m.Size {
		return nil, false
	}
	f, err := root.Open(name)
	if err != nil {
		return nil, false
	}
	defer f.Close()
	b, err := io.ReadAll(io.LimitReader(f, m.Size+1))
	if err != nil {
		return nil, false
	}
	client, err := inspectMod(b, m, quilt)
	return b, err == nil && client == wantClient
}

func preparePack(ctx context.Context, dir string, p Pack) error {
	if err := p.validate(); err != nil {
		return err
	}
	if server := p.technic(); server != nil {
		return server.prepare(ctx, dir)
	}
	r, _ := FindRelease(p.Game)
	if p.loaderRelease() == nil {
		if err := prepareJar(ctx, dir, r.server(), downloader); err != nil {
			return err
		}
		if p.Loader == "" {
			return nil
		}
	}
	ctx, cancel := context.WithTimeout(ctx, 15*time.Minute)
	defer cancel()
	spec := p.loaderRelease()
	var crazyArchive *zip.ReadCloser
	if p.Game == "1.16.5" {
		var err error
		crazyArchive, err = prepareCrazyArchive(ctx, dir, p)
		if err != nil {
			return err
		}
		defer crazyArchive.Close()
	}
	if p.quilt() {
		if err := prepareQuilt(ctx, dir); err != nil {
			return err
		}
	} else if spec == nil {
		link := "https://meta.fabricmc.net/v2/versions/loader/" + p.Game + "/" + p.Loader + "/2.0.1/server/jar"
		if err := ensureArtifact(ctx, dir, "fabric.jar", link, 1<<20, func(b []byte) bool { return verifyFabric(b, p) }); err != nil {
			return err
		}
	}
	mods := filepath.Join(dir, "mods")
	if err := os.Mkdir(mods, 0700); err != nil && !os.IsExist(err) {
		return err
	}
	info, err := os.Lstat(mods)
	if err != nil || !info.IsDir() || info.Mode()&os.ModeSymlink != 0 {
		return errors.New("The mods folder must be a local folder.")
	}
	wanted := map[string]bool{}
	for _, m := range p.Mods {
		wanted[m.SHA512[:32]+".jar"] = true
	}
	entries, err := os.ReadDir(mods)
	if err != nil {
		return err
	}
	for _, entry := range entries {
		if !wanted[entry.Name()] {
			return errors.New("Unexpected files in the server mods folder. Move them aside before starting.")
		}
	}
	for _, m := range p.Mods {
		if err := ctx.Err(); err != nil {
			return err
		}
		if spec != nil {
			if crazyArchive != nil && strings.HasPrefix(m.URL, embedded) {
				if err := stageEmbeddedMod(mods, m, crazyArchive.File); err != nil {
					return err
				}
				continue
			}
			if err := stageLoaderMod(ctx, mods, m); err != nil {
				return fmt.Errorf("Could not prepare %s. %w", path.Base(m.URL), err)
			}
			continue
		}
		if m.URL == "harbor-local:"+m.SHA512 {
			if err := stageLocalMod(dir, mods, m); err != nil {
				return err
			}
			continue
		}
		if err := stageRemoteMod(ctx, mods, m, p.quilt()); err != nil {
			return fmt.Errorf("Could not prepare %s: %w", path.Base(m.URL), err)
		}
	}
	if p.quilt() {
		staged, err := os.ReadDir(mods)
		if err != nil {
			return err
		}
		if len(staged) == 0 {
			return errors.New("A Quilt server pack needs at least one required server mod.")
		}
	}
	return nil
}
