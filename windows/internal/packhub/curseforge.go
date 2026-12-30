package packhub

import (
	"context"
	"crypto/sha1"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"path"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
)

const cfAPI = "https://api.curseforge.com/v1/mods/"

var (
	cfSlug   = regexp.MustCompile("^[a-zA-Z0-9_-]{1,150}$")
	cfErr    = errors.New("Choose a public CurseForge client pack and release. Server files and early access downloads are excluded.")
	cfKeyErr = errors.New("Add an approved CurseForge API key in Mod sources. A CurseForge manifest lists project and file numbers only, so Harbor needs the API to verify each file.")
)

type cursePacks struct{ Client }

func CurseForge(c Client) Provider { return cursePacks{c} }

type cfProject struct {
	ID, GameID, ClassID, Status       int
	Name, Summary, Slug               string
	AllowModDistribution, IsAvailable bool
	Authors                           []struct{ Name string }
}
type cfRelease struct {
	ID, GameID, ModID, FileStatus                   int
	FileLength                                      int64
	DisplayName, FileName, DownloadURL              string
	IsAvailable, IsServerPack, IsEarlyAccessContent bool
	Hashes                                          []struct {
		Algo  int
		Value string
	}
	GameVersions []string
}

func cfNumber(id string) int {
	n, err := strconv.ParseInt(id, 10, 32)
	if err != nil || n <= 0 || strconv.FormatInt(n, 10) != id {
		return 0
	}
	return int(n)
}

func (p cfProject) valid() bool {
	return p.ID > 0 && p.GameID == 432 && p.Status == 4 && p.IsAvailable && cfSlug.MatchString(p.Slug)
}
func (f cfRelease) hash() string {
	hash := ""
	for _, h := range f.Hashes {
		if h.Algo == 1 {
			if hash != "" || !packHash(h.Value, 40) {
				return ""
			}
			hash = strings.ToLower(h.Value)
		}
	}
	return hash
}
func (f cfRelease) valid(id int) bool {
	return f.ID > 0 && f.ModID == id && f.GameID == 432 && f.IsAvailable && !f.IsServerPack && !f.IsEarlyAccessContent &&
		(f.FileStatus == 4 || f.FileStatus == 10) && f.FileLength > 0 && f.FileLength <= maxClientArchive &&
		safePath(f.FileName) && path.Base(f.FileName) == f.FileName && f.hash() != ""
}

// A publisher withholding distribution never gets a guessed CDN address.
// Even a supplied address must name this exact file on a known Forge CDN.
func (f cfRelease) link(p cfProject) string {
	u := publisherURL(f.DownloadURL)
	if !p.AllowModDistribution || u == nil || (u.Host != "edge.forgecdn.net" && u.Host != "mediafilez.forgecdn.net") {
		return ""
	}
	parts := strings.Split(u.Path, "/")
	if len(parts) != 5 || parts[1] != "files" || parts[4] != f.FileName {
		return ""
	}
	hi, lo := strconv.Itoa(f.ID/1000), strconv.Itoa(f.ID%1000)
	if parts[2] != hi || parts[3] != lo && parts[3] != fmt.Sprintf("%03d", f.ID%1000) {
		return ""
	}
	return f.DownloadURL
}

func (p cursePacks) get(ctx context.Context, route string, dst any) error {
	if p.Key == "" {
		return cfKeyErr
	}
	return p.JSON(ctx, cfAPI+route, dst, "api.curseforge.com")
}

func (p cursePacks) Search(ctx context.Context, q string) ([]Pack, error) {
	if len(q) > 400 {
		return nil, cfErr
	}
	var response struct{ Data []cfProject }
	params := url.Values{"gameId": {"432"}, "classId": {"4471"}, "searchFilter": {strings.TrimSpace(q)}, "pageSize": {"30"}}
	if err := p.get(ctx, "search?"+params.Encode(), &response); err != nil {
		return nil, err
	}
	out := []Pack{}
	for _, m := range response.Data[:min(30, len(response.Data))] {
		if !m.valid() || m.ClassID != 4471 {
			continue
		}
		author := ""
		if len(m.Authors) > 0 {
			author = packLabel(m.Authors[0].Name, 80)
		}
		out = append(out, Pack{ID: strconv.Itoa(m.ID), Name: packLabel(m.Name, 120), Description: packLabel(m.Summary, 300), Author: author})
	}
	return out, nil
}

