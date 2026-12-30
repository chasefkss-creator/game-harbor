package packhub

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"sync/atomic"
)

const (
	ftbHost   = "api.modpacks.ch"
	ftbBase   = "https://" + ftbHost + "/public/modpack/"
	ftbCFHost = "api.curseforge.com"
	ftbCFBase = "https://" + ftbCFHost + "/v1/mods/"
)

type ftb struct{ c Client }

// FTB resolves public Feed The Beast packs. Pack and version IDs are numeric.
func FTB(c Client) Provider { return &ftb{c: c} }

type ftbStatus struct {
	Status  string `json:"status"`
	Message string `json:"message"`
}

func (s ftbStatus) problem() error {
	if s.Status == "" || strings.EqualFold(s.Status, "success") {
		return nil
	}
	return fmt.Errorf("FTB returned %s: %s", s.Status, adapterFirst(s.Message, "no details"))
}

type ftbList struct {
	ftbStatus
	Packs []adapterText `json:"packs"`
}

type ftbTarget struct {
	Name    string      `json:"name"`
	Type    string      `json:"type"`
	Version adapterText `json:"version"`
}

type ftbPack struct {
	ftbStatus
	ID          adapterText `json:"id"`
	Name        string      `json:"name"`
	Synopsis    string      `json:"synopsis"`
	Description string      `json:"description"`
	Private     bool        `json:"private"`
	Authors     []struct {
		Name string `json:"name"`
	} `json:"authors"`
	Versions []struct {
		ID      adapterText `json:"id"`
		Name    string      `json:"name"`
		Type    string      `json:"type"`
		Updated int64       `json:"updated"`
		Private bool        `json:"private"`
		Targets []ftbTarget `json:"targets"`
	} `json:"versions"`
}

type ftbFile struct {
	Path       string `json:"path"`
	Name       string `json:"name"`
	URL        string `json:"url"`
	SHA1       string `json:"sha1"`
	Size       int64  `json:"size"`
	Type       string `json:"type"`
	ServerOnly bool   `json:"serveronly"`
	Optional   bool   `json:"optional"`
	CurseForge *struct {
		Project adapterText `json:"project"`
		File    adapterText `json:"file"`
	} `json:"curseforge"`
}

type ftbVersion struct {
	ftbStatus
	Parent  adapterText `json:"parent"`
	Targets []ftbTarget `json:"targets"`
	Files   []ftbFile   `json:"files"`
}

func ftbID(id string) error {
	if n, err := strconv.ParseUint(id, 10, 63); err != nil || n == 0 {
		return fmt.Errorf("invalid FTB ID %q", id)
	}
	return nil
}

func (f *ftb) list(ctx context.Context, route string) ([]adapterText, error) {
	var l ftbList
	if err := f.c.JSON(ctx, ftbBase+route, &l, ftbHost); err != nil {
		return nil, fmt.Errorf("FTB pack list: %w", err)
	}
	return l.Packs, l.problem()
}

func (f *ftb) pack(ctx context.Context, id string) (ftbPack, error) {
	if err := ftbID(id); err != nil {
		return ftbPack{}, err
	}
	var p ftbPack
	if err := f.c.JSON(ctx, ftbBase+id, &p, ftbHost); err != nil {
		return ftbPack{}, fmt.Errorf("FTB pack %s: %w", id, err)
	}
	if err := p.problem(); err != nil {
		return ftbPack{}, err
	}
	if p.Private || p.Name == "" {
		return ftbPack{}, fmt.Errorf("FTB pack %s is not public", id)
	}
	return p, nil
}

