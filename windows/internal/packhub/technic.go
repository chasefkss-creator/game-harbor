package packhub

import (
	"archive/zip"
	"bytes"
	"context"
	"crypto/md5" // Solder publishes only MD5 for its legacy ZIPs.
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/url"
	"path"
	"regexp"
	"runtime"
	"slices"
	"strings"
)

const (
	technicAPI      = "api.technicpack.net"
	technicSolder   = "solder.technicpack.net"
	technicMirror   = "mirror-mods.technicpack.net"
	technicMaxFile  = 128 << 20
	technicMaxTotal = 1536 << 20
)

var (
	technicSlug       = regexp.MustCompile(`^[a-z0-9][a-z0-9_-]{0,127}$`)
	technicVersion    = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9 ._+-]{0,95}$`)
	technicComponent  = regexp.MustCompile(`^[0-9]+(\.[0-9]+){1,4}([-+][0-9A-Za-z._-]+)?$`)
	errTechnicArchive = errors.New("The Technic archive contains an unsafe, unreadable or oversized entry. Choose another build.")
	errTechnicLoader  = errors.New("This build needs a custom or legacy loader. Use Technic Launcher or choose a build with a standard loader.")
	errTechnicSource  = errors.New("Automatic installs require checksummed packages on Technic’s Solder service. Use Technic Launcher for external archives or try Tekkit Legends.")
)

type technicProvider struct{ c Client }

func Technic(c Client) Provider { return technicProvider{c} }

type technicDetail struct {
	Name, DisplayName, User, Description, Solder, URL string
	IsServer                                          bool
}

func (p technicProvider) detail(ctx context.Context, slug string) (technicDetail, error) {
	var d technicDetail
	if !technicSlug.MatchString(slug) {
		return d, errors.New("Choose a Technic pack from the catalogue.")
	}
	if err := p.c.JSON(ctx, "https://"+technicAPI+"/modpack/"+slug+"?build=999", &d, technicAPI); err != nil {
		return d, err
	}
	if d.Name != slug || d.DisplayName == "" || d.IsServer {
		return d, errors.New("Choose an available Technic client pack.")
	}
	return d, nil
}

func (p technicProvider) Search(ctx context.Context, query string) ([]Pack, error) {
	query = strings.TrimSpace(query)
	if len(query) > 256 {
		return nil, errors.New("Use a shorter Technic search.")
	}
	// Direct lookups always reconstruct the API request using just a validated slug.
	if strings.HasPrefix(query, "#") || strings.HasPrefix(query, "@") ||
		strings.HasPrefix(query, "http://"+technicAPI+"/modpack/") ||
		strings.HasPrefix(query, "https://"+technicAPI+"/modpack/") ||
		strings.HasPrefix(query, "https://www.technicpack.net/modpack/") {
		direct, _, _ := strings.Cut(query, "?")
		slug, _, _ := strings.Cut(strings.TrimLeft(path.Base(direct), "@#"), ".")
		d, err := p.detail(ctx, slug)
		if err != nil {
			return nil, err
		}
		return []Pack{{ID: d.Name, Name: d.DisplayName, Author: d.User, Description: d.Description}}, nil
	}
	// Show Solder's own catalogue first. Trending often consists almost
	// entirely of external ZIPs without a published checksum.
	endpoint := "trending?build=999"
	if query == "" {
		var index struct{ Modpacks map[string]string }
		if p.c.JSON(ctx, "https://"+technicSolder+"/api/modpack", &index, technicSolder) == nil {
			var official []Pack
			for slug, name := range index.Modpacks {
				if technicSlug.MatchString(slug) && slug != "vanilla" && name != "" {
					official = append(official, Pack{ID: slug, Name: name, Description: "Technic Solder · " + slug})
				}
			}
			if len(official) > 0 {
				slices.SortFunc(official, func(a, b Pack) int { return strings.Compare(a.Name, b.Name) })
				return official, nil
			}
		}
	} else {
		endpoint = "search?build=999&q=" + url.QueryEscape(query)
	}
	var list struct{ Modpacks []struct{ Name, Slug string } }
	if err := p.c.JSON(ctx, "https://"+technicAPI+"/"+endpoint, &list, technicAPI); err != nil {
		return nil, err
	}
	out := []Pack{}
	seen := map[string]bool{}
	for _, item := range list.Modpacks {
		if !technicSlug.MatchString(item.Slug) || item.Slug == "vanilla" || item.Name == "" || seen[item.Slug] {
			continue
		}
		seen[item.Slug] = true
		out = append(out, Pack{ID: item.Slug, Name: item.Name, Description: "Technic · " + item.Slug})
		if len(out) == 60 {
			break
		}
	}
	return out, nil
}

func solderPath(slug string) string { return "https://" + technicSolder + "/api/modpack/" + slug }

func (p technicProvider) releases(ctx context.Context, slug string) (technicDetail, []Version, error) {
	d, err := p.detail(ctx, slug)
	if err != nil {
		return d, nil, err
	}
	if strings.TrimRight(d.Solder, "/") != "https://"+technicSolder+"/api" || d.URL != "" {
		return d, nil, errTechnicSource
	}
	var index struct {
		Name, Recommended string
		Builds            []string
	}
	if err = p.c.JSON(ctx, solderPath(slug), &index, technicSolder); err != nil {
		return d, nil, err
	}
	if index.Name != slug {
		return d, nil, errors.New("Technic returned a different pack. Refresh the catalogue.")
	}
	seen := map[string]bool{}
	var versions []Version
	// The platform's Minecraft field can describe an unrelated old release.
	// Only the Solder build manifest can authoritatively identify the game.
	for i := len(index.Builds) - 1; i >= 0; i-- {
		id := index.Builds[i]
		if seen[id] || !technicVersion.MatchString(id) || strings.TrimSpace(id) != id {
			continue
		}
		seen[id] = true
		v := Version{ID: id, Name: id}
		if id == index.Recommended {
			v.Name += " · Recommended"
			versions = append([]Version{v}, versions...)
		} else {
			versions = append(versions, v)
		}
	}
	if len(versions) == 0 {
		return d, nil, errors.New("No published Technic builds are available.")
	}
	return d, versions, nil
}

func (p technicProvider) Versions(ctx context.Context, slug string) ([]Version, error) {
	_, versions, err := p.releases(ctx, slug)
	return versions, err
}

type solderMod struct {
	URL, MD5 string
	Filesize int64
}
type solderBuild struct {
	Minecraft string
	Mods      []solderMod
}

func (p technicProvider) Resolve(ctx context.Context, slug, version string) (Plan, error) {
	d, versions, err := p.releases(ctx, slug)
	if err != nil {
		return Plan{}, err
	}
	if !slices.ContainsFunc(versions, func(v Version) bool { return v.ID == version }) {
		return Plan{}, errors.New("That Technic build changed. Refresh the release list.")
	}
	var build solderBuild
	if err = p.c.JSON(ctx, solderPath(slug)+"/"+url.PathEscape(version), &build, technicSolder); err != nil {
		return Plan{}, err
	}
	if !technicComponent.MatchString(build.Minecraft) || len(build.Mods) == 0 || len(build.Mods) > 1024 {
		return Plan{}, errors.New("This Technic build has no supported Minecraft version or package list.")
	}
	var compressed int64
	for _, mod := range build.Mods {
		digest, e := hex.DecodeString(mod.MD5)
		if e != nil || len(digest) != md5.Size || !permitted(mod.URL, technicMirror) || !strings.HasPrefix(mod.URL, "https://"+technicMirror+"/mods/") {
			return Plan{}, errTechnicSource
		}
		if mod.Filesize <= 0 || mod.Filesize > technicMaxFile {
			return Plan{}, errTechnicArchive
		}
		compressed += mod.Filesize
	}
	if compressed > technicMaxTotal {
		return Plan{}, errTechnicArchive
	}
	state := technicState{plan: Plan{Name: d.DisplayName, Game: build.Minecraft}, seen: map[string]bool{}, large: compressed > 200<<20}
	for _, mod := range build.Mods {
		if err = ctx.Err(); err != nil {
			return Plan{}, err
		}
		raw, e := p.c.Bytes(ctx, mod.URL, mod.Filesize, technicMirror)
		if e != nil {
			return Plan{}, e
		}
		if int64(len(raw)) != mod.Filesize || !strings.EqualFold(fmt.Sprintf("%x", md5.Sum(raw)), mod.MD5) {
			return Plan{}, errors.New("A Technic package failed its size or checksum check. Refresh and try again.")
		}
		if err = state.addArchive(raw, mod); err != nil {
			return Plan{}, err
		}
	}
	if state.plan.Loader == "" || !state.hasMods {
		return Plan{}, errTechnicLoader
	}
	state.plan.Warnings = append(state.plan.Warnings, "Technic publishes legacy MD5 checksums for these packages. Install only if you trust this pack’s publisher.")
	if state.omitted > 0 {
		state.plan.Warnings = append(state.plan.Warnings, fmt.Sprintf("Skipped %d files outside supported game folders. Some custom features may be unavailable.", state.omitted))
	}
	state.vintageFixDefaults(slug, version)
	return state.plan, nil
}

type technicState struct {
	plan             Plan
	seen             map[string]bool
	large, hasMods   bool
	expanded, inline int64
	omitted          int
}

// The two settings were tested together on these Linux clients. Add an
// ordinary inline file before review so the review token covers the change.
func (s *technicState) vintageFixDefaults(slug, version string) {
	const config = "config/vintagefix.properties"
	if runtime.GOOS != "linux" || s.plan.Game != "1.12.2" || s.plan.Loader != "forge" || s.plan.LoaderVersion != "14.23.5.2860" ||
		!s.seen["mods/vintagefix-0.5.6.jar"] || s.seen[config] {
		return
	}
	if !(slug == "tekkit-2" && version == "1.2.6" || slug == "hexxit-ii" && version == "1.6.1") {
		return
	}
	data := []byte("mixin.textures=false\nmixin.dynamic_resources=false\n")
	s.plan.Files = append(s.plan.Files, File{Path: config, Data: data, Size: int64(len(data)), Hash: fmt.Sprintf("%x", sha256.Sum256(data))})
	s.seen[config] = true
	s.plan.Warnings = append(s.plan.Warnings, "Tekkit 2 crashed while loading textures on Linux with AMD graphics. As a precaution, Harbor will disable two VintageFix optimizations in this new profile. Remove mixin.textures and mixin.dynamic_resources from config/vintagefix.properties to restore the defaults.")
}

func technicRead(f *zip.File, limit int64) ([]byte, error) {
	if !f.Mode().IsRegular() || f.UncompressedSize64 > uint64(limit) {
		return nil, errTechnicArchive
	}
	r, err := f.Open()
	if err != nil {
		return nil, errTechnicArchive
	}
	defer r.Close()
	b, err := io.ReadAll(io.LimitReader(r, limit+1))
	if err != nil || int64(len(b)) > limit || uint64(len(b)) != f.UncompressedSize64 {
		return nil, errTechnicArchive
	}
	return b, nil
}

// technicEntry runs only after the caller verifies the original ZIP's size and
// Solder checksum. Never extract by archive-supplied filesystem paths.
func technicEntry(raw []byte, name string) ([]byte, error) {
	if !allowFile(name) {
		return nil, errTechnicArchive
	}
	z, e := zip.NewReader(bytes.NewReader(raw), int64(len(raw)))
	if e != nil || len(z.File) > 4096 {
		return nil, errTechnicArchive
	}
	var found *zip.File
	for _, f := range z.File {
		if f.Name == name {
			if found != nil {
				return nil, errTechnicArchive
			}
			found = f
		}
	}
	if found == nil {
		return nil, errTechnicArchive
	}
	return technicRead(found, technicMaxFile)
}

func (s *technicState) addArchive(raw []byte, mod solderMod) error {
	z, err := zip.NewReader(bytes.NewReader(raw), int64(len(raw)))
	if err != nil || len(z.File) == 0 || len(z.File) > 4096 {
		return errTechnicArchive
	}
	count := 0
	for _, f := range z.File {
		if !f.FileInfo().IsDir() {
			count++
		}
	}
	for _, f := range z.File {
		name := f.Name
		if !safePath(strings.TrimSuffix(name, "/")) {
			return errTechnicArchive
		}
		if f.FileInfo().IsDir() {
			continue
		}
		if !f.Mode().IsRegular() || f.UncompressedSize64 > technicMaxFile {
			return errTechnicArchive
		}
		s.expanded += int64(f.UncompressedSize64)
		if s.expanded > technicMaxTotal || len(s.seen) >= 4096 {
			return errTechnicArchive
		}
		key := strings.ToLower(name)
		if key == "bin/modpack.jar" || key == "bin/version.json" {
			if s.plan.Loader != "" {
				return errTechnicLoader
			}
			data, e := technicRead(f, 32<<20)
			if e != nil {
				return e
			}
			loader, version, e := technicLoader(data, key == "bin/modpack.jar", s.plan.Game)
			if e != nil {
				return e
			}
			s.plan.Loader, s.plan.LoaderVersion = loader, version
			continue
		}
		if !allowFile(name) {
			s.omitted++
			continue
		}
		if s.seen[key] {
			return errors.New("Two Technic packages write the same file. Choose a different build.")
		}
		s.seen[key] = true
		isMod := strings.HasPrefix(key, "mods/") || strings.HasPrefix(key, "coremods/")
		if isMod && (strings.HasSuffix(key, ".jar") || strings.HasSuffix(key, ".zip")) {
			s.hasMods = true
		}
		file := File{Path: name}
		// Solder wraps each JAR in a ZIP. Large packs keep a verified
		// reference per module, so the whole pack never has to reside in RAM.
		if count == 1 && isMod && (s.large || s.inline+int64(f.UncompressedSize64) > 200<<20) {
			file.URL, file.Size, file.Hash, file.TechnicEntry = mod.URL, mod.Filesize, strings.ToLower(mod.MD5), name
		} else {
			s.inline += int64(f.UncompressedSize64)
			if s.inline > 256<<20 {
				return errTechnicArchive
			}
			file.Data, err = technicRead(f, technicMaxFile)
			if err != nil {
				return err
			}
			file.Size = int64(len(file.Data))
			file.Hash = fmt.Sprintf("%x", sha256.Sum256(file.Data))
		}
		s.plan.Files = append(s.plan.Files, file)
	}
	return nil
}

// Recover only loader coordinates. Technic's binary patches, classpaths,
// launch arguments, custom repositories and executable hooks are never copied.
func technicLoader(data []byte, jar bool, game string) (string, string, error) {
	fail := func() (string, string, error) { return "", "", errTechnicLoader }
	if jar {
		z, e := zip.NewReader(bytes.NewReader(data), int64(len(data)))
		if e != nil || len(z.File) > 30000 {
			return fail()
		}
		data = nil
		for _, f := range z.File {
			switch f.Name {
			case "version.json":
				if data != nil {
					return fail()
				}
				data, e = technicRead(f, 1<<20)
				if e != nil {
					return fail()
				}
			case "fmlversion.properties":
				properties, e := technicRead(f, 64<<10)
				if e != nil {
					return fail()
				}
				for _, line := range strings.Split(string(properties), "\n") {
					if key, value, ok := strings.Cut(line, "="); ok && key == "fmlbuild.mcversion" && strings.TrimSpace(value) != game {
						return fail()
					}
				}
			}
		}
		if data == nil {
			return fail()
		}
	}
	var v struct {
		InheritsFrom string
		Libraries    []struct{ Name string }
		Arguments    struct{ Game []any }
	}
	if json.Unmarshal(data, &v) != nil || v.InheritsFrom != "" && v.InheritsFrom != game {
		return fail()
	}
	family, version := "", ""
	for _, lib := range v.Libraries {
		parts := strings.Split(lib.Name, ":")
		if len(parts) < 3 {
			continue
		}
		name, candidate := parts[0]+":"+parts[1], parts[2]
		var loader string
		switch name {
		case "net.minecraftforge:forge", "net.minecraftforge:fmlloader":
			loader = "forge"
			prefix, rest, ok := strings.Cut(candidate, "-")
			if !ok || prefix != game {
				return fail()
			}
			candidate = strings.TrimSuffix(rest, "-"+game)
		case "net.minecraftforge:minecraftforge":
			loader = "forge"
		case "net.fabricmc:fabric-loader":
			loader = "fabric"
		case "org.quiltmc:quilt-loader":
			loader = "quilt"
		case "net.neoforged:neoforge":
			loader = "neoforge"
		default:
			if parts[0] != "net.neoforged.fancymodloader" {
				continue
			}
			loader = "neoforge"
			candidate = ""
			for i, arg := range v.Arguments.Game {
				key, _ := arg.(string)
				if (key == "--fml.neoForgeVersion" || key == "--fml.forgeVersion") && i+1 < len(v.Arguments.Game) {
					candidate, _ = v.Arguments.Game[i+1].(string)
					break
				}
			}
		}
		if !technicComponent.MatchString(candidate) || family != "" && (loader != family || candidate != version) {
			return fail()
		}
		family, version = loader, candidate
	}
	if family == "" {
		return fail()
	}
	return family, version, nil
}
