// Package packverify shares the helper and desktop archive policy.
package packverify

import (
	"archive/zip"
	"bytes"
	"crypto/sha512"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"unicode/utf8"
)

const API = "https://api.modrinth.com/v2/"
const MaxPack = 256 << 20

const gamePattern = `1\.20\.[56]|1\.21(?:\.[1-9][0-9]?)?|26\.[1-9][0-9]?(?:\.[1-9][0-9]?)?`
const loaderPattern = `0\.[0-9]{1,3}\.[0-9]{1,3}`

var (
	Game         = regexp.MustCompile("^(?:" + gamePattern + ")$")
	Loader       = regexp.MustCompile("^" + loaderPattern + "$")
	id           = regexp.MustCompile("^[a-zA-Z0-9]{8}$")
	codePattern  = regexp.MustCompile(`(?:^|[^A-Za-z0-9_])GH1\.([A-Za-z0-9]{8})\.([A-Za-z0-9]{8})\.(1[.]16[.]5|1[.]20[.]1|` + gamePattern + `)\.(` + loaderPattern + `|[1-9][0-9]{0,2}[.][0-9]{1,3}[.][0-9]{1,3})\.([0-9a-f]{128})(?:$|[^a-zA-Z0-9_])`)
	cdnPath      = regexp.MustCompile("^/data/[A-Za-z0-9]{8}/versions/(?:[A-Za-z0-9]{8}|[0-9]{1,10}(?:[.][0-9]{1,10}){1,6}(?:[+][0-9]{1,10}(?:[.][0-9]{1,10}){0,6})?)/[^/]+$")
	safePart     = regexp.MustCompile("^[a-zA-Z0-9_+@() .\\[\\],!~&'’§-]{1,160}$")
	hash1        = regexp.MustCompile("^[0-9a-fA-F]{40}$")
	Hash512      = regexp.MustCompile("^[0-9a-fA-F]{128}$")
	Unsupported  = errors.New("This release contains unsupported files or settings. Review its exact release on Modrinth before deciding whether to import manually.")
	ManualImport = errors.New("Import the original Crazy Craft release into Prism Launcher. Use Java 8 and Forge 36.2.39, then enter the invite address in Multiplayer → Direct Connection.")
	Mismatch     = errors.New("The pack does not match the invite. Ask the host for a fresh code.")
	unavailable  = errors.New("Could not check the pack with Modrinth. Check your connection and try again.")
)

type Invitation struct{ Project, Release, Minecraft, LoaderVersion, Digest string }

func Parse(text string) (Invitation, error) {
	m := codePattern.FindStringSubmatch(text)
	if len(m) != 6 || strings.Count(text, "GH1.") != 1 || strings.Contains(text, "GH2.") {
		return Invitation{}, errors.New("Paste one complete Game Harbor code beginning with GH1.")
	}
	c := Invitation{m[1], m[2], m[3], m[4], m[5]}
	if _, ok := c.policy(); !ok {
		return Invitation{}, Mismatch
	}
	return c, nil
}
func (c Invitation) Page() string {
	return "https://modrinth.com/modpack/" + c.Project + "/version/" + c.Release
}
func download(client *http.Client, endpoint string, max int64) ([]byte, error) {
	req, err := http.NewRequest("GET", endpoint, nil)
	if err != nil {
		return nil, unavailable
	}
	req.Header.Set("User-Agent", "GameHarbor-PackHelper/0.1 (desktop import)")
	res, err := client.Do(req)
	if err != nil {
		return nil, unavailable
	}
	defer res.Body.Close()
	if res.StatusCode != 200 || res.ContentLength > max {
		return nil, unavailable
	}
	data, err := io.ReadAll(io.LimitReader(res.Body, max+1))
	if err != nil || int64(len(data)) > max {
		return nil, unavailable
	}
	return data, nil
}
func LocalName(name string) bool {
	if len(name) > 220 || !filepath.IsLocal(name) {
		return false
	}
	for _, part := range strings.Split(name, "/") {
		if !safePart.MatchString(part) || strings.Trim(part, " .") != part {
			return false
		}
		switch strings.ToUpper(strings.Split(part, ".")[0]) {
		case "NUL", "CON", "AUX", "PRN", "LPT1", "LPT2", "LPT3", "LPT4", "LPT5", "LPT6", "LPT7", "LPT8", "LPT9", "COM1", "COM2", "COM3", "COM4", "COM5", "COM6", "COM7", "COM8", "COM9":
			return false
		}
	}
	return true
}
func cdn(raw string) string {
	u, e := url.Parse(raw)
	if e != nil || strings.ContainsAny(raw, "#\\") || u.Scheme != "https" || u.Host != "cdn.modrinth.com" || u.User != nil || u.RawQuery != "" || u.ForceQuery || u.Fragment != "" || !cdnPath.MatchString(u.Path) || !LocalName(u.Path[1:]) {
		return ""
	}
	return u.Path
}