func (f *ftb) Search(ctx context.Context, query string) ([]Pack, error) {
	query = strings.TrimSpace(query)
	var ids []adapterText
	var err error
	filter := ""
	switch {
	case query == "":
		ids, err = f.list(ctx, "popular/installs/24")
	case ftbID(query) == nil:
		ids = []adapterText{adapterText(query)}
	default:
		ids, err = f.list(ctx, "search/24?term="+url.QueryEscape(query))
	}
	if err != nil {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		// The full list is short, so match names locally if the query route fails.
		if ids, err = f.list(ctx, "all"); err != nil {
			return nil, err
		}
		filter = query
	}
	packs := make([]ftbPack, len(ids))
	errs := make([]error, len(ids))
	if err := adapterEach(ctx, len(ids), func(i int) { packs[i], errs[i] = f.pack(ctx, string(ids[i])) }); err != nil {
		return nil, err
	}
	out := []Pack{}
	loaded := false
	for i, p := range packs {
		loaded = loaded || errs[i] == nil
		if errs[i] != nil || len(p.Versions) == 0 || !adapterMatches(p.Name, filter) {
			continue
		}
		var authors []string
		for _, a := range p.Authors {
			if a.Name != "" {
				authors = append(authors, a.Name)
			}
		}
		out = append(out, Pack{
			ID: string(ids[i]), Name: p.Name, Author: strings.Join(authors, ", "),
			Description: adapterPlain(adapterFirst(p.Synopsis, p.Description)),
		})
	}
	if !loaded && len(errs) > 0 { // report an outage, not an empty result
		return nil, errs[0]
	}
	return out, nil
}

func (f *ftb) Versions(ctx context.Context, id string) ([]Version, error) {
	p, err := f.pack(ctx, id)
	if err != nil {
		return nil, err
	}
	sort.SliceStable(p.Versions, func(i, j int) bool { return p.Versions[i].Updated > p.Versions[j].Updated })
	out := make([]Version, 0, len(p.Versions))
	for _, v := range p.Versions {
		if v.Private {
			continue
		}
		name := v.Name
		if v.Type != "" && !strings.EqualFold(v.Type, "release") {
			name += " (" + strings.ToLower(v.Type) + ")"
		}
		// A version with an unknown loader is still listed. Resolve explains the problem.
		game, loader, _, _ := ftbTargets(v.Targets)
		out = append(out, Version{ID: string(v.ID), Name: name, Game: game, Loader: loader})
	}
	return out, nil
}

func ftbTargets(targets []ftbTarget) (game, loader, version string, err error) {
	loader = "vanilla"
	for _, t := range targets {
		switch strings.ToLower(t.Type) {
		case "game":
			if strings.EqualFold(t.Name, "minecraft") {
				game = string(t.Version)
			}
		case "modloader":
			loader, version = strings.ToLower(t.Name), string(t.Version)
		}
	}
	version = adapterLoaderVersion(version, game)
	switch loader {
	case "vanilla":
	case "forge", "neoforge", "fabric", "quilt":
		if version == "" {
			err = fmt.Errorf("the FTB manifest has no %s version", loader)
		}
	default:
		err = fmt.Errorf("FTB loader %q is not supported", loader)
	}
	if game == "" {
		err = errors.New("the FTB manifest has no Minecraft version")
	}
	return game, loader, version, err
}

