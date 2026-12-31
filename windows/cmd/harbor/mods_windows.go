package main

import (
	"archive/zip"
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha512"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"gameharbor/windows/internal/minecraft"
	"html"
	"io"
	"io/fs"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"sort"
	"strings"
	"sync"
	"time"
	"unicode"
)

const (
	maxModpack       = minecraft.HostingPackLimit // Default hosting limit.
	maxManualModpack = 256 << 20                  // Save only. Never extract or launch downloaded archives.
	maxPrismJar      = 256 << 20
	maxPrismMods     = 1000
	workshopItems    = 100
)

var (
	modDownloads  = downloadsFolder
	modrinthID    = regexp.MustCompile(`^[A-Za-z0-9]{8}$`)
	modrinthHash  = regexp.MustCompile(`^[a-f0-9]{128}$`)
	workshopTag   = regexp.MustCompile(`(?i)\[/?(?:b|i|u|h[1-6]|code|list|quote|spoiler|table|tr|td|th)(?:=[^\]\r\n]*)?\]`)
	workshopLabel = regexp.MustCompile(`(?i)^\s*(mod\s*id|map\s*folder)\s*[:：]\s*(.{1,130}?)\s*$`)
	workshopNeeds = regexp.MustCompile(`(?i)\b(?:requires?|required|dependencies|dependency|load order)\b`)

	// Redirects are never followed, so a response cannot select another host.
	modHTTP = &http.Client{
		Timeout:       5 * time.Minute,
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
)

type modRequest struct {
	Query, Game, Project, Version, Input, Instance, Kind, ID, Job string
}

// WebView2 bindings run on the window thread. Network and disk work runs in a
// job and the page polls for its result, so the window stays responsive.
type modJob struct {
	progress string
	done     chan struct{}
	value    any
	err      error
}

var (
	modJobsMu sync.Mutex
	modJobs   = map[string]*modJob{}
)

func startModJob(limit time.Duration, work func(context.Context) (any, error)) (any, error) {
	return startModJobProgress(limit, func(ctx context.Context, progress func(int, int)) (any, error) { return work(ctx) })
}

func startModJobProgress(limit time.Duration, work func(context.Context, func(int, int)) (any, error)) (any, error) {
	modJobsMu.Lock()
	defer modJobsMu.Unlock()
	if len(modJobs) >= 4 {
		for id, job := range modJobs {
			select {
			case <-job.done:
				delete(modJobs, id)
			default:
			}
		}
		if len(modJobs) >= 4 {
			return nil, errors.New("Wait for the current mod task to finish.")
		}
	}
	id, job := rand.Text(), &modJob{done: make(chan struct{})}
	modJobs[id] = job
	go func() {
		defer close(job.done)
		ctx, cancel := context.WithTimeout(context.Background(), limit)
		defer cancel()
		job.value, job.err = work(ctx, func(done, total int) {
			modJobsMu.Lock()
			defer modJobsMu.Unlock()
			job.progress = fmt.Sprintf("%d / %d files", done, total)
		})
	}()
	return map[string]any{"job": id}, nil
}

func (a *app) pollModJob(id string) (any, error) {
	modJobsMu.Lock()
	defer modJobsMu.Unlock()
	job := modJobs[id]
	if job == nil {
		return nil, errors.New("This mod task is no longer available. Try again.")
	}
	select {
	case <-job.done:
	default:
		return map[string]any{"job": id, "progress": job.progress}, nil
	}
	delete(modJobs, id)
	if job.err != nil {
		return nil, job.err
	}
	// a.packs is only changed here, on the same thread as other pack actions.
	if pack, ok := job.value.(minecraft.Pack); ok {
		if a.home != "" {
			if err := minecraft.SaveDownloadedPack(a.home, pack); err != nil {
				return nil, err
			}
		}
		return map[string]any{"pack": pack, "index": a.packIndex(pack)}, nil
	}
	return job.value, nil
}

func (a *app) mods(operation, payload string) (any, error) {
	var q modRequest
	if len(payload) > 8192 || json.Unmarshal([]byte(payload), &q) != nil {
		return nil, errors.New("Check your mod selection and try again.")
	}
	switch operation {
	case "poll":
		return a.pollModJob(q.Job)
	case "open":
		switch {
		case q.Kind == "modpack" && modrinthID.MatchString(q.ID):
			return nil, a.open("https://modrinth.com/modpack/" + q.ID)
		case q.Kind == "curseforge" && validPackQuery(q.Query):
			return nil, a.open(cursePackSearch(q.Query))
		case q.Kind == "workshop" && workshopID.MatchString(q.ID):
			return nil, a.open("https://steamcommunity.com/sharedfiles/filedetails/?id=" + q.ID)
		}
		return nil, errors.New("Choose an item from the list.")
	case "saved":
		return startModJob(20*time.Second, savedModpacks)
	case "recover":
		if !validSavedPack(q.ID, q.Project, q.Version) {
			return nil, errors.New("Choose a saved Game Harbor download.")
		}
		return startModJob(time.Minute, func(ctx context.Context) (any, error) { return recoverPack(ctx, q.ID, q.Project, q.Version) })
	case "search", "versions", "import", "download":
		if _, ok := minecraft.FindRelease(q.Game); !ok && q.Game != "" {
			return nil, errors.New("Choose a supported Minecraft version.")
		}
		if operation == "search" {
			query := strings.TrimSpace(q.Query)
			if !validPackQuery(query) {
				return nil, errors.New("Search with up to 120 characters.")
			}
			return startModJob(20*time.Second, func(ctx context.Context) (any, error) { return searchModpacks(ctx, query, q.Game) })
		}
		if !modrinthID.MatchString(q.Project) {
			return nil, errors.New("Choose a modpack from the search results.")
		}
		if operation == "versions" {
			return startModJob(20*time.Second, func(ctx context.Context) (any, error) { return modpackVersions(ctx, q.Project, q.Game) })
		}
		if !modrinthID.MatchString(q.Version) {
			return nil, errors.New("Choose a modpack version.")
		}
		return startModJob(5*time.Minute, func(ctx context.Context) (any, error) {
			if operation == "download" {
				return saveManualPack(ctx, q.Project, q.Version)
			}
			return downloadModpack(ctx, q.Project, q.Version, q.Game)
		})
	case "prism":
		return startModJob(20*time.Second, func(context.Context) (any, error) { return prismProfiles() })
	case "review":
		return startModJob(2*time.Minute, func(ctx context.Context) (any, error) { return reviewPrism(ctx, q.Instance) })
	case "workshop":
		id, err := workshopTarget(q.Input)
		if err != nil {
			return nil, err
		}
		return startModJob(40*time.Second, func(ctx context.Context) (any, error) { return lookupWorkshop(ctx, id) })
	}
	return nil, errors.New("Unsupported mod action.")
}

func modTransfer(ctx context.Context, service, method, link string, form url.Values, limit int64, out io.Writer) error {
	var body io.Reader
	if form != nil {
		body = strings.NewReader(form.Encode())
	}
	req, err := http.NewRequestWithContext(ctx, method, link, body)
	if err != nil {
		return err
	}
	req.Header.Set("User-Agent", "chasefkss-creator/game-harbor/0.1.0-preview.9 (github.com/chasefkss-creator/game-harbor)")
	if form != nil {
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	}
	resp, err := modHTTP.Do(req)
	if err != nil {
		return fmt.Errorf("Could not reach %s. Check your connection and try again.", service)
	}
	defer resp.Body.Close()
	if resp.StatusCode == http.StatusTooManyRequests {
		return fmt.Errorf("%s is busy. Wait a minute and try again.", service)
	}
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("%s could not provide this item. Try again later.", service)
	}
	n, err := io.Copy(out, io.LimitReader(resp.Body, limit+1))
	if err != nil {
		return fmt.Errorf("The %s transfer was interrupted. Try again.", service)
	}
	if n > limit {
		return fmt.Errorf("The %s response exceeded the size limit.", service)
	}
	return nil
}