func (p cursePacks) Versions(ctx context.Context, id string) ([]Version, error) {
	project := cfNumber(id)
	if project == 0 {
		return nil, cfErr
	}
	var response struct{ Data []cfRelease }
	if err := p.get(ctx, id+"/files?pageSize=50", &response); err != nil {
		return nil, err
	}
	out := []Version{}
	for _, f := range response.Data[:min(50, len(response.Data))] {
		if !f.valid(project) || !strings.HasSuffix(strings.ToLower(f.FileName), ".zip") {
			continue
		}
		var game, loader string
		for _, v := range f.GameVersions {
			switch strings.ToLower(v) {
			case "fabric", "forge", "neoforge", "quilt":
				loader = strings.ToLower(v)
			default:
				if game == "" && clientVersion.MatchString(v) && v[0] >= '0' && v[0] <= '9' {
					game = v
				}
			}
		}
		out = append(out, Version{ID: strconv.Itoa(f.ID), Name: packLabel(f.DisplayName, 120), Game: game, Loader: loader})
	}
	return out, nil
}

func (p cursePacks) metadata(ctx context.Context, project, file int) (cfProject, cfRelease, error) {
	var mod struct{ Data cfProject }
	var release struct{ Data cfRelease }
	if project <= 0 || file <= 0 || project > 2147483647 || file > 2147483647 {
		return mod.Data, release.Data, cfErr
	}
	id := strconv.Itoa(project)
	if err := p.get(ctx, id, &mod); err != nil {
		return mod.Data, release.Data, err
	}
	if mod.Data.ID != project || !mod.Data.valid() {
		return mod.Data, release.Data, cfErr
	}
	if err := p.get(ctx, id+"/files/"+strconv.Itoa(file), &release); err != nil {
		return mod.Data, release.Data, err
	}
	if release.Data.ID != file || !release.Data.valid(project) {
		return mod.Data, release.Data, cfErr
	}
	return mod.Data, release.Data, nil
}

func (p cursePacks) Resolve(ctx context.Context, id, version string) (Plan, error) {
	project, f, err := p.metadata(ctx, cfNumber(id), cfNumber(version))
	if err != nil {
		return Plan{}, err
	}
	if project.ClassID != 4471 || !strings.HasSuffix(strings.ToLower(f.FileName), ".zip") {
		return Plan{}, cfErr
	}
	var raw []byte
	if link := f.link(project); link != "" {
		raw, err = p.Bytes(ctx, link, f.FileLength, "edge.forgecdn.net", "mediafilez.forgecdn.net")
	} else {
		// Permit the exact, user-downloaded pack if the publisher requires a browser.
		local := localPacks{p.Client}
		rows, _ := local.Search(ctx, f.FileName)
		for _, r := range rows {
			if r.Name == f.FileName {
				raw, _, err = local.read(ctx, r.ID)
				break
			}
		}
		if ctx.Err() != nil {
			return Plan{}, ctx.Err()
		}
		if raw == nil {
			return Plan{}, fmt.Errorf("Save %s to Downloads, then review again. https://www.curseforge.com/minecraft/modpacks/%s/files/%d", f.FileName, project.Slug, f.ID)
		}
	}
	if err != nil {
		return Plan{}, err
	}
	if int64(len(raw)) != f.FileLength || fmt.Sprintf("%x", sha1.Sum(raw)) != f.hash() {
		return Plan{}, badClientArchive
	}
	arc, err := openClientArchive(raw)
	if err != nil || arc.manifest.Name != "manifest.json" {
		return Plan{}, badClientArchive
	}
	plan, err := arc.parse(ctx, p.Client, false)
	if err != nil {
		return Plan{}, err
	}
	if len(f.GameVersions) > 0 && !slices.Contains(f.GameVersions, plan.Game) {
		return Plan{}, badClientArchive
	}
	plan.Name = packLabel(project.Name, 120)
	plan.ManagedType, plan.ManagedID, plan.ManagedVersion = "flame", id, version
	return plan, nil
}

type cfReference struct {
	ProjectID, FileID int
	Required          *bool
}