func (f *ftb) Resolve(ctx context.Context, id, version string) (Plan, error) {
	if err := ftbID(version); err != nil {
		return Plan{}, err
	}
	p, err := f.pack(ctx, id)
	if err != nil {
		return Plan{}, err
	}
	var v ftbVersion
	if err := f.c.JSON(ctx, ftbBase+id+"/"+version, &v, ftbHost); err != nil {
		return Plan{}, fmt.Errorf("%s manifest: %w", p.Name, err)
	}
	if err := v.problem(); err != nil {
		return Plan{}, err
	}
	if v.Parent != "" && v.Parent != "0" && string(v.Parent) != id {
		return Plan{}, fmt.Errorf("version %s does not belong to %s", version, p.Name)
	}
	plan := Plan{Name: p.Name, ManagedType: "ftb", ManagedID: id, ManagedVersion: version}
	if plan.Game, plan.Loader, plan.LoaderVersion, err = ftbTargets(v.Targets); err != nil {
		return Plan{}, err
	}

	resolved := make([]File, len(v.Files))
	var curse []int // files with a CurseForge reference and no link
	for i, m := range v.Files {
		if m.ServerOnly {
			continue
		}
		if strings.EqualFold(m.Type, "cf-extract") {
			continue // unpacked below
		}
		dest, err := adapterPath(m.Path, m.Name)
		if err != nil {
			return Plan{}, err
		}
		resolved[i] = File{Path: dest, Hash: adapterHash(m.SHA1), Size: max(m.Size, 0), Optional: m.Optional}
		if m.URL != "" {
			if resolved[i].URL, err = adapterURL(m.URL); err != nil {
				return Plan{}, fmt.Errorf("%s: %w", dest, err)
			}
			continue
		}
		if m.CurseForge == nil || ftbID(string(m.CurseForge.Project)) != nil || ftbID(string(m.CurseForge.File)) != nil {
			return Plan{}, fmt.Errorf("%s has no download source", dest)
		}
		curse = append(curse, i)
	}
	if len(curse) > 0 {
		var failures atomic.Int32
		err := adapterEach(ctx, len(curse), func(n int) {
			i := curse[n]
			ref := v.Files[i].CurseForge
			f.curseForge(ctx, string(ref.Project), string(ref.File), &resolved[i], &failures)
		})
		if err != nil {
			return Plan{}, err
		}
		if failures.Load() > 0 {
			plan.Warnings = append(plan.Warnings, "CurseForge lookup failed for some files, so they need a manual download.")
		}
	}

	var files adapterFiles
	budget := int64(adapterInlineLimit)
	// Archived overrides come first so that individually listed files win.
	for _, m := range v.Files {
		if m.ServerOnly || !strings.EqualFold(m.Type, "cf-extract") {
			continue
		}
		if err := f.overrides(ctx, m, &budget, &files); err != nil {
			return Plan{}, fmt.Errorf("%s: %w", m.Name, err)
		}
	}
	for _, r := range resolved {
		if r.Path != "" {
			files.add(r)
		}
	}
	plan.Files = files.list
	plan.Warnings = append(plan.Warnings, files.warnings()...)
	return plan, nil
}

// overrides unpacks a CurseForge-format archive listed as a single manifest file.
func (f *ftb) overrides(ctx context.Context, m ftbFile, budget *int64, files *adapterFiles) error {
	link, err := adapterURL(m.URL)
	if err != nil {
		return err
	}
	blob, err := f.c.Bytes(ctx, link, adapterArchiveLimit, adapterArchiveHosts...)
	if err != nil {
		return err
	}
	if hash := adapterHash(m.SHA1); hash == "" {
		files.unverified++
	} else if err := adapterVerify(blob, hash); err != nil {
		return err
	}
	_, err = adapterUnzip(blob, "overrides", "", m.Optional, budget, files)
	return err
}

// curseForge fills in the download for a CurseForge reference. Without a key, or
// when the author disallows third-party downloads, it leaves a manual link.
func (f *ftb) curseForge(ctx context.Context, project, file string, dst *File, failures *atomic.Int32) {
	dst.Manual = "https://www.curseforge.com/projects/" + project
	if f.c.Key == "" || failures.Load() >= 3 {
		return
	}
	var info struct {
		Data struct {
			URL    string `json:"downloadUrl"`
			Size   int64  `json:"fileLength"`
			Hashes []struct {
				Value string `json:"value"`
			} `json:"hashes"`
		} `json:"data"`
	}
	if err := f.c.JSON(ctx, ftbCFBase+project+"/files/"+file, &info, ftbCFHost); err != nil {
		failures.Add(1)
		return
	}
	if dst.Size == 0 {
		dst.Size = max(info.Data.Size, 0)
	}
	if dst.Hash == "" {
		for _, h := range info.Data.Hashes { // prefer SHA-1 to MD5
			if v := adapterHash(h.Value); len(v) > len(dst.Hash) {
				dst.Hash = v
			}
		}
	}
	if link, err := adapterURL(info.Data.URL); err == nil {
		dst.URL, dst.Manual = link, ""
		return
	}
	var mod struct {
		Data struct {
			Links struct {
				Website string `json:"websiteUrl"`
			} `json:"links"`
		} `json:"data"`
	}
	if err := f.c.JSON(ctx, ftbCFBase+project, &mod, ftbCFHost); err != nil {
		return // the project page above still works
	}
	if page, err := url.Parse(mod.Data.Links.Website); err == nil && page.Scheme == "https" && page.Host == "www.curseforge.com" {
		dst.Manual = strings.TrimRight(page.String(), "/") + "/files/" + file
	}
}