func modrinthAPI(ctx context.Context, path string, params url.Values, out any) error {
	link := "https://api.modrinth.com/v2/" + path
	if len(params) > 0 {
		link += "?" + params.Encode()
	}
	var raw bytes.Buffer
	if err := modTransfer(ctx, "Modrinth", "GET", link, nil, 12<<20, &raw); err != nil {
		return err
	}
	if json.Unmarshal(raw.Bytes(), out) != nil {
		return errors.New("Modrinth returned invalid catalog data.")
	}
	return nil
}

func modText(s string, limit int) string {
	s = strings.Map(func(r rune) rune {
		if unicode.IsSpace(r) {
			return ' '
		}
		if !unicode.IsPrint(r) {
			return -1
		}
		return r
	}, s)
	runes := []rune(strings.Join(strings.Fields(s), " "))
	return string(runes[:min(len(runes), limit)])
}

func validPackQuery(query string) bool {
	return len([]rune(query)) <= 120 && !strings.ContainsFunc(query, func(r rune) bool { return !unicode.IsPrint(r) })
}

func cursePackSearch(query string) string {
	params := url.Values{"class": {"modpacks"}, "search": {strings.TrimSpace(query)}}
	return "https://www.curseforge.com/minecraft/search?" + params.Encode()
}

type modpackHit struct {
	ClientOnly  bool   `json:"clientOnly"`
	Games       string `json:"games"`
	Loaders     string `json:"loaders"`
	Project     string `json:"project"`
	Title       string `json:"title"`
	Author      string `json:"author"`
	Description string `json:"description"`
	Downloads   int64  `json:"downloads"`
}

func searchModpacks(ctx context.Context, query, game string) (any, error) {
	filters := [][]string{{"project_type:modpack"}}
	if game != "" {
		filters = append(filters, []string{"versions:" + game})
	}
	facets, _ := json.Marshal(filters)
	index := "relevance"
	if query == "" {
		index = "downloads"
	}
	var page struct {
		Hits []struct {
			ProjectID   string `json:"project_id"`
			ProjectType string `json:"project_type"`
			ServerSide  string `json:"server_side"`
			Title       string
			Author      string
			Description string
			Downloads   int64
			Categories  []string
			Versions    []string
		}
	}
	err := modrinthAPI(ctx, "search", url.Values{"query": {query}, "facets": {string(facets)}, "limit": {"20"}, "index": {index}}, &page)
	if err != nil {
		return nil, err
	}
	results := []modpackHit{}
	for _, hit := range page.Hits {
		if hit.ProjectType != "modpack" || !modrinthID.MatchString(hit.ProjectID) || (game != "" && !slices.Contains(hit.Versions, game)) {
			continue
		}
		var loaders []string
		for _, tag := range hit.Categories {
			switch tag {
			case "fabric", "forge", "neoforge", "quilt", "liteloader", "rift", "babric", "legacy-fabric", "ornithe":
				loaders = append(loaders, tag)
			}
		}
		versions := hit.Versions
		if game != "" {
			versions = []string{game}
		} else if len(versions) > 4 {
			versions = append(slices.Clone(versions[len(versions)-4:]), "…")
		}
		results = append(results, modpackHit{Project: hit.ProjectID, Title: modText(hit.Title, 128), Author: modText(hit.Author, 80),
			Description: modText(hit.Description, 300), Downloads: hit.Downloads, ClientOnly: hit.ServerSide == "unsupported",
			Games: modText(strings.Join(versions, ", "), 100), Loaders: modText(strings.Join(loaders, ", "), 100)})
	}
	if len(results) == 0 && game != "" && query != "" {
		return searchModpacks(ctx, query, "")
	}
	return map[string]any{"results": results, "game": game}, nil
}