type HashPair struct {
	SHA1   string `json:"sha1"`
	SHA512 string `json:"sha512"`
}
type Entry struct {
	Path      string            `json:"path"`
	Downloads []string          `json:"downloads"`
	Hashes    HashPair          `json:"hashes"`
	Size      int64             `json:"fileSize"`
	Env       map[string]string `json:"env,omitempty"`
}
type Manifest struct {
	Format       int               `json:"formatVersion"`
	Game         string            `json:"game"`
	Name         string            `json:"name"`
	Version      string            `json:"versionId"`
	Dependencies map[string]string `json:"dependencies"`
	Files        []Entry           `json:"files"`
}

type Prepared struct {
	Data                                   []byte
	Skipped                                []string
	ServerOnly                             int
	Incompatible                           []string
	Files                                  []Entry
	Loader, LoaderVersion, Version, Digest string
}

func (p *Prepared) Omissions() string {
	var lines []string
	if len(p.Incompatible) > 0 {
		lines = append(lines, "This Forge pack includes a Fabric-only mod. Game Harbor leaves out "+strings.Join(p.Incompatible, " and ")+".")
	}
	if p.ServerOnly > 0 {
		lines = append(lines, fmt.Sprintf("Files for the server only (%d).", p.ServerOnly))
	}
	if len(p.Skipped) > 0 {
		lines = append(lines, "These bundled extras are excluded from the client profile.")
		for _, name := range p.Skipped {
			lines = append(lines, "• "+name)
		}
	}
	return strings.Join(lines, "\n")
}

func (c Invitation) Check(client *http.Client) (string, *Prepared, error) {
	if client == nil || !id.MatchString(c.Project) || !id.MatchString(c.Release) || c.LoaderVersion == "" || !Hash512.MatchString(c.Digest) {
		return "", nil, Mismatch
	}
	return c.verify(client)
}

// CheckPrefix is for compact desktop invites only. GH1 always pins all 64 bytes and the loader.
func CheckPrefix(client *http.Client, project, release, game string, prefix []byte) (string, *Prepared, error) {
	if client == nil || !id.MatchString(project) || !id.MatchString(release) || len(prefix) != 18 {
		return "", nil, Mismatch
	}
	c := Invitation{Project: project, Release: release, Minecraft: game, Digest: hex.EncodeToString(prefix)}
	return c.verify(client)
}

