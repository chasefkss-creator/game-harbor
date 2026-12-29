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
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"time"
)

func Vanilla(v string) Pack { return Pack{Name: "Vanilla", Game: v} }

// Fabulously Optimized is installed on the players' clients. Its server
// counterpart is the matching vanilla version. The second preset runs Fabric.
func Presets() []Pack {
	return []Pack{
		{Name: "Fabulously Optimized 15.0.0 (client)", Game: "26.3"},
		{Name: "Fabric performance", Game: "26.3", Loader: "0.20.1", Mods: []Mod{
			{"https://cdn.modrinth.com/data/gvQqBUqZ/versions/W9og9eYF/lithium-fabric-0.26.6%2Bmc26.3.jar", "4c607a6088867b424d3b1ada329dc073090c617f85ca4eb8311bf415e57a499d4c0b02d6fbe3a54cadbe57b36cca6e16871371982dc4316bf37075fa95558403", 924614},
			{"https://cdn.modrinth.com/data/uXXizFIs/versions/d5ddUdiB/ferritecore-9.0.0-fabric.jar", "d81fa97e11784c19d42f89c2f433831d007603dd7193cee45fa177e4a6a9c52b384b198586e04a0f7f63cd996fed713322578bde9a8db57e1188854ae5cbe584", 72677},
		}},
	}
}

var loaderID = regexp.MustCompile(`^0\.\d{1,3}\.\d{1,3}$`)
var shaPattern = regexp.MustCompile("^[0-9a-f]{128}$")
var cdn = regexp.MustCompile(`^https://cdn\.modrinth\.com/data/[a-zA-Z0-9]{8}/versions/[a-zA-Z0-9]{8}/[A-Za-z0-9._+%()\-]+\.jar$`)

func validURL(u string) bool {
	if len(u) > 1024 || !cdn.MatchString(u) {
		return false
	}
	decoded, err := url.PathUnescape(u[strings.LastIndexByte(u, '/')+1:])
	return err == nil && !strings.ContainsAny(decoded, "/\\%\x00\r\n")
}

func (p Pack) validate() error {
	if _, ok := FindRelease(p.Game); !ok {
		return errors.New("This Minecraft version isn’t in this build. Select a supported release.")
	}
	if !validTitle(p.Name) {
		return errors.New("Invalid pack name.")
	}
	if len(p.Mods) == 0 && p.Loader == "" {
		return nil
	}
	if len(p.Mods) == 0 || len(p.Mods) > 500 || !loaderID.MatchString(p.Loader) {
		return errors.New("Use a Fabric pack with 1–500 required server mods.")
	}
	var total int64
	seen := map[string]bool{}
	for _, m := range p.Mods {
		total += m.Size
		if (!validURL(m.URL) && m.URL != "harbor-local:"+m.SHA512) || !shaPattern.MatchString(m.SHA512) || seen[m.SHA512] || m.Size <= 0 || m.Size > 256<<20 || total > 1536<<20 {
			return errors.New("A server mod is missing a supported Modrinth link or checksum, is duplicated, or exceeds the download limit.")
		}
		seen[m.SHA512] = true
	}
	return nil
}