type modrinthRelease struct {
	ID           string   `json:"id"`
	ProjectID    string   `json:"project_id"`
	Name         string   `json:"name"`
	Number       string   `json:"version_number"`
	Status       string   `json:"status"`
	Type         string   `json:"version_type"`
	Published    string   `json:"date_published"`
	Environment  string   `json:"environment"`
	GameVersions []string `json:"game_versions"`
	Loaders      []string `json:"loaders"`
	Files        []struct {
		URL      string            `json:"url"`
		Filename string            `json:"filename"`
		Size     int64             `json:"size"`
		Primary  bool              `json:"primary"`
		Hashes   map[string]string `json:"hashes"`
	} `json:"files"`
}

type packDownload struct {
	VanillaClient bool
	URL, SHA512   string
	Size          int64
	Games         []string
	Loaders       []string
}

// Only the release can opt into a vanilla server. Never infer this from
// missing server metadata or an empty mod list.
func (r modrinthRelease) vanillaClient() bool {
	return r.Environment == "client_only_server_optional" && slices.Contains(r.Loaders, "fabric")
}
func (r modrinthRelease) clientOnly() bool {
	switch r.Environment {
	case "client_only", "client_only_server_optional", "singleplayer_only":
		return true
	}
	return false
}

func supportedServerPack(game, family, project, version string) bool {
	return minecraft.SupportsLoader(game, family) && (family == "fabric" || family == "quilt" || minecraft.SupportsRelease(project, version))
}

// Tags describe compatible versions, not necessarily the manifest target.
// Preserve all supported candidates until the verified archive is imported.
func (r modrinthRelease) supportedGames(filter string) []string {
	var games []string
	for _, game := range r.GameVersions {
		if filter != "" && filter != game {
			continue
		}
		for _, family := range r.Loaders {
			if supportedServerPack(game, family, r.ProjectID, r.ID) {
				games = append(games, game)
				break
			}
		}
	}
	return games
}

// Eligibility to download an archive does not imply eligibility to run a server.
func (r modrinthRelease) download(project, game string) (packDownload, error) {
	games := r.supportedGames(game)
	if r.clientOnly() && !r.vanillaClient() {
		return packDownload{}, errors.New("This release is for players only. Choose a multiplayer release to host a server.")
	}
	if len(games) == 0 {
		return packDownload{}, fmt.Errorf("Game Harbor cannot host this release (%s, Minecraft %s). Choose another release to check for hosting.", modText(strings.Join(r.Loaders, ", "), 42), modText(strings.Join(r.GameVersions, ", "), 70))
	}
	file, err := r.archive(project, minecraft.PackLimit(project, r.ID))
	file.VanillaClient = r.vanillaClient()
	file.Games = games
	file.Loaders = r.Loaders
	return file, err
}

// The URL must be bound to this project, version and filename on Modrinth's CDN.
func (r modrinthRelease) archive(project string, limit int64) (packDownload, error) {
	if !modrinthID.MatchString(project) || !modrinthID.MatchString(r.ID) || r.ProjectID != project || r.Status != "listed" {
		return packDownload{}, errors.New("Choose a published Modrinth release.")
	}
	var found []packDownload
	for _, f := range r.Files {
		if !f.Primary || !strings.HasSuffix(f.Filename, ".mrpack") {
			continue
		}
		name, ok := strings.CutPrefix(f.URL, "https://cdn.modrinth.com/data/"+project+"/versions/"+r.ID+"/")
		decoded, err := url.PathUnescape(name)
		hash := strings.ToLower(f.Hashes["sha512"])
		if !ok || err != nil || decoded != f.Filename || strings.ContainsAny(name, "/?#\\ ") ||
			strings.ContainsAny(decoded, "/\\%\x00\r\n") || !modrinthHash.MatchString(hash) || f.Size <= 0 {
			return packDownload{}, errors.New("The pack link, size or checksum is invalid.")
		}
		if f.Size > limit {
			return packDownload{}, fmt.Errorf("This pack exceeds the %d MiB limit. Review its Modrinth page.", limit>>20)
		}
		found = append(found, packDownload{URL: f.URL, SHA512: hash, Size: f.Size})
	}
	if len(found) != 1 {
		return packDownload{}, errors.New("This version has no primary Modrinth pack.")
	}
	return found[0], nil
}

