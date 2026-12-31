package main

import (
	"archive/zip"
	"bytes"
	"crypto/sha512"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"gameharbor.local/pack-helper/internal/packverify"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"unicode/utf8"
)

const maxCustom = 1 << 20

var (
	curseSlug     = regexp.MustCompile("^[a-z0-9-]{1,100}$")
	customCode    = regexp.MustCompile("^GH2[.]([0-9a-f]{128})$")
	invalidCustom = errors.New("This file is not a supported Game Harbor export. Ask the host to export their pack again.")
)

type extraMod struct {
	Name, SHA512, Side, CurseSlug string
	Size                          int64
	CurseProject, CurseFile       int64
}
type customPack struct {
	downloads                               []string
	index                                   []byte
	minecraft, fabric, code, upload, folder string
	waiting, verified                       []extraMod
	count, serverOnly                       int
	loader, loaderVersion                   string // fabric above is set for Fabric only
}

func customManifest(input []byte, code string) (*customPack, error) {
	match := customCode.FindStringSubmatch(code)
	sum := sha512.Sum512(input)
	if len(match) != 2 || len(input) > maxCustom || hex.EncodeToString(sum[:]) != match[1] {
		return nil, packverify.Mismatch
	}
	if bytes.Count(input, []byte("PK\x01\x02")) > 2 {
		return nil, invalidCustom
	}
	z, e := zip.NewReader(bytes.NewReader(input), int64(len(input)))
	if e != nil || len(z.File) > 2 {
		return nil, invalidCustom
	}
	var index []byte
	var missing []extraMod
	for _, f := range z.File {
		if !f.Mode().IsRegular() || f.Flags&1 != 0 || f.UncompressedSize64 > 2*maxCustom {
			return nil, invalidCustom
		}
		r, e := f.Open()
		if e != nil {
			return nil, invalidCustom
		}
		b, err := io.ReadAll(io.LimitReader(r, 2*maxCustom+1))
		r.Close()
		if err != nil || uint64(len(b)) != f.UncompressedSize64 || !utf8.Valid(b) {
			return nil, invalidCustom
		}
		switch f.Name {
		case "modrinth.index.json":
			if index != nil {
				return nil, invalidCustom
			}
			index = b
		case "game-harbor.missing.json":
			if missing != nil || json.Unmarshal(b, &missing) != nil || missing == nil {
				return nil, invalidCustom
			}
		default:
			return nil, invalidCustom
		}
	}
	var m packverify.Manifest
	if json.Unmarshal(index, &m) != nil || len(m.Files)+len(missing) > 500 {
		return nil, invalidCustom
	}
	game, family, loader, ok := packverify.CustomDependencies(m.Dependencies)
	if !ok {
		return nil, invalidCustom
	}
	p := &customPack{minecraft: game, loader: family, loaderVersion: loader, code: match[1][:12], upload: ticket()}
	if family == "fabric" {
		p.fabric = loader
	}
	hashes := map[string]bool{}
	names := map[string]bool{}
	total := int64(0)
	valid := func(name, hash string, size int64) bool {
		name = strings.ToLower(name)
		if !packverify.LocalName(name) || strings.Contains(name, "/") || !strings.HasSuffix(name, ".jar") || names[name] || hashes[hash] || size <= 0 || size > packverify.MaxPack || !packverify.Hash512.MatchString(hash) || strings.ToLower(hash) != hash {
			return false
		}
		hashes[hash], names[name] = true, true
		total += size
		return total <= 1536<<20
	}
	for _, f := range m.Files {
		if !strings.HasPrefix(f.Path, "mods/") || !valid(f.Path[5:], f.Hashes.SHA512, f.Size) {
			return nil, invalidCustom
		}
	}
	for _, f := range m.Files {
		if f.Env["client"] != "unsupported" {
			p.downloads = append(p.downloads, strings.TrimPrefix(f.Path, "mods/"))
		}
	}
	for _, file := range missing {
		if !valid(file.Name, file.SHA512, file.Size) || file.CurseFile < 0 || file.CurseProject < 0 || (file.CurseFile > 0) != (file.CurseProject > 0) {
			return nil, invalidCustom
		}
		switch file.Side {
		case "server":
			p.serverOnly++
		case "both", "client":
			p.waiting = append(p.waiting, file)
		default:
			return nil, invalidCustom
		}
	}
	info := new(packverify.Prepared)
	c := packverify.Invitation{Project: "Custom " + p.code + "-" + ticket()[:8], Release: p.code, Minecraft: game, LoaderVersion: loader}
	p.index, e = c.CustomIndex(family, index, info, len(m.Files)+len(missing) > 0)
	if e != nil {
		return nil, invalidCustom
	}
	p.serverOnly += info.ServerOnly
	p.count = len(info.Files)
	return p, nil
}