func (p cursePacks) resolveFile(ctx context.Context, ref cfReference) (File, error) {
	project, f, err := p.metadata(ctx, ref.ProjectID, ref.FileID)
	if err != nil {
		return File{}, err
	}
	var folder, category, ext string
	switch project.ClassID {
	case 6:
		folder, category, ext = "mods", "mc-mods", ".jar"
	case 12:
		folder, category, ext = "resourcepacks", "texture-packs", ".zip"
	case 6552:
		folder, category, ext = "shaderpacks", "shaders", ".zip"
	default:
		return File{}, errors.New("The CurseForge pack contains an unsupported project type. Review it in Prism.")
	}
	if !strings.HasSuffix(strings.ToLower(f.FileName), ext) {
		return File{}, badClientArchive
	}
	file := File{Path: folder + "/" + f.FileName, URL: f.link(project), Size: f.FileLength, Hash: f.hash(), Optional: ref.Required != nil && !*ref.Required}
	if file.URL == "" {
		file.Manual = fmt.Sprintf("https://www.curseforge.com/minecraft/%s/%s/files/%d", category, project.Slug, f.ID)
	}
	return file, nil
}

// Preserve manifest order while keeping a fixed number of active requests.
func (p cursePacks) resolveFiles(ctx context.Context, refs []cfReference) ([]File, error) {
	jobs := make(chan int, len(refs))
	seen := map[int]bool{}
	for i, ref := range refs {
		if seen[ref.FileID] || ref.ProjectID <= 0 || ref.FileID <= 0 || ref.ProjectID > 2147483647 || ref.FileID > 2147483647 {
			return nil, badClientArchive
		}
		seen[ref.FileID] = true
		jobs <- i
	}
	close(jobs)
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	files := make([]File, len(refs))
	var wg sync.WaitGroup
	var once sync.Once
	var first error
	for range min(4, len(refs)) {
		wg.Go(func() {
			for i := range jobs {
				if ctx.Err() != nil {
					return
				}
				f, err := p.resolveFile(ctx, refs[i])
				if err != nil {
					once.Do(func() { first = err; cancel() })
					return
				}
				files[i] = f
			}
		})
	}
	wg.Wait()
	if first != nil {
		return nil, first
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	names := map[string]bool{}
	var total int64
	for _, f := range files {
		key := strings.ToLower(f.Path)
		total += f.Size
		if names[key] || total > 2<<30 || !allowFile(f.Path) {
			return nil, badClientArchive
		}
		names[key] = true
	}
	return files, nil
}

func (arc clientArchive) curse(ctx context.Context, c Client, raw []byte, preview bool) (Plan, error) {
	var m struct {
		ManifestType, Name, Overrides string
		ManifestVersion               int
		Minecraft                     struct {
			Version    string
			ModLoaders []struct {
				ID      string
				Primary bool
			}
		}
		Files []cfReference
	}
	if json.Unmarshal(raw, &m) != nil || m.ManifestType != "minecraftModpack" || m.ManifestVersion != 1 || !clientVersion.MatchString(m.Minecraft.Version) ||
		m.Files == nil || len(m.Files) > 1500 {
		return Plan{}, badClientArchive
	}
	plan := Plan{Name: packLabel(m.Name, 120), Game: m.Minecraft.Version, Loader: "vanilla"}
	for _, loader := range m.Minecraft.ModLoaders {
		if !loader.Primary && len(m.Minecraft.ModLoaders) > 1 {
			continue
		}
		family, version, ok := strings.Cut(loader.ID, "-")
		if !ok || plan.Loader != "vanilla" || !clientVersion.MatchString(version) {
			return Plan{}, badClientArchive
		}
		switch family {
		case "fabric", "forge", "neoforge", "quilt":
			if family == "neoforge" || family == "forge" {
				version = adapterLoaderVersion(version, plan.Game)
			}
			plan.Loader, plan.LoaderVersion = family, version
		default:
			return Plan{}, badClientArchive
		}
	}
	if len(m.Minecraft.ModLoaders) > 0 && plan.Loader == "vanilla" {
		return Plan{}, badClientArchive
	}
	if preview {
		return plan, nil
	}
	m.Overrides = strings.TrimSuffix(m.Overrides, "/")
	if m.Overrides == "" {
		m.Overrides = "overrides"
	}
	if !safePath(m.Overrides) {
		return Plan{}, badClientArchive
	}
	var err error
	plan.Files, err = (cursePacks{c}).resolveFiles(ctx, m.Files)
	if err != nil {
		return Plan{}, err
	}
	return arc.overrides(ctx, plan, m.Overrides+"/")
}
