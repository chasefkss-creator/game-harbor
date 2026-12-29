// Verify the invitation against the publisher before giving a clean archive to Prism.
package main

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

const api = "https://api.modrinth.com/v2/"
const maxPack = 256 << 20

var (
	codePattern = regexp.MustCompile(`(?:^|[^A-Za-z0-9_])GH1\.([A-Za-z0-9]{8})\.([A-Za-z0-9]{8})\.(1\.20\.[56]|1\.21(?:\.[1-9][0-9]?)?|26\.[1-9][0-9]?(?:\.[1-9][0-9]?)?)\.(0\.[0-9]{1,3}\.[0-9]{1,3})\.([0-9a-f]{128})(?:$|[^a-zA-Z0-9_])`)
	cdnPath     = regexp.MustCompile("^/data/[A-Za-z0-9]{8}/versions/(?:[A-Za-z0-9]{8}|[0-9]{1,10}(?:[.][0-9]{1,10}){1,6}(?:[+][0-9]{1,10}(?:[.][0-9]{1,10}){0,6})?)/[^/]+$")
	safePart    = regexp.MustCompile("^[a-zA-Z0-9_+@() .\\[\\],!~&'§-]{1,160}$")
	hash1       = regexp.MustCompile("^[0-9a-fA-F]{40}$")
	hash512     = regexp.MustCompile("^[0-9a-fA-F]{128}$")
	unsupported = errors.New("This release contains unsupported files or settings. Review its exact release on Modrinth before deciding whether to import manually.")
	mismatch    = errors.New("The pack does not match the invite. Ask the host for a fresh code.")
	unavailable = errors.New("Could not check the pack with Modrinth. Check your connection and try again.")
)

type invitation struct{ Project, Release, Minecraft, Fabric, Digest string }