func modpackVersions(ctx context.Context, project, game string) (any, error) {
	var rows []modrinthRelease
	if err := modrinthAPI(ctx, "project/"+project+"/version", url.Values{"include_changelog": {"false"}}, &rows); err != nil {
		return nil, err
	}
	sort.SliceStable(rows, func(i, j int) bool { return rows[i].Published > rows[j].Published })
	result := []map[string]any{}
	haveHostable := false
	for _, row := range rows {
		if game != "" && !slices.Contains(row.GameVersions, game) {
			continue
		}
		file, err := row.archive(project, maxManualModpack)
		if err != nil {
			continue
		}
		games := row.supportedGames(game)
		chosen := game
		if len(row.GameVersions) == 1 && len(games) == 1 {
			chosen = games[0]
		}
		canHost := len(games) > 0
		// Keep the newest hostable release visible even after 50 manual-only releases.
		if canHost && (!row.clientOnly() || row.vanillaClient()) && file.Size <= minecraft.PackLimit(project, row.ID) {
			haveHostable = true
		} else if len(result) == 50 {
			continue
		}
		if len(result) == 50 {
			result = result[:49]
		}
		result = append(result, map[string]any{"version": row.ID, "name": modText(row.Name, 128),
			"number": modText(row.Number, 80), "type": modText(row.Type, 20), "size": file.Size,
			"games": modText(strings.Join(row.GameVersions, ", "), 100), "loaders": modText(strings.Join(row.Loaders, ", "), 80),
			"game": chosen, "vanillaClient": row.vanillaClient(), "clientOnly": row.clientOnly(), "fabric": slices.Contains(row.Loaders, "fabric"),
			"supported": canHost, "oversize": file.Size > minecraft.PackLimit(project, row.ID)})
		if len(result) == 50 && haveHostable {
			break
		}
	}
	return map[string]any{"versions": result}, nil
}

// Recheck the project and release on every action. Never trust URLs, hashes,
// filenames or eligibility flags supplied by the UI.
func resolveModpack(ctx context.Context, project, version, game string, manual bool) (packDownload, error) {
	var info struct {
		ID, Status  string
		ProjectType string `json:"project_type"`
		ServerSide  string `json:"server_side"`
	}
	if err := modrinthAPI(ctx, "project/"+project, nil, &info); err != nil {
		return packDownload{}, err
	}
	if info.ID != project || info.Status != "approved" || info.ProjectType != "modpack" {
		return packDownload{}, errors.New("Choose a public Modrinth modpack.")
	}
	var release modrinthRelease
	if err := modrinthAPI(ctx, "version/"+version, nil, &release); err != nil {
		return packDownload{}, err
	}
	if release.ID != version {
		return packDownload{}, errors.New("Modrinth returned a different version.")
	}
	if manual {
		return release.archive(project, maxManualModpack)
	}
	if info.ServerSide == "unsupported" && !release.vanillaClient() {
		return packDownload{}, errors.New("This project is for players only. Choose a multiplayer pack to host a server.")
	}
	return release.download(project, game)
}

func stageModpack(ctx context.Context, file packDownload, dir string) (string, error) {
	temp, err := os.CreateTemp(dir, "harbor-*.part")
	if err != nil {
		return "", errors.New("Could not save the pack. Check your free disk space.")
	}
	sum := sha512.New()
	err = modTransfer(ctx, "Modrinth", "GET", file.URL, nil, file.Size, io.MultiWriter(temp, sum))
	size, sizeErr := temp.Seek(0, io.SeekCurrent)
	err = errors.Join(err, sizeErr, temp.Close())
	if err == nil && (size != file.Size || hex.EncodeToString(sum.Sum(nil)) != file.SHA512) {
		err = errors.New("The pack did not match its published checksum and was discarded.")
	}
	if err != nil {
		os.Remove(temp.Name())
		return "", err
	}
	return temp.Name(), nil
}

func saveManualPack(ctx context.Context, project, version string) (any, error) {
	file, err := resolveModpack(ctx, project, version, "", true)
	if err != nil {
		return nil, err
	}
	dir, err := modDownloads()
	if err != nil || !filepath.IsAbs(dir) {
		return nil, errors.New("Could not find your Downloads folder.")
	}
	// A new folder keeps the verified file separate from existing downloads and
	// lets us rename it on the same volume without copying the archive into RAM.
	folder, err := os.MkdirTemp(dir, "Game-Harbor-"+project+"-")
	if err != nil {
		return nil, errors.New("Could not create a folder in Downloads.")
	}
	temp, err := stageModpack(ctx, file, folder)
	if err != nil {
		os.Remove(folder)
		return nil, err
	}
	dest := filepath.Join(folder, project+"-"+version+".mrpack")
	if err = os.Rename(temp, dest); err != nil {
		os.Remove(temp)
		os.Remove(folder)
		return nil, errors.New("Could not finish saving the pack in Downloads.")
	}
	return map[string]string{"path": dest}, nil
}

func downloadModpack(ctx context.Context, project, version, game string) (any, error) {
	file, err := resolveModpack(ctx, project, version, game, false)
	if err != nil {
		return nil, err
	}
	temp, err := stageModpack(ctx, file, "")
	if err != nil {
		return nil, err
	}
	defer os.Remove(temp)
	return importModpack(temp, file, project, version, game)
}