func (p *customPack) cleanup() {
	if p != nil && p.folder != "" {
		os.RemoveAll(p.folder)
		p.folder = ""
	}
}
func (s *session) reset() {
	s.approval = ""
	s.pack = nil
	s.custom.cleanup()
	s.custom = nil
}

// Display-only source hint. Never fetch it, and never use a URL from the pack.
func (mod extraMod) sourceHint() string {
	if mod.CurseProject <= 0 || mod.CurseFile <= 0 || !curseSlug.MatchString(mod.CurseSlug) {
		return ""
	}
	return fmt.Sprintf("https://www.curseforge.com/minecraft/mc-mods/%s/files/%d", mod.CurseSlug, mod.CurseFile)
}

func (s *session) review() result {
	p := s.custom
	if len(p.waiting) > 0 {
		var lines []string
		response := result{"upload": p.upload}
		for _, mod := range p.waiting {
			if hint := mod.sourceHint(); hint != "" {
				response["source:"+mod.Name] = hint
			}
			line := "• " + mod.Name
			if mod.CurseProject > 0 {
				line += fmt.Sprintf(" (CurseForge project %d, file %d)", mod.CurseProject, mod.CurseFile)
			}
			if s.curseKey != "" && mod.hasCurseIDs() {
				response["curse:"+mod.Name] = mod.SHA512
				line += fmt.Sprintf(" · %.2f MiB", float64(mod.Size)/(1<<20))
			}
			lines = append(lines, line)
		}
		response["missing"] = strings.Join(lines, "\n")
		return response
	}
	p.upload = ""
	s.approval = ticket()
	info := result{"title": "Custom modpack", "minecraft": p.minecraft, "fabric": p.fabric, "loader": p.loader, "loaderVersion": p.loaderVersion, "release": p.code, "approval": s.approval,
		"summary": fmt.Sprintf("Modrinth downloads (%d). Verified local mods (%d).", p.count, len(p.verified))}
	info["downloads"] = strings.Join(p.downloads, "\n")
	for _, mod := range p.verified {
		info["summary"] += "\n• " + mod.Name
	}
	if p.serverOnly != 0 {
		info["omissions"] = fmt.Sprintf("Excluded %d server-only files.", p.serverOnly)
	}
	return info
}

// Some Fabric mod descriptions contain literal line breaks or tabs in JSON
// strings. Normalize only the descriptor copy used for validation, never the JAR.
func descriptor(raw []byte) bool {
	if !utf8.Valid(raw) {
		return false
	}
	raw = bytes.TrimPrefix(raw, []byte{0xef, 0xbb, 0xbf})
	inside, escaped := false, false
	for i, ch := range raw {
		if escaped {
			escaped = false
			continue
		}
		if inside && ch == '\\' {
			escaped = true
			continue
		}
		if ch == '"' {
			inside = !inside
			continue
		}
		if inside && (ch == '\n' || ch == '\r' || ch == '\t') {
			raw[i] = ' '
		}
	}
	var info struct{ ID string }
	return json.Unmarshal(raw, &info) == nil && strings.TrimSpace(info.ID) != ""
}
func isFabric(data []byte) bool { return hasDescriptor(data, "fabric.mod.json", descriptor) }

var (
	tomlMods = regexp.MustCompile(`(?m)^[ \t]*\[\[[ \t]*mods[ \t]*\]\]`)
	tomlID   = regexp.MustCompile(`(?m)^[ \t]*modId[ \t]*=[ \t]*["'][a-z][a-z0-9_]{1,63}["']`)
)

func tomlDescriptor(raw []byte) bool {
	return utf8.Valid(raw) && tomlMods.Match(raw) && tomlID.Match(raw)
}

// fits checks for a mod built for this pack's loader family.
func (p *customPack) fits(data []byte) bool {
	switch p.loader {
	case "fabric":
		return isFabric(data)
	case "forge":
		return hasDescriptor(data, "META-INF/mods.toml", tomlDescriptor)
	case "neoforge":
		return hasDescriptor(data, "META-INF/neoforge.mods.toml", tomlDescriptor)
	case "quilt":
		// Never assume that a Fabric-only file works on Quilt.
		return hasDescriptor(data, "quilt.mod.json", quiltDescriptor)
	}
	return false
}

