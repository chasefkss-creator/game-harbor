package packhub

import (
	"context"
	"crypto/sha512"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"net/url"
	"path"
	"regexp"
	"slices"
	"strings"
)

const mrAPI = "https://api.modrinth.com/v2/"

var (
	mrLegacyNumber = regexp.MustCompile("^[0-9]+([.][0-9]+)+([+][0-9]+([.][0-9]+)*)?$")
	mrID           = regexp.MustCompile("^[a-zA-Z0-9]{8}$")
	mrFilePath     = regexp.MustCompile("^/data/([a-zA-Z0-9]{8})/versions/([^/]+)/([^/]+)$")
	mrGitHubPath   = regexp.MustCompile("^/[a-zA-Z0-9_.-]+/[a-zA-Z0-9_.-]+/releases/download/[^/]+/[^/]+$")
	mrErr          = errors.New("Choose a published Modrinth client pack and version.")
)

type modrinthPacks struct{ Client }

func Modrinth(c Client) Provider { return modrinthPacks{c} }

func (p modrinthPacks) Search(ctx context.Context, q string) ([]Pack, error) {
	if len(q) > 400 {
		return nil, mrErr
	}
	params := url.Values{"query": {strings.TrimSpace(q)}, "limit": {"30"}, "facets": {"[[\"project_type:modpack\"]]"}}
	var data struct {
		Hits []struct {
			Project                    string `json:"project_id"`
			Type                       string `json:"project_type"`
			Title, Description, Author string
		}
	}
	if err := p.JSON(ctx, mrAPI+"search?"+params.Encode(), &data, "api.modrinth.com"); err != nil {
		return nil, err
	}
	out := []Pack{}
	for _, hit := range data.Hits[:min(len(data.Hits), 30)] {
		if hit.Type != "modpack" || !mrID.MatchString(hit.Project) {
			continue
		}
		out = append(out, Pack{ID: hit.Project, Name: packLabel(hit.Title, 120), Description: packLabel(hit.Description, 300), Author: packLabel(hit.Author, 80)})
	}
	return out, nil
}

type mrRelease struct {
	ID, Name, Status string
	Number           string   `json:"version_number"`
	Project          string   `json:"project_id"`
	Games            []string `json:"game_versions"`
	Loaders          []string
	Files            []mrArtifact
}

type mrArtifact struct {
	URL, Filename string
	Size          int64
	Primary       bool
	Hashes        map[string]string
}

func packHash(s string, length int) bool {
	if len(s) != length {
		return false
	}
	_, err := hex.DecodeString(s)
	return err == nil
}

func publisherURL(raw string) *url.URL {
	u, err := url.Parse(raw)
	if err != nil || len(raw) > 2048 || u.Scheme != "https" || u.User != nil || strings.Contains(strings.ToLower(u.EscapedPath()), "%2f") || u.RawQuery != "" || u.ForceQuery || u.Fragment != "" ||
		!fs.ValidPath(strings.TrimPrefix(u.Path, "/")) || strings.ContainsAny(u.Path, "\\%\x00\r\n") {
		return nil
	}
	return u
}

func (r mrRelease) archive(project string) (mrArtifact, bool) {
	if r.Project != project || !mrID.MatchString(r.ID) || r.Status != "listed" || len(r.Games) == 0 {
		return mrArtifact{}, false
	}
	var chosen mrArtifact
	for _, f := range r.Files {
		if !f.Primary {
			continue
		}
		u := publisherURL(f.URL)
		if chosen.Primary || u == nil || u.Host != "cdn.modrinth.com" || f.Size <= 0 || f.Size > maxClientArchive ||
			!packHash(f.Hashes["sha512"], 128) || !strings.HasSuffix(strings.ToLower(f.Filename), ".mrpack") {
			return mrArtifact{}, false
		}
		m := mrFilePath.FindStringSubmatch(u.Path)
		if m == nil || m[1] != project || (m[2] != r.ID && (m[2] != r.Number || !mrLegacyNumber.MatchString(m[2]))) || m[3] != f.Filename {
			return mrArtifact{}, false
		}
		chosen = f
	}
	return chosen, chosen.Primary
}

func (p modrinthPacks) Versions(ctx context.Context, id string) ([]Version, error) {
	if !mrID.MatchString(id) {
		return nil, mrErr
	}
	var rows []mrRelease
	if err := p.JSON(ctx, mrAPI+"project/"+id+"/version?include_changelog=false", &rows, "api.modrinth.com"); err != nil {
		return nil, err
	}
	out := []Version{}
	for _, r := range rows {
		if _, ok := r.archive(id); !ok {
			continue
		}
		out = append(out, Version{ID: r.ID, Name: packLabel(r.Name, 120), Game: packLabel(strings.Join(r.Games, ", "), 80), Loader: packLabel(strings.Join(r.Loaders, ", "), 60)})
		if len(out) == 200 {
			break
		}
	}
	return out, nil
}