// Import reads only the manifest. Archive paths and overrides are never
// extracted. Decline packs that would silently lose server content.
func Import(file string) (Pack, error) {
	info, err := os.Stat(file)
	if err != nil || !info.Mode().IsRegular() || info.Size() > 64<<20 {
		return Pack{}, errors.New("Choose a .mrpack file up to 64 MB.")
	}
	z, err := zip.OpenReader(file)
	if err != nil {
		return Pack{}, errors.New("Could not open this Modrinth pack.")
	}
	defer z.Close()
	var manifest *zip.File
	for _, f := range z.File {
		if f.FileInfo().IsDir() {
			continue
		}
		switch {
		case f.Name == "modrinth.index.json" && manifest == nil:
			manifest = f
		case strings.HasPrefix(f.Name, "client-overrides/"):
		default:
			return Pack{}, errors.New("This pack contains overrides or extra files. Use a Fabric pack with Modrinth downloads only.")
		}
	}
	if manifest == nil {
		return Pack{}, errors.New("Missing Modrinth manifest.")
	}
	raw, err := readMember(manifest, 2<<20)
	if err != nil {
		return Pack{}, err
	}
	var idx struct {
		FormatVersion int
		Name, Game    string
		Dependencies  map[string]string
		Files         []struct {
			Path      string
			Env       map[string]string
			Downloads []string
			Hashes    map[string]string
			FileSize  int64
		}
	}
	if json.Unmarshal(raw, &idx) != nil || idx.Game != "minecraft" || idx.FormatVersion != 1 || len(idx.Dependencies) != 2 || idx.Dependencies["fabric-loader"] == "" {
		return Pack{}, errors.New("Choose a Minecraft Java Fabric .mrpack. Other loaders are unsupported.")
	}
	p := Pack{Name: idx.Name, Game: idx.Dependencies["minecraft"], Loader: idx.Dependencies["fabric-loader"]}
	for _, f := range idx.Files {
		side := f.Env["server"]
		if side == "unsupported" || side == "optional" {
			continue
		}
		if side != "" && side != "required" || !strings.HasPrefix(f.Path, "mods/") || !strings.HasSuffix(f.Path, ".jar") || strings.ContainsAny(f.Path[5:], "/\\:") {
			return Pack{}, errors.New("This pack requires files other than Fabric server mods.")
		}
		m := Mod{SHA512: strings.ToLower(f.Hashes["sha512"]), Size: f.FileSize}
		for _, link := range f.Downloads {
			if validURL(link) {
				m.URL = link
				break
			}
		}
		p.Mods = append(p.Mods, m)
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
		return nil, errors.New("Couldn’t reach the pack provider. Check your connection and try again.")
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

func verifyMod(raw []byte, m Mod) bool {
	if int64(len(raw)) != m.Size || fmt.Sprintf("%x", sha512.Sum512(raw)) != m.SHA512 {
		return false
	}
	z, err := zip.NewReader(bytes.NewReader(raw), int64(len(raw)))
	if err != nil {
		return false
	}
	for _, f := range z.File {
		if f.Name == "fabric.mod.json" {
			b, err := readMember(f, 1<<20)
			var desc struct{ ID, Environment string }
			// Use the same Fabric metadata tolerance as the profile reviewer and Pack Helper.
			// The size and digest above always cover the original JAR.
			b = bytes.TrimPrefix(b, []byte("\xef\xbb\xbf"))
			for i, c := range b {
				if c < 0x20 {
					b[i] = ' '
				}
			}
			return err == nil && json.Unmarshal(b, &desc) == nil && strings.TrimSpace(desc.ID) != "" && (desc.Environment == "" || desc.Environment == "*" || desc.Environment == "server")
		}
	}
	return false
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
		return errors.New("A Fabric download did not pass verification. Check the loader, version and dedicated server compatibility.")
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
	return b, err == nil && verifyMod(b, m)
}

func preparePack(ctx context.Context, dir string, p Pack) error {
	if err := p.validate(); err != nil {
		return err
	}
	r, _ := FindRelease(p.Game)
	if err := prepareJar(ctx, dir, r.server(), downloader); err != nil {
		return err
	}
	if p.Loader == "" {
		return nil
	}
	ctx, cancel := context.WithTimeout(ctx, 15*time.Minute)
	defer cancel()
	link := "https://meta.fabricmc.net/v2/versions/loader/" + p.Game + "/" + p.Loader + "/2.0.1/server/jar"
	if err := ensureArtifact(ctx, dir, "fabric.jar", link, 1<<20, func(b []byte) bool { return verifyFabric(b, p) }); err != nil {
		return err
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
		if m.URL == "harbor-local:"+m.SHA512 {
			if err := stageLocalMod(dir, mods, m); err != nil {
				return err
			}
			continue
		}
		if err := ensureArtifact(ctx, mods, m.SHA512[:32]+".jar", m.URL, m.Size, func(raw []byte) bool { return verifyMod(raw, m) }); err != nil {
			return err
		}
	}
	return nil
}