func importModpack(temp string, file packDownload, project, version, game string) (any, error) {
	if file.VanillaClient {
		// Both download and recovery checked the entire file against the release.
		// Inspect only its index. In particular, never install any override JAR.
		z, err := zip.OpenReader(temp)
		if err != nil {
			return nil, errors.New("Cannot open this client pack. Download it again.")
		}
		defer z.Close()
		var manifest *zip.File
		invalid := errors.New("The client pack does not specify a supported Minecraft and Fabric version matching its listing.")
		for _, part := range z.File {
			if strings.EqualFold(part.Name, "modrinth.index.json") {
				if manifest != nil || part.Name != "modrinth.index.json" || !part.Mode().IsRegular() || part.UncompressedSize64 > 2<<20 {
					return nil, invalid
				}
				manifest = part
			}
		}
		if manifest == nil {
			return nil, invalid
		}
		stream, err := manifest.Open()
		if err != nil {
			return nil, invalid
		}
		defer stream.Close()
		raw, err := io.ReadAll(io.LimitReader(stream, (2<<20)+1))
		var m struct {
			FormatVersion int
			Game, Name    string
			Dependencies  map[string]string
		}
		if err != nil || len(raw) > 2<<20 || json.Unmarshal(raw, &m) != nil || m.FormatVersion != 1 || m.Game != "minecraft" || len(m.Dependencies) != 2 {
			return nil, invalid
		}
		target := m.Dependencies["minecraft"]
		if !slices.Contains(file.Games, target) || game != "" && game != target || !minecraft.SupportsLoader(target, "fabric") || !slices.Contains(file.Loaders, "fabric") || !exportLoader.MatchString(m.Dependencies["fabric-loader"]) {
			return nil, invalid
		}
		title := modText(strings.NewReplacer("&", "and", "\\", " ").Replace(m.Name), 40)
		if title == "" {
			return nil, invalid
		}
		return minecraft.Pack{Name: title + " (client)", Game: target, ClientRelease: project + "." + version}, nil
	}
	pack, err := minecraft.Import(temp)
	if err != nil {
		return nil, err
	}
	if !slices.Contains(file.Games, pack.Game) {
		if game != "" && pack.Game != game {
			return nil, fmt.Errorf("This pack requires Minecraft %s. Search all Minecraft versions to use its required version.", pack.Game)
		}
		return nil, errors.New("The pack requires a different Minecraft version than its listing.")
	}
	loader := pack.Loader
	family := pack.Family()
	if loader == "" {
		// A client-only Fabric manifest can legitimately stage a vanilla server.
		// Preserve the verified client dependency without enabling a server loader.
		loader = clientFabricVersion(temp)
		family = "fabric"
	}
	if loader == "" || !slices.Contains(file.Loaders, family) || !supportedServerPack(pack.Game, family, project, version) {
		return nil, errors.New("The archive does not match a supported loader in the listing. No server was added.")
	}
	// GH1 cannot identify a Quilt pack. Use the running world's custom invite.
	if family != "quilt" {
		pack.SyncCode = fmt.Sprintf("GH1.%s.%s.%s.%s.%s", project, version, pack.Game, loader, file.SHA512)
	}
	return pack, nil
}

func clientFabricVersion(path string) string {
	z, err := zip.OpenReader(path)
	if err != nil {
		return ""
	}
	defer z.Close()
	for _, f := range z.File {
		if f.Name != "modrinth.index.json" || !f.Mode().IsRegular() || f.UncompressedSize64 > 2<<20 {
			continue
		}
		in, err := f.Open()
		if err != nil {
			return ""
		}
		defer in.Close()
		var m struct{ Dependencies map[string]string }
		if json.NewDecoder(io.LimitReader(in, 2<<20)).Decode(&m) == nil {
			loader := m.Dependencies["fabric-loader"]
			if exportLoader.MatchString(loader) {
				return loader
			}
		}
	}
	return ""
}