func (c Invitation) verify(client *http.Client) (string, *Prepared, error) {
	policy, ok := c.policy()
	if !ok {
		return "", nil, Mismatch
	}
	// Pin both API and CDN hosts even if the caller normally follows redirects.
	pinned := &http.Client{Transport: client.Transport, Timeout: client.Timeout, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	client = pinned
	data, err := download(client, API+"project/"+c.Project, 2<<20)
	if err != nil {
		return "", nil, err
	}
	var p struct {
		ID, Status, Title string
		Type              string `json:"project_type"`
	}
	if json.Unmarshal(data, &p) != nil || p.ID != c.Project || p.Type != "modpack" || p.Status != "approved" || p.Title == "" || len(p.Title) > 512 {
		return "", nil, Mismatch
	}
	data, err = download(client, API+"version/"+c.Release, 4<<20)
	if err != nil {
		return "", nil, err
	}
	var v struct {
		ID, Status string
		Version    string   `json:"version_number"`
		Project    string   `json:"project_id"`
		Minecraft  []string `json:"game_versions"`
		Loaders    []string
		Files      []struct {
			URL, Filename string
			Size          int64
			Primary       bool
			Hashes        HashPair
		}
	}
	if json.Unmarshal(data, &v) != nil || v.ID != c.Release || v.Project != c.Project || v.Status != "listed" || !slices.Contains(v.Minecraft, c.Minecraft) || !slices.Contains(v.Loaders, policy.family) {
		return "", nil, Mismatch
	}
	if c.LoaderVersion == "" && (strings.TrimSpace(v.Version) == "" || len(v.Version) > 512) {
		return "", nil, Mismatch
	}
	var path string
	var size int64
	for _, f := range v.Files {
		if !f.Primary {
			continue
		}
		// The reviewed Forge archive contains a typographic apostrophe
		// in its display filename. Never use that filename as a local path.
		if path != "" || !strings.HasSuffix(f.Filename, ".mrpack") || cdn(f.URL) != "/data/"+c.Project+"/versions/"+c.Release+"/"+f.Filename || f.Size <= 0 || f.Size > MaxPack || !Hash512.MatchString(f.Hashes.SHA512) || !strings.HasPrefix(strings.ToLower(f.Hashes.SHA512), c.Digest) || policy.digest != "" && !strings.EqualFold(f.Hashes.SHA512, policy.digest) {
			return "", nil, Mismatch
		}
		c.Digest = strings.ToLower(f.Hashes.SHA512)
		path = f.URL
		size = f.Size
	}
	if path == "" {
		return "", nil, Mismatch
	}
	// The original archive is required to preserve its embedded client mods and assets.
	if policy.game == "1.16.5" {
		return "", nil, ManualImport
	}
	raw, err := download(client, path, size)
	if err != nil {
		return "", nil, err
	}
	sum := sha512.Sum512(raw)
	if int64(len(raw)) != size || hex.EncodeToString(sum[:]) != c.Digest {
		return "", nil, Mismatch
	}
	clean, err := c.Normalize(raw)
	if err != nil {
		return "", nil, err
	}
	clean.Version = v.Version
	clean.Digest = c.Digest
	return p.Title, clean, nil
}
func option(name string) bool {
	prefix, key, _ := strings.Cut(name, "/")
	if prefix != "overrides" && prefix != "client-overrides" {
		return false
	}
	if key == "options.txt" || key == "optionsof.txt" || key == "optionsshaders.txt" {
		return true
	}
	// These are text settings, not the underlying shader ZIPs or mod binaries.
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
	switch filepath.Ext(key) {
	case ".json", ".json5", ".jsonc", ".properties", ".toml", ".conf", ".cfg", ".ini", ".yml", ".yaml", ".txt":
		return true
	}
	return false
}
func (c Invitation) Index(raw []byte, info *Prepared, allowEmpty bool) ([]byte, error) {
	policy, ok := c.policy()
	if !ok {
		return nil, Mismatch
	}
	return c.index(policy, raw, info, allowEmpty)
}
func (c Invitation) index(policy releasePolicy, raw []byte, info *Prepared, allowEmpty bool) ([]byte, error) {
	var m Manifest
	if json.Unmarshal(raw, &m) != nil || m.Format != 1 || m.Game != "minecraft" || len(m.Dependencies) != 2 || m.Dependencies["minecraft"] != c.Minecraft {
		return nil, Mismatch
	}
	version := m.Dependencies[DependencyKey(policy.family)]
	if version == "" || policy.family == "fabric" && !Loader.MatchString(version) || policy.version != "" && version != policy.version || c.LoaderVersion != "" && version != c.LoaderVersion {
		return nil, Mismatch
	}
	if m.Files == nil || len(m.Files) > 1500 {
		return nil, Unsupported
	}
	// Normalize the display name as well. Only IDs from the invitation enter Prism.
	m.Name = "Game Harbor " + c.Project
	m.Version = c.Release
	paths := map[string]bool{}
	var total int64
	needed := make([]Entry, 0, len(m.Files))
	for _, f := range m.Files {
		dest := strings.ToLower(f.Path)
		// Preserve the publisher's disabled marker even if the manifest marks
		// the mod required. The CDN still serves a .jar. Reserve both spellings
		// so enabling a disabled mod in Prism cannot overwrite a sibling.
		target := dest
		if strings.HasPrefix(dest, "mods/") && strings.HasSuffix(dest, ".jar.disabled") {
			target = strings.TrimSuffix(dest, ".disabled")
		}
		if paths[target] || !LocalName(f.Path) || strings.Count(f.Path, "/") != 1 || f.Size <= 0 || f.Size > MaxPack || !hash1.MatchString(f.Hashes.SHA1) || !Hash512.MatchString(f.Hashes.SHA512) || len(f.Downloads) != 1 {
			return nil, Unsupported
		}
		paths[target] = true
		total += f.Size
		if total > 2<<30 {
			return nil, Unsupported
		}
		ext := ".jar"
		if strings.HasPrefix(dest, "resourcepacks/") || strings.HasPrefix(dest, "shaderpacks/") {
			ext = ".zip"
		} else if !strings.HasPrefix(dest, "mods/") {
			return nil, Unsupported
		}
		if !strings.HasSuffix(target, ext) || !strings.HasSuffix(strings.ToLower(cdn(f.Downloads[0])), ext) {
			return nil, Unsupported
		}
		for side, rule := range f.Env {
			if (side != "client" && side != "server") || (rule != "required" && rule != "optional" && rule != "unsupported") {
				return nil, Unsupported
			}
		}
		if f.Env["client"] == "unsupported" {
			info.ServerOnly++
			continue
		}
		// Only this pinned archive includes this incompatible Fabric build.
		// Its CTOV add-on requires that exact release. Do not replace either.
		if policy.family == "forge" && policy.digest != "" {
			switch f.Path {
			case "mods/friendsandfoes-fabric-mc1.20.1-1.9.3.jar":
				info.Incompatible = append(info.Incompatible, "Friends & Foes")
				continue
			case "mods/ctov-friends-and-foes-compat-2.0.jar":
				info.Incompatible = append(info.Incompatible, "the CTOV Friends & Foes add-on")
				continue
			}
		}
		needed = append(needed, f)
	}
	if len(needed) == 0 && !allowEmpty {
		return nil, Unsupported
	}
	m.Files = needed
	info.Files = needed
	info.Loader, info.LoaderVersion = policy.family, version
	return json.Marshal(m)
}

// Only reviewed, release-specific extras may be omitted. Other
// unexpected entries still stop the import instead of silently changing a pack.
func (c Invitation) SkipExtra(name string) bool {
	if c.Project == "DrK7FwQ7" && c.Release == "rQYtNAVI" {
		return name == "overrides/config/heracles/tutorial.html" || magicBackup.MatchString(name)
	}
	if c.Project != "1KVo5zza" || (c.Release != "TB8JallB" && c.Release != "WeBjFcra") {
		return false
	}
	switch name {
	case "overrides/config/crash_assistant/scripts/log_analysis/blame-mods.jexl",
		"overrides/config/modpack_defaults/config/crash_assistant/scripts/log_analysis/blame-mods.jexl",
		"overrides/resourcepacks/ModMenuHelper.zip":
		return true
	}
	return false
}
func (c Invitation) Normalize(raw []byte) (*Prepared, error) {
	result := new(Prepared)
	// Bound central directory records before archive/zip indexes the input.
	if bytes.Count(raw, []byte("PK\x01\x02")) > 2000 {
		return nil, Unsupported
	}
	z, err := zip.NewReader(bytes.NewReader(raw), int64(len(raw)))
	if err != nil || len(z.File) > 2000 {
		return nil, Unsupported
	}
	// This reviewed archive contains screenshots, menu art, backups and
	// embedded resource ZIPs. Skip them without opening them, even when
	// too large for text settings. Only the exact publisher bytes qualify.
	perfected := false
	if c.Project == "1ocGzRHv" && c.Release == "IFYAmjXO" {
		sum := sha512.Sum512(raw)
		perfected = hex.EncodeToString(sum[:]) == "0c75b9c58bf876ca4d4e012494ef00c511bc61cfc490a3f032fa75004db1a87c74fa82d734db8b452df53fa1977f4aa82e773263db3894b98d8820d723643190"
	}
	var out bytes.Buffer
	target := zip.NewWriter(&out)
	seen := map[string]bool{}
	total := int64(0)
	indexed := false
	for _, f := range z.File {
		name := strings.TrimSuffix(f.Name, "/")
		key := strings.ToLower(name)
		if perfected && name != "modrinth.index.json" && !option(key) {
			result.Skipped = append(result.Skipped, name)
			continue
		}
		if !LocalName(name) || seen[key] || f.Flags&1 != 0 {
			return nil, Unsupported
		}
		seen[key] = true
		if f.FileInfo().IsDir() {
			continue
		}
		index := name == "modrinth.index.json"
		max := int64(2 << 20)
		if index {
			max = 8 << 20
		}
		if !f.Mode().IsRegular() || f.UncompressedSize64 > uint64(max) {
			return nil, Unsupported
		}
		total += int64(f.UncompressedSize64)
		if total > 24<<20 {
			return nil, Unsupported
		}
		if c.SkipExtra(name) {
			result.Skipped = append(result.Skipped, name)
			continue
		}
		if !index && !option(key) {
			return nil, Unsupported
		}
		r, err := f.Open()
		if err != nil {
			return nil, Unsupported
		}
		b, err := io.ReadAll(io.LimitReader(r, max+1))
		r.Close()
		if err != nil || uint64(len(b)) != f.UncompressedSize64 || !utf8.Valid(b) || bytes.IndexByte(b, 0) >= 0 {
			return nil, Unsupported
		}
		if index {
			b, err = c.Index(b, result, false)
			if err != nil {
				return nil, err
			}
			indexed = true
		}
		writer, err := target.Create(name)
		if err != nil {
			return nil, Unsupported
		}
		if _, err = writer.Write(b); err != nil {
			return nil, Unsupported
		}
	}
	if !indexed || target.Close() != nil {
		return nil, Unsupported
	}
	result.Data = out.Bytes()
	return result, nil
}