func (p modrinthPacks) Resolve(ctx context.Context, id, version string) (Plan, error) {
	if !mrID.MatchString(id) || !mrID.MatchString(version) {
		return Plan{}, mrErr
	}
	var project struct {
		ID, Title, Status string
		Type              string `json:"project_type"`
	}
	if err := p.JSON(ctx, mrAPI+"project/"+id, &project, "api.modrinth.com"); err != nil {
		return Plan{}, err
	}
	if project.ID != id || project.Type != "modpack" || project.Status != "approved" {
		return Plan{}, mrErr
	}
	var release mrRelease
	if err := p.JSON(ctx, mrAPI+"version/"+version, &release, "api.modrinth.com"); err != nil {
		return Plan{}, err
	}
	f, ok := release.archive(id)
	if !ok || release.ID != version {
		return Plan{}, mrErr
	}
	raw, err := p.Bytes(ctx, f.URL, f.Size, "cdn.modrinth.com")
	if err != nil {
		return Plan{}, err
	}
	if int64(len(raw)) != f.Size || fmt.Sprintf("%x", sha512.Sum512(raw)) != strings.ToLower(f.Hashes["sha512"]) {
		return Plan{}, badClientArchive
	}
	arc, err := openClientArchive(raw)
	if err != nil || arc.manifest.Name != "modrinth.index.json" {
		return Plan{}, badClientArchive
	}
	plan, err := arc.parse(ctx, p.Client, false)
	if err != nil {
		return Plan{}, err
	}
	if !slices.Contains(release.Games, plan.Game) || !slices.Contains(release.Loaders, plan.Loader) {
		return Plan{}, badClientArchive
	}
	plan.Name = packLabel(project.Title, 120)
	plan.ReleaseDigest = strings.ToLower(f.Hashes["sha512"])
	plan.ManagedType, plan.ManagedID, plan.ManagedVersion = "modrinth", id, version
	return plan, nil
}

func (arc clientArchive) modrinth(ctx context.Context, raw []byte, preview bool) (Plan, error) {
	var index struct {
		FormatVersion int
		Game, Name    string
		Dependencies  map[string]string
		Files         []struct {
			Path        string
			FileSize    int64
			Env, Hashes map[string]string
			Downloads   []string
		}
	}
	if json.Unmarshal(raw, &index) != nil || index.Game != "minecraft" || index.FormatVersion != 1 || index.Files == nil || len(index.Files) > 4096 {
		return Plan{}, badClientArchive
	}
	plan := Plan{Name: packLabel(index.Name, 120), Game: index.Dependencies["minecraft"], Loader: "vanilla"}
	if !clientVersion.MatchString(plan.Game) {
		return Plan{}, badClientArchive
	}
	for key, version := range index.Dependencies {
		if key == "minecraft" {
			continue
		}
		family := map[string]string{"fabric-loader": "fabric", "quilt-loader": "quilt", "forge": "forge", "neoforge": "neoforge"}[key]
		if plan.Loader != "vanilla" || family == "" || !clientVersion.MatchString(version) {
			return Plan{}, badClientArchive
		}
		plan.Loader, plan.LoaderVersion = family, version
	}
	if preview {
		return plan, nil
	}
	seen := map[string]bool{}
	var total int64
	skipped := 0
	for _, row := range index.Files {
		if err := ctx.Err(); err != nil {
			return Plan{}, err
		}
		side := row.Env["client"]
		if side == "unsupported" {
			continue
		}
		key := strings.ToLower(row.Path)
		if !safePath(row.Path) || seen[key] || !slices.Contains([]string{"", "optional", "required"}, side) {
			return Plan{}, badClientArchive
		}
		seen[key] = true
		if !allowFile(row.Path) {
			skipped++
			continue
		}
		file := File{Path: row.Path, Hash: strings.ToLower(row.Hashes["sha512"]), Size: row.FileSize, Optional: side == "optional"}
		if !packHash(file.Hash, 128) || file.Size <= 0 || file.Size > 256<<20 || len(row.Downloads) > 16 {
			return Plan{}, badClientArchive
		}
		total += file.Size
		if total > 2<<30 {
			return Plan{}, badClientArchive
		}
		for _, link := range row.Downloads {
			u := publisherURL(link)
			if u == nil {
				continue
			}
			if u.Host == "cdn.modrinth.com" && mrFilePath.MatchString(u.Path) {
				file.URL, file.Manual = link, ""
				break
			}
			if u.Host == "github.com" && mrGitHubPath.MatchString(u.Path) && path.Base(u.Path) == path.Base(row.Path) {
				owner, repo, _ := strings.Cut(strings.TrimPrefix(u.Path, "/"), "/")
				file.Manual = "https://github.com/" + owner + "/" + strings.Split(repo, "/")[0] + "/releases"
			}
		}
		if file.URL == "" && file.Manual == "" {
			return Plan{}, errors.New("A required file has no supported publisher download. Check this pack in Prism.")
		}
		plan.Files = append(plan.Files, file)
	}
	if skipped > 0 {
		plan.Warnings = append(plan.Warnings, fmt.Sprintf("%d unsupported manifest files skipped.", skipped))
	}
	return arc.overrides(ctx, plan, "overrides/", "client-overrides/")
}