// prismInstances supports the default data folder and Prism's custom instance
// folder setting. It never writes to either one.
func prismInstances() (string, error) {
	data := os.Getenv("APPDATA")
	if !filepath.IsAbs(data) {
		return "", errors.New("Could not find your Windows application data folder.")
	}
	base := filepath.Join(data, "PrismLauncher")
	dir := filepath.Join(base, "instances")
	root, err := openPrismDir(base)
	if os.IsNotExist(err) {
		return dir, nil
	}
	if err != nil {
		return "", err
	}
	defer root.Close()
	raw, _, err := readPrismToken(root, "prismlauncher.cfg", 1<<20)
	if os.IsNotExist(err) {
		return dir, nil
	}
	if err != nil {
		return "", err
	}
	if value := prismSetting(raw, "InstanceDir"); value != "" {
		value = filepath.FromSlash(strings.ReplaceAll(value, `\\`, `\`))
		if !filepath.IsAbs(value) {
			value = filepath.Join(base, value)
		}
		if len(filepath.VolumeName(value)) != 2 {
			return "", errors.New("Prism uses a network instance folder. Use a folder on this PC.")
		}
		dir = value
	}
	return dir, nil
}

func prismSetting(raw []byte, key string) string {
	for _, line := range strings.Split(string(raw), "\n") {
		if name, value, ok := strings.Cut(line, "="); ok && strings.TrimSpace(name) == key {
			return strings.Trim(strings.TrimSpace(value), `"`)
		}
	}
	return ""
}

func openPrism(root *os.Root, name string, limit int64) (*os.File, int64, error) {
	bad := errors.New("Unsupported file. Links and oversized files are not read.")
	info, err := root.Lstat(name)
	if err != nil {
		return nil, 0, err
	}
	if !info.Mode().IsRegular() || info.Size() > limit {
		return nil, 0, bad
	}
	f, err := root.Open(name)
	if err != nil {
		return nil, 0, err
	}
	opened, err := f.Stat()
	if err != nil || !os.SameFile(info, opened) || opened.Size() > limit {
		f.Close()
		return nil, 0, bad
	}
	return f, opened.Size(), nil
}

func readPrism(root *os.Root, name string, limit int64) ([]byte, error) {
	f, _, err := openPrism(root, name, limit)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	return io.ReadAll(io.LimitReader(f, limit))
}

type prismProfile struct {
	ID         string `json:"id"`
	Name       string `json:"name"`
	Minecraft  string `json:"minecraft"`
	Loader     string `json:"loader"`
	Fabric     bool   `json:"fabric"`
	LastPlayed int64  `json:"lastPlayed"`
	PlayTime   int64  `json:"playTime"`
	HasIcon    bool   `json:"hasIcon"`
	HasNotes   bool   `json:"hasNotes"`
	Library    string `json:"library,omitempty"`
	Group      string `json:"group,omitempty"`
	Ref        string `json:"ref,omitempty"`
	Shadowed   bool   `json:"shadowed,omitempty"`
}

func readPrismProfile(root *os.Root, id string) (prismProfile, error) {
	p := prismProfile{ID: id, Name: id, Loader: "No mod loader"}
	cfg, _, err := readPrismToken(root, "instance.cfg", 1<<20)
	if err != nil {
		return p, err
	}
	if name := modText(prismSetting(cfg, "name"), 100); name != "" {
		p.Name = name
	}
	values, _, _ := prismConfig(cfg, nil)
	p.LastPlayed = prismNumber(values["lastLaunchTime"])
	p.PlayTime = prismNumber(values["totalTimePlayed"])
	p.HasIcon = values["iconKey"] != ""
	p.HasNotes = prismSetting(cfg, "notes") != ""
	raw, _, err := readPrismToken(root, "mmc-pack.json", 2<<20)
	if err != nil {
		return p, err
	}
	var manifest struct {
		Components []struct {
			UID, Version string
			Disabled     bool
		}
	}
	if err = json.Unmarshal(raw, &manifest); err != nil {
		return p, err
	}
	fabric, other := false, false
	for _, c := range manifest.Components {
		if c.Disabled {
			continue
		}
		version := modText(c.Version, 40)
		switch c.UID {
		case "net.minecraft":
			p.Minecraft = version
		case "net.fabricmc.fabric-loader":
			fabric = true
			if !other {
				p.Loader = "Fabric " + version
			}
		case "net.minecraftforge", "net.minecraftforge.forge":
			other = true
			p.Loader = "Forge " + version
		case "net.neoforged", "net.neoforged.neoforge":
			other = true
			p.Loader = "NeoForge " + version
		case "org.quiltmc.quilt-loader":
			other = true
			p.Loader = "Quilt " + version
		}
	}
	p.Fabric = fabric && !other
	if p.Minecraft == "" {
		return p, errors.New("Missing Minecraft version.")
	}
	return p, nil
}

func prismProfiles() (any, error) {
	dir, err := prismInstances()
	if err != nil {
		return nil, err
	}
	profiles, skipped := []prismProfile{}, 0
	root, err := openPrismDir(dir)
	if errors.Is(err, fs.ErrNotExist) {
		return map[string]any{"profiles": profiles, "skipped": 0}, nil
	}
	if err != nil {
		return nil, errors.New("Could not read the Prism Launcher instance folder.")
	}
	defer root.Close()
	entries, err := fs.ReadDir(root.FS(), ".")
	if err != nil {
		return nil, errors.New("Could not read the Prism Launcher instance folder.")
	}
	for _, entry := range entries {
		if !validPrismID(entry.Name()) {
			continue
		}
		if !entry.IsDir() {
			// Linked instance folders are not followed.
			if !entry.Type().IsRegular() {
				skipped++
			}
			continue
		}
		folder, err := openPrismChild(root, entry.Name())
		if err != nil {
			skipped++
			continue
		}
		profile, err := readPrismProfile(folder, entry.Name())
		folder.Close()
		if err != nil {
			skipped++
			continue
		}
		profiles = append(profiles, profile)
	}
	sort.Slice(profiles, func(i, j int) bool { return strings.ToLower(profiles[i].Name) < strings.ToLower(profiles[j].Name) })
	return map[string]any{"profiles": profiles, "skipped": skipped}, nil
}

type prismMod struct {
	File    string `json:"file"`
	Enabled bool   `json:"enabled"`
	ID      string `json:"id"`
	Name    string `json:"name"`
	Version string `json:"version"`
	Side    string `json:"side"`
	Size    int64  `json:"size"`
	Problem string `json:"problem"`
	depends []string
	aliases []string
}

func describeMod(root *os.Root, row *prismMod, name string) error {
	f, size, err := openPrism(root, name, maxPrismJar)
	if err != nil {
		return errors.New("Not reviewed. This is a link, is unreadable or exceeds 256 MB.")
	}
	defer f.Close()
	row.Size = size
	bad := errors.New("No readable Fabric descriptor. This may be for another loader.")
	archive, err := zip.NewReader(f, size)
	if err != nil {
		return errors.New("This file is not a readable JAR.")
	}
	var entry *zip.File
	for _, member := range archive.File {
		if member.Name == "fabric.mod.json" {
			if entry != nil {
				return bad
			}
			entry = member
		}
	}
	if entry == nil || !entry.Mode().IsRegular() || entry.UncompressedSize64 > 1<<20 {
		return bad
	}
	in, err := entry.Open()
	if err != nil {
		return bad
	}
	defer in.Close()
	raw, err := io.ReadAll(io.LimitReader(in, 1<<20+1))
	if err != nil || len(raw) > 1<<20 {
		return bad
	}
	raw = bytes.TrimPrefix(raw, []byte("\xef\xbb\xbf"))
	// Some working mods have literal line breaks inside description strings.
	for i, c := range raw {
		if c < 0x20 {
			raw[i] = ' '
		}
	}
	var meta struct {
		ID, Name, Version, Environment string
		Depends                        map[string]json.RawMessage
		Provides                       []string
	}
	if json.Unmarshal(raw, &meta) != nil || strings.TrimSpace(meta.ID) == "" {
		return bad
	}
	row.ID, row.Name, row.Version = modText(meta.ID, 100), modText(meta.Name, 128), modText(meta.Version, 80)
	switch meta.Environment {
	case "", "*":
		row.Side = "Client and server"
	case "client":
		row.Side = "Client only"
	case "server":
		row.Side = "Server only"
	default:
		return bad
	}
	for id := range meta.Depends {
		row.depends = append(row.depends, modText(id, 100))
	}
	sort.Strings(row.depends)
	row.aliases = meta.Provides
	return nil
}

// reviewPrism reads descriptors only. It never runs, extracts or changes a mod.
func reviewPrism(ctx context.Context, id string) (any, error) {
	if id == "" || len(id) > 255 || strings.HasPrefix(id, ".") || strings.ContainsAny(id, "/\\:\x00") {
		return nil, errors.New("Choose a Prism profile from the list.")
	}
	dir, err := prismInstances()
	if err != nil {
		return nil, err
	}
	missing := errors.New("This Prism profile is unavailable. Refresh the list.")
	root, err := os.OpenRoot(dir)
	if err != nil {
		return nil, missing
	}
	defer root.Close()
	if info, err := root.Lstat(id); err != nil || !info.IsDir() {
		return nil, missing
	}
	instance, err := root.OpenRoot(id)
	if err != nil {
		return nil, missing
	}
	defer instance.Close()
	profile, err := readPrismProfile(instance, id)
	if err != nil {
		return nil, missing
	}
	if !profile.Fabric {
		return nil, errors.New("Mod review supports Fabric profiles only.")
	}
	rows, notes := []*prismMod{}, []string{}
	result := func() map[string]any {
		return map[string]any{"profile": profile, "mods": rows, "notes": notes}
	}
	// Prism uses "minecraft" when present and ".minecraft" otherwise.
	game := "minecraft"
	if _, err := instance.Lstat(game); errors.Is(err, fs.ErrNotExist) {
		game = ".minecraft"
	}
	for _, path := range []string{game, game + "/mods"} {
		info, err := instance.Lstat(path)
		if errors.Is(err, fs.ErrNotExist) {
			return result(), nil
		}
		if err != nil || !info.IsDir() {
			return nil, errors.New("This profile’s mods folder is a link or is unreadable.")
		}
	}
	folder, err := instance.OpenRoot(game + "/mods")
	if err != nil {
		return nil, missing
	}
	defer folder.Close()
	entries, err := fs.ReadDir(folder.FS(), ".")
	if err != nil {
		return nil, missing
	}
	providers, first := map[string]bool{}, map[string]*prismMod{}
	for _, entry := range entries {
		name, disabled := strings.CutSuffix(entry.Name(), ".disabled")
		if entry.IsDir() || !strings.HasSuffix(strings.ToLower(name), ".jar") {
			continue
		}
		if ctx.Err() != nil {
			return nil, errors.New("The review took too long. Try again.")
		}
		if len(rows) == maxPrismMods {
			return nil, errors.New("This profile has over 1,000 mods. Review a smaller profile.")
		}
		row := &prismMod{File: name, Enabled: !disabled}
		if err := describeMod(folder, row, entry.Name()); err != nil {
			row.Problem = err.Error()
		}
		rows = append(rows, row)
		if !row.Enabled || row.ID == "" {
			continue
		}
		if other := first[row.ID]; other != nil {
			row.Problem = "Duplicate of " + other.File + ". Turn one off in Prism."
		} else {
			first[row.ID] = row
		}
		providers[row.ID] = true
		for _, alias := range row.aliases {
			providers[alias] = true
		}
	}
	for _, row := range rows {
		if !row.Enabled {
			continue
		}
		var absent []string
		for _, dep := range row.depends {
			builtin := dep == "minecraft" || dep == "java" || dep == "fabricloader"
			if !builtin && !providers[dep] && !(strings.HasPrefix(dep, "fabric") && providers["fabric-api"]) {
				absent = append(absent, dep)
			}
		}
		if len(absent) > 0 && row.Problem == "" {
			row.Problem = "Not found as separate mods: " + strings.Join(absent, ", ") + ". They may be bundled."
		}
	}
	if len(rows) > 0 {
		notes = append(notes, "This checks labels inside each file. It does not scan for malware or confirm that mods work together.")
	}
	return result(), nil
}

func workshopTarget(value string) (string, error) {
	bad := errors.New("Paste a Steam Workshop item or collection link, or its numeric ID.")
	value = strings.TrimSpace(value)
	if workshopID.MatchString(value) {
		return value, nil
	}
	if len(value) > 1000 {
		return "", bad
	}
	target, err := url.Parse(value)
	if err != nil || target.Scheme != "https" || !strings.EqualFold(target.Host, "steamcommunity.com") || target.User != nil {
		return "", bad
	}
	path := strings.TrimRight(target.Path, "/")
	ids := target.Query()["id"]
	if (path != "/sharedfiles/filedetails" && path != "/workshop/filedetails") || len(ids) != 1 || !workshopID.MatchString(ids[0]) {
		return "", bad
	}
	return ids[0], nil
}

// Only numeric IDs reach Steam's fixed endpoint. A pasted URL is never fetched.
func workshopPost(ctx context.Context, method, count string, ids []string, out any) error {
	form := url.Values{count: {fmt.Sprint(len(ids))}}
	for i, id := range ids {
		form.Set(fmt.Sprintf("publishedfileids[%d]", i), id)
	}
	var raw bytes.Buffer
	if err := modTransfer(ctx, "Steam", "POST", "https://api.steampowered.com/ISteamRemoteStorage/"+method+"/v1/", form, 12<<20, &raw); err != nil {
		return err
	}
	if json.Unmarshal(raw.Bytes(), out) != nil {
		return errWorkshop
	}
	return nil
}

var errWorkshop = errors.New("Steam could not return Workshop details. Try again later or add the entry manually.")

type workshopFile struct {
	ID          string          `json:"publishedfileid"`
	Result      int             `json:"result"`
	App         int             `json:"consumer_app_id"`
	Visibility  *int            `json:"visibility"`
	Banned      json.RawMessage `json:"banned"`
	Title       string          `json:"title"`
	Description string          `json:"description"`
}

type workshopItem struct {
	Workshop string   `json:"workshop"`
	Title    string   `json:"title"`
	IDs      []string `json:"ids"`
	Maps     []string `json:"maps"`
	Warnings []string `json:"warnings"`
}

func (f workshopFile) item() (workshopItem, bool) {
	banned := string(f.Banned)
	if f.Result != 1 || f.App != 108600 || f.Visibility == nil || *f.Visibility != 0 ||
		(banned != "" && banned != "0" && banned != "false" && banned != "null") {
		return workshopItem{}, false
	}
	item := workshopItem{Workshop: f.ID, Title: modText(f.Title, 150), IDs: []string{}, Maps: []string{}, Warnings: []string{}}
	if item.Title == "" {
		item.Title = "Item " + f.ID
	}
	description := f.Description
	if len(description) > 64000 {
		description = strings.ToValidUTF8(description[:64000], "")
	}
	description = html.UnescapeString(description)
	for _, line := range strings.FieldsFunc(description, func(r rune) bool { return r == '\n' || r == '\r' }) {
		if len(line) > 1600 {
			continue
		}
		m := workshopLabel.FindStringSubmatch(workshopTag.ReplaceAllString(line, ""))
		if m == nil {
			continue
		}
		target, value := &item.Maps, strings.TrimSpace(m[2])
		if strings.HasPrefix(strings.ToLower(m[1]), "mod") {
			target, value = &item.IDs, strings.TrimPrefix(value, `\`)
		}
		if validModName(value) && !slices.Contains(*target, value) && len(*target) < 24 {
			*target = append(*target, value)
		}
	}
	if len(item.IDs) == 0 {
		item.Warnings = append(item.Warnings, "Steam did not list a usable Mod ID. Check the author’s page or mod.info.")
	} else if len(item.IDs) > 1 {
		item.Warnings = append(item.Warnings, "This item lists several Mod IDs. Select only the ones needed for Build 42.")
	}
	if len(item.Maps) > 1 {
		item.Warnings = append(item.Warnings, "Review map folders and their order against the author’s instructions.")
	}
	if workshopNeeds.MatchString(description) {
		item.Warnings = append(item.Warnings, "Check required items and load order on the Workshop page.")
	}
	return item, true
}

func lookupWorkshop(ctx context.Context, key string) (any, error) {
	var collection struct {
		Response struct {
			Result  int `json:"result"`
			Details []struct {
				ID       string `json:"publishedfileid"`
				Result   int    `json:"result"`
				Children []struct {
					ID   string `json:"publishedfileid"`
					Type *int   `json:"filetype"`
				} `json:"children"`
			} `json:"collectiondetails"`
		} `json:"response"`
	}
	if err := workshopPost(ctx, "GetCollectionDetails", "collectioncount", []string{key}, &collection); err != nil {
		return nil, err
	}
	parents := collection.Response.Details
	if collection.Response.Result != 1 || len(parents) != 1 || parents[0].ID != key {
		return nil, errWorkshop
	}
	var ids []string
	switch parents[0].Result {
	case 1:
		if len(parents[0].Children) == 0 {
			return nil, errors.New("This collection has no accessible items.")
		}
		if len(parents[0].Children) > workshopItems {
			return nil, errors.New("Choose a collection with up to 100 items, or add individual links.")
		}
		for _, child := range parents[0].Children {
			if child.Type == nil || *child.Type != 0 || !workshopID.MatchString(child.ID) {
				return nil, errors.New("Nested collections need separate links. Add each collection individually.")
			}
			if !slices.Contains(ids, child.ID) {
				ids = append(ids, child.ID)
			}
		}
	case 9: // Not a collection. Look it up as a single item.
		ids = []string{key}
	default:
		return nil, errors.New("Steam could not identify this item. Check that it’s public.")
	}
	var details struct {
		Response struct {
			Result int            `json:"result"`
			Files  []workshopFile `json:"publishedfiledetails"`
		} `json:"response"`
	}
	if err := workshopPost(ctx, "GetPublishedFileDetails", "itemcount", ids, &details); err != nil {
		return nil, err
	}
	if details.Response.Result != 1 {
		return nil, errWorkshop
	}
	files := map[string]workshopFile{}
	for _, file := range details.Response.Files {
		files[file.ID] = file
	}
	items := []workshopItem{}
	warnings := []string{"Steam descriptions can omit requirements. Check Build 42 support, dependencies and load order."}
	for _, id := range ids {
		if item, ok := files[id].item(); ok {
			items = append(items, item)
		} else {
			warnings = append(warnings, "Skipped "+id+". The item is unavailable or belongs to another game.")
		}
	}
	if len(items) == 0 {
		return nil, errors.New("No public Project Zomboid items found. Check the link and visibility.")
	}
	return map[string]any{"items": items, "warnings": warnings}, nil
}