func quiltDescriptor(raw []byte) bool {
	var info struct {
		Loader struct{ ID string } `json:"quilt_loader"`
	}
	return utf8.Valid(raw) && json.Unmarshal(raw, &info) == nil && strings.TrimSpace(info.Loader.ID) != ""
}

func hasDescriptor(data []byte, name string, valid func([]byte) bool) bool {
	if bytes.Count(data, []byte("PK\x01\x02")) > 50000 {
		return false
	}
	z, e := zip.NewReader(bytes.NewReader(data), int64(len(data)))
	if e != nil || len(z.File) > 50000 {
		return false
	}
	found := false
	for _, f := range z.File {
		if f.Name != name {
			continue
		}
		if found || !f.Mode().IsRegular() || f.UncompressedSize64 > 1<<20 {
			return false
		}
		r, err := f.Open()
		if err != nil {
			return false
		}
		data, err := io.ReadAll(io.LimitReader(r, (1<<20)+1))
		r.Close()

		if err != nil || uint64(len(data)) != f.UncompressedSize64 || !valid(data) {
			return false
		}
		found = true
	}
	return found
}

// The uploaded filename never enters a path. Only exact matches get a private
// staging file, and the import is built only after a second, explicit approval.
func (s *session) supply(reader io.Reader, challenge string) result {
	p := s.custom
	if p == nil || challenge == "" || p.upload != challenge || len(p.waiting) == 0 {
		return result{"error": "Check the custom pack again."}
	}
	reject := func(why string) result { r := s.review(); r["error"] = why; return r }
	max := int64(0)
	for _, mod := range p.waiting {
		if mod.Size > max {
			max = mod.Size
		}
	}
	b, e := io.ReadAll(io.LimitReader(reader, max+1))
	if e != nil || int64(len(b)) > max {
		io.Copy(io.Discard, reader)
		return reject("That file is too large. Choose the exact version requested.")
	}
	return s.stage(b, "")
}

// Local picks may match any pending entry. A remote response must match the
// one record the user requested, even if another file would also be valid.
func (s *session) stage(b []byte, expected string) result {
	p := s.custom
	reject := func(why string) result { r := s.review(); r["error"] = why; return r }
	hash := sha512.Sum512(b)
	digest := hex.EncodeToString(hash[:])
	if expected != "" && digest != expected {
		return reject("The CurseForge file doesn’t match this pack. Check the version with your host.")
	}
	for i, mod := range p.waiting {
		if digest != mod.SHA512 || int64(len(b)) != mod.Size {
			continue
		}
		if !p.fits(b) {
			label := map[string]string{"fabric": "Fabric", "forge": "Forge", "neoforge": "NeoForge", "quilt": "Quilt"}[p.loader]
			return reject("The selected file needs a " + label + " mod descriptor. Check the pack with your host.")
		}
		if p.folder == "" {
			var e error
			p.folder, e = os.MkdirTemp(s.cache, "GameHarbor-check-")
			if e != nil {
				return reject("Check your disk space and try again.")
			}
		}
		if os.WriteFile(filepath.Join(p.folder, digest), b, 0600) != nil {
			return reject("Could not save this mod. Check disk space.")
		}
		p.verified = append(p.verified, mod)
		p.waiting = append(p.waiting[:i], p.waiting[i+1:]...)
		return s.review()
	}
	return reject("That file doesn’t match any remaining mod. Check the filename and version.")
}
func (p *customPack) write(dest io.Writer) error {
	if len(p.waiting) > 0 {
		return invalidCustom
	}
	z := zip.NewWriter(dest)
	w, e := z.Create("modrinth.index.json")
	if e != nil {
		return e
	}
	if _, e = w.Write(p.index); e != nil {
		return e
	}
	for _, mod := range p.verified {
		name := "overrides/mods/game-harbor-" + mod.SHA512[:32] + ".jar"
		w, e := z.CreateHeader(&zip.FileHeader{Name: name, Method: zip.Store})
		if e != nil {
			return e
		}
		f, e := os.Open(filepath.Join(p.folder, mod.SHA512))
		if e != nil {
			return e
		}
		hash := sha512.New()
		n, e := io.Copy(io.MultiWriter(hash, w), io.LimitReader(f, mod.Size+1))
		f.Close()
		if e != nil || n != mod.Size || hex.EncodeToString(hash.Sum(nil)) != mod.SHA512 {
			return packverify.Mismatch
		}
	}
	return z.Close()
}