func parse(text string) (invitation, error) {
	m := codePattern.FindStringSubmatch(text)
	if len(m) != 6 || strings.Count(text, "GH1.") != 1 || strings.Contains(text, "GH2.") {
		return invitation{}, errors.New("Paste one complete Game Harbor code beginning with GH1.")
	}
	return invitation{m[1], m[2], m[3], m[4], m[5]}, nil
}
func (c invitation) page() string {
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
func localName(name string) bool {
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
	if e != nil || strings.ContainsAny(raw, "#\\") || u.Scheme != "https" || u.Host != "cdn.modrinth.com" || u.User != nil || u.RawQuery != "" || u.ForceQuery || u.Fragment != "" || !cdnPath.MatchString(u.Path) || !localName(u.Path[1:]) {
		return ""
	}
	return u.Path
}

type hashPair struct {
	SHA1   string `json:"sha1"`
	SHA512 string `json:"sha512"`
}
type entry struct {
	Path      string            `json:"path"`
	Downloads []string          `json:"downloads"`
	Hashes    hashPair          `json:"hashes"`
	Size      int64             `json:"fileSize"`
	Env       map[string]string `json:"env,omitempty"`
}
type manifest struct {
	Format       int               `json:"formatVersion"`
	Game         string            `json:"game"`
	Name         string            `json:"name"`
	Version      string            `json:"versionId"`
	Dependencies map[string]string `json:"dependencies"`
	Files        []entry           `json:"files"`
}

type prepared struct {
	data       []byte
	skipped    []string
	serverOnly int
	count      int
}

func (p *prepared) omissions() string {
	var lines []string
	if p.serverOnly > 0 {
		lines = append(lines, fmt.Sprintf("Files for the server only (%d).", p.serverOnly))
	}
	if len(p.skipped) > 0 {
		lines = append(lines, "These bundled extras are excluded. Crash reports or menu artwork may look different.")
		for _, name := range p.skipped {
			lines = append(lines, "• "+name)
		}
	}
	return strings.Join(lines, "\n")
}

func (c invitation) check(client *http.Client) (string, *prepared, error) {
	data, err := download(client, api+"project/"+c.Project, 2<<20)
	if err != nil {
		return "", nil, err
	}
	var p struct {
		ID, Status, Title string
		Type              string `json:"project_type"`
	}
	if json.Unmarshal(data, &p) != nil || p.ID != c.Project || p.Type != "modpack" || p.Status != "approved" || p.Title == "" || len(p.Title) > 512 {
		return "", nil, mismatch
	}
	data, err = download(client, api+"version/"+c.Release, 4<<20)
	if err != nil {
		return "", nil, err
	}
	var v struct {
		ID, Status string
		Project    string   `json:"project_id"`
		Minecraft  []string `json:"game_versions"`
		Loaders    []string
		Files      []struct {
			URL, Filename string
			Size          int64
			Primary       bool
			Hashes        hashPair
		}
	}
	if json.Unmarshal(data, &v) != nil || v.ID != c.Release || v.Project != c.Project || v.Status != "listed" || !slices.Contains(v.Minecraft, c.Minecraft) || !slices.Contains(v.Loaders, "fabric") {
		return "", nil, mismatch
	}
	var path string
	var size int64
	for _, f := range v.Files {
		if !f.Primary {
			continue
		}
		if path != "" || !strings.HasSuffix(f.Filename, ".mrpack") || cdn(f.URL) != "/data/"+c.Project+"/versions/"+c.Release+"/"+f.Filename || f.Size <= 0 || f.Size > maxPack || strings.ToLower(f.Hashes.SHA512) != c.Digest {
			return "", nil, mismatch
		}
		path = f.URL
		size = f.Size
	}
	if path == "" {
		return "", nil, mismatch
	}
	raw, err := download(client, path, size)
	if err != nil {
		return "", nil, err
	}
	sum := sha512.Sum512(raw)
	if int64(len(raw)) != size || hex.EncodeToString(sum[:]) != c.Digest {
		return "", nil, mismatch
	}
	clean, err := c.normalize(raw)
	return p.Title, clean, err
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
func (c invitation) index(raw []byte, info *prepared, allowEmpty bool) ([]byte, error) {
	var m manifest
	if json.Unmarshal(raw, &m) != nil || m.Format != 1 || m.Game != "minecraft" || len(m.Dependencies) != 2 || m.Dependencies["minecraft"] != c.Minecraft || m.Dependencies["fabric-loader"] != c.Fabric {
		return nil, mismatch
	}
	if m.Files == nil || len(m.Files) > 1500 {
		return nil, unsupported
	}
	// Normalize the display name as well. Only IDs from the invitation enter Prism.
	m.Name = "Game Harbor " + c.Project
	m.Version = c.Release
	paths := map[string]bool{}
	var total int64
	needed := make([]entry, 0, len(m.Files))
	for _, f := range m.Files {
		dest := strings.ToLower(f.Path)
		// Preserve the publisher's disabled marker even if the manifest marks
		// the mod required. The CDN still serves a .jar. Reserve both spellings
		// so enabling a disabled mod in Prism cannot overwrite a sibling.
		target := dest
		if strings.HasPrefix(dest, "mods/") && strings.HasSuffix(dest, ".jar.disabled") {
			target = strings.TrimSuffix(dest, ".disabled")
		}
		if paths[target] || !localName(f.Path) || strings.Count(f.Path, "/") != 1 || f.Size <= 0 || f.Size > maxPack || !hash1.MatchString(f.Hashes.SHA1) || !hash512.MatchString(f.Hashes.SHA512) || len(f.Downloads) != 1 {
			return nil, unsupported
		}
		paths[target] = true
		total += f.Size
		if total > 2<<30 {
			return nil, unsupported
		}
		ext := ".jar"
		if strings.HasPrefix(dest, "resourcepacks/") || strings.HasPrefix(dest, "shaderpacks/") {
			ext = ".zip"
		} else if !strings.HasPrefix(dest, "mods/") {
			return nil, unsupported
		}
		if !strings.HasSuffix(target, ext) || !strings.HasSuffix(strings.ToLower(cdn(f.Downloads[0])), ext) {
			return nil, unsupported
		}
		for side, rule := range f.Env {
			if (side != "client" && side != "server") || (rule != "required" && rule != "optional" && rule != "unsupported") {
				return nil, unsupported
			}
		}
		if f.Env["client"] == "unsupported" {
			info.serverOnly++
			continue
		}
		needed = append(needed, f)
	}
	if len(needed) == 0 && !allowEmpty {
		return nil, unsupported
	}
	m.Files = needed
	info.count = len(needed)
	return json.Marshal(m)
}

// Only the three extras reviewed for these two releases may be omitted. Other
// unexpected entries still stop the import instead of silently changing a pack.
func (c invitation) skipExtra(name string) bool {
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
func (c invitation) normalize(raw []byte) (*prepared, error) {
	result := new(prepared)
	// Bound central directory records before archive/zip indexes the input.
	if bytes.Count(raw, []byte("PK\x01\x02")) > 2000 {
		return nil, unsupported
	}
	z, err := zip.NewReader(bytes.NewReader(raw), int64(len(raw)))
	if err != nil || len(z.File) > 2000 {
		return nil, unsupported
	}
	var out bytes.Buffer
	target := zip.NewWriter(&out)
	seen := map[string]bool{}
	total := int64(0)
	indexed := false
	for _, f := range z.File {
		name := strings.TrimSuffix(f.Name, "/")
		key := strings.ToLower(name)
		if !localName(name) || seen[key] || f.Flags&1 != 0 {
			return nil, unsupported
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
			return nil, unsupported
		}
		total += int64(f.UncompressedSize64)
		if total > 24<<20 {
			return nil, unsupported
		}
		if c.skipExtra(name) {
			result.skipped = append(result.skipped, name)
			continue
		}
		if !index && !option(key) {
			return nil, unsupported
		}
		r, err := f.Open()
		if err != nil {
			return nil, unsupported
		}
		b, err := io.ReadAll(io.LimitReader(r, max+1))
		r.Close()
		if err != nil || uint64(len(b)) != f.UncompressedSize64 || !utf8.Valid(b) || bytes.IndexByte(b, 0) >= 0 {
			return nil, unsupported
		}
		if index {
			b, err = c.index(b, result, false)
			if err != nil {
				return nil, err
			}
			indexed = true
		}
		writer, err := target.Create(name)
		if err != nil {
			return nil, unsupported
		}
		if _, err = writer.Write(b); err != nil {
			return nil, unsupported
		}
	}
	if !indexed || target.Close() != nil {
		return nil, unsupported
	}
	result.data = out.Bytes()
	return result, nil
}
