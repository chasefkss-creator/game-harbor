package main

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha1"
	"crypto/sha256"
	"crypto/sha512"
	_ "embed"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"
	"unicode"
	"unsafe"
)

//go:embed sources.js
var sourcesJS string

const (
	maxSourceFiles = 20
	maxSourceMods  = 500
	maxSourceTotal = 1536 << 20
	maxSourceAdd   = 512 << 20 // Additions are held in memory until every file is verified.
	sourceHits     = 12
	curseAPIRoot   = "https://api.curseforge.com/v1/mods"
	curseCDNRoot   = "https://edge.forgecdn.net/files/"
	curseSite      = "https://www.curseforge.com/minecraft/"
	curseKeyFile   = "curseforge.key"
)

var (
	sourceGame   = regexp.MustCompile(`^(?:1\.20\.[56]|1\.21(?:\.[1-9][0-9]?)?|26\.[1-9][0-9]?(?:\.[1-9][0-9]?)?)$`)
	sourceFile   = regexp.MustCompile(`^[a-zA-Z0-9_+@() .\[\],!~-]{1,156}\.jar$`)
	sourceDevice = regexp.MustCompile(`(?i)^(?:CON|PRN|AUX|NUL|COM[1-9]|LPT[1-9])$`)
	sourceName   = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9 _+-]{0,47}$`)
	sourceNumber = regexp.MustCompile(`^[A-Za-z0-9_+-][A-Za-z0-9_.+-]{0,99}$`)
	sourceSHA1   = regexp.MustCompile(`^[a-f0-9]{40}$`)
	sourceTerm   = regexp.MustCompile(`^(>=|<=|=|>|<)?([0-9]+(?:\.[0-9]+){1,3})(\.[xX*])?$`)
	sourceDigits = regexp.MustCompile(`^[0-9]{1,10}$`)
	curseID      = regexp.MustCompile(`^[1-9][0-9]{0,9}$`)
	curseSlug    = regexp.MustCompile(`^[a-z0-9-]{1,100}$`)
	curseLink    = regexp.MustCompile(`^https://edge\.forgecdn\.net/files/([0-9]{1,7})/([0-9]{1,3})/[^/?#\\]+$`)
	modrinthSlug = regexp.MustCompile(`^[A-Za-z0-9_-]{1,100}$`)

	errSourceItem    = errors.New("Choose a published mod for this mod loader and Minecraft version.")
	errSourceChanged = errors.New("The Prism profile changed. Choose the mod and review it again.")
	errSourceJar     = errors.New("Each enabled mod needs one readable Fabric descriptor. Check the mods in Prism.")

	// Tests replace these two functions. downloadsFolder is in export_windows.go.
	sourcesCopy     = copyPrismForMods
	sourcesReplace  = copyPrismReplacing
	sourceDownloads = downloadsFolder

	// Read once at startup and removed so the game and other tools never inherit it.
	sourceEnvKey = func() string {
		key := strings.TrimSpace(os.Getenv("GAME_HARBOR_CURSEFORGE_KEY"))
		os.Unsetenv("GAME_HARBOR_CURSEFORGE_KEY")
		if !validCurseKey(key) {
			return ""
		}
		return key
	}()

	sourcePlansMu sync.Mutex
	sourcePlans   = map[string]sourcePlan{}
)

// curseError means the official API is unavailable. The page then offers the
// public site. Harbor never uses a mirror or guesses a withheld download URL.
type curseError string

func (e curseError) Error() string { return string(e) }

const (
	errCurseBrowser = curseError("Open CurseForge in your browser and save a Fabric file for this Minecraft version, then choose it from Downloads.")
	errCurseKey     = curseError("CurseForge did not accept the request. Check your saved API key, or save the file in your browser and choose it from Downloads.")
)

type sourceRequest struct {
	Source, Instance, Query, Project, Release, Slug, Game string
	Plan, Name, File, Key, Kind, Job                      string
	Confirm                                               bool
}

type sourceProject struct {
	source, id, title, slug string
	loader                  string // The instance's loader. Empty means Fabric.
	client, server          string
	distribute              bool
}

type sourceDep struct{ project, release string }

type sourceItem struct {
	source, project, release, title, slug string
	name, number, kind, file, side        string
	sha1, sha512, link                    string
	loader                                string // As in sourceProject.
	published                             time.Time
	size                                  int64
	reuse                                 bool   // An installed copy of this library is acceptable.
	replaces                              string // Lowercase name of the JAR an update takes over from.
	deps, conflicts                       []sourceDep
}

// A file without an exact, verifiable CDN link can only be downloaded by hand.
func (i sourceItem) manual() bool { return i.source != "local" && i.link == "" }

type sourcePlan struct {
	copyMemory         bool
	packs              prismPackSelection
	instance, revision string
	expires            time.Time
	items              []sourceItem
	drop               map[string]bool // Lowercase names of JARs an update leaves out.
	reviewed           string          // Prism's revision of the profile an update was reviewed against.
}

// Only updates set a loader. Adding mods supports Fabric only.
type sourceClient struct{ key, loader string }

func (a *app) sources(op, raw string) (any, error) {
	var q sourceRequest
	if len(raw) > 8192 || json.Unmarshal([]byte(raw), &q) != nil {
		return nil, errors.New("Check your mod selection and try again.")
	}
	switch op {
	case "poll":
		return a.pollModJob(q.Job)
	case "profiles":
		return startModJob(20*time.Second, func(context.Context) (any, error) { return prismProfiles() })
	case "open":
		page, err := sourcePage(q)
		if err != nil {
			return nil, err
		}
		return nil, a.open(page)
	case "key":
		return a.curseKeyState(), nil
	case "saveKey":
		if !q.Confirm {
			return nil, errors.New("Confirm that CurseForge approved this key for your use.")
		}
		if err := a.saveCurseKey(strings.TrimSpace(q.Key)); err != nil {
			return nil, err
		}
		return a.curseKeyState(), nil
	case "removeKey":
		if err := os.Remove(filepath.Join(a.home, curseKeyFile)); err != nil && !errors.Is(err, fs.ErrNotExist) {
			return nil, errors.New("Could not remove the saved key. Try again.")
		}
		return a.curseKeyState(), nil
	case "downloads":
		return startModJob(20*time.Second, func(context.Context) (any, error) {
			files, err := downloadedJars()
			return map[string]any{"files": files}, err
		})
	case "local":
		return startModJob(5*time.Minute, func(ctx context.Context) (any, error) { return planLocal(ctx, q.Instance, q.File) })
	case "add":
		if !q.Confirm {
			return nil, errors.New("Review and approve the files first.")
		}
		base, _, _ := strings.Cut(q.Name, ".")
		if q.Name != strings.TrimSpace(q.Name) || !sourceName.MatchString(q.Name) || sourceDevice.MatchString(base) {
			return nil, errors.New("Use 1–48 letters, numbers, spaces, plus signs, underscores or hyphens for the profile name.")
		}
		// Each approval works once.
		sourcePlansMu.Lock()
		plan, ok := sourcePlans[q.Plan]
		delete(sourcePlans, q.Plan)
		sourcePlansMu.Unlock()
		// An update approval only works through the update step.
		if !ok || len(plan.drop) > 0 || plan.instance != q.Instance || time.Now().After(plan.expires) {
			return nil, errors.New("This review expired. Choose the mod and review it again.")
		}
		c := sourceClient{key: a.curseKey()}
		return startModJob(20*time.Minute, func(ctx context.Context) (any, error) { return c.add(ctx, plan, q.Name, a.home) })
	case "search", "versions", "plan":
		if q.Source != "modrinth" && q.Source != "curseforge" {
			return nil, errors.New("Choose Modrinth or CurseForge.")
		}
		c := sourceClient{key: a.curseKey()}
		if op == "search" {
			query := strings.TrimSpace(q.Query)
			if len([]rune(query)) > 60 || strings.ContainsFunc(query, func(r rune) bool { return !unicode.IsPrint(r) }) {
				return nil, errors.New("Search with up to 60 characters.")
			}
			return startModJob(30*time.Second, func(ctx context.Context) (any, error) { return c.search(ctx, q.Source, q.Instance, query) })
		}
		if !validSourceID(q.Source, q.Project) {
			return nil, errors.New("Choose a mod from the search results.")
		}
		if op == "versions" {
			return startModJob(40*time.Second, func(ctx context.Context) (any, error) { return c.versions(ctx, q.Source, q.Instance, q.Project) })
		}
		if !validSourceID(q.Source, q.Release) {
			return nil, errors.New("Choose a release first.")
		}
		return startModJob(5*time.Minute, func(ctx context.Context) (any, error) {
			return c.plan(ctx, q.Source, q.Instance, q.Project, q.Release)
		})
	}
	return nil, errors.New("Unsupported mod action.")
}

// sourcePage builds official addresses from checked IDs. The page never supplies a URL.
func sourcePage(q sourceRequest) (string, error) {
	bad := errors.New("Choose an item from the list.")
	switch q.Kind {
	case "console":
		return "https://console.curseforge.com/", nil
	case "search":
		if !sourceGame.MatchString(q.Game) || len(q.Query) > 240 {
			return "", bad
		}
		if q.Source == "modrinth" {
			return "https://modrinth.com/mods?" + url.Values{"q": {q.Query}, "v": {q.Game}, "g": {"categories:fabric"}}.Encode(), nil
		}
		return curseSite + "search?" + url.Values{"class": {"mc-mods"}, "version": {q.Game}, "gameVersionTypeId": {"4"}, "search": {q.Query}}.Encode(), nil
	case "project", "release":
		if !validSourceID(q.Source, q.Project) || (q.Kind == "release" && !validSourceID(q.Source, q.Release)) {
			return "", bad
		}
		page, middle := "https://modrinth.com/mod/"+q.Project, "/version/"
		if q.Source == "curseforge" {
			if !curseSlug.MatchString(q.Slug) {
				return "", bad
			}
			page, middle = curseSite+"mc-mods/"+q.Slug, "/files/"
		}
		if q.Kind == "release" {
			page += middle + q.Release
		}
		return page, nil
	}
	return "", bad
}

func validSourceID(source, id string) bool {
	switch source {
	case "modrinth":
		return modrinthID.MatchString(id)
	case "curseforge":
		n, err := strconv.ParseInt(id, 10, 32)
		return err == nil && n > 0 && curseID.MatchString(id)
	}
	return false
}

func validSourceFile(name string) bool {
	base, _, _ := strings.Cut(name, ".")
	return sourceFile.MatchString(name) && name[0] != ' ' && name[0] != '.' && !sourceDevice.MatchString(strings.TrimRight(base, " "))
}

// CurseForge key. DPAPI ties the saved file to this Windows account. The key
// is never returned to the page, logged or sent anywhere except CurseForge.

func validCurseKey(key string) bool {
	return key != "" && len(key) <= 512 && !strings.ContainsFunc(key, func(r rune) bool { return r < 33 || r > 126 })
}

type dataBlob struct {
	size uint32
	data *byte
}

func dpapi(procedure string, in []byte) ([]byte, error) {
	if len(in) == 0 {
		return nil, errors.New("empty data")
	}
	source, out := dataBlob{uint32(len(in)), &in[0]}, dataBlob{}
	const uiForbidden = 1
	ok, _, err := syscall.NewLazyDLL("crypt32.dll").NewProc(procedure).Call(
		uintptr(unsafe.Pointer(&source)), 0, 0, 0, 0, uiForbidden, uintptr(unsafe.Pointer(&out)))
	runtime.KeepAlive(in)
	if ok == 0 {
		return nil, err
	}
	defer syscall.LocalFree(syscall.Handle(unsafe.Pointer(out.data)))
	return bytes.Clone(unsafe.Slice(out.data, out.size)), nil
}

func (a *app) curseKey() string {
	if sourceEnvKey != "" {
		return sourceEnvKey
	}
	root, err := os.OpenRoot(a.home)
	if err != nil {
		return ""
	}
	defer root.Close()
	sealed, err := readPrism(root, curseKeyFile, 8192)
	if err != nil {
		return ""
	}
	key, err := dpapi("CryptUnprotectData", sealed)
	if err != nil || !validCurseKey(string(key)) {
		return ""
	}
	return string(key)
}

func (a *app) curseKeyState() any {
	_, err := os.Lstat(filepath.Join(a.home, curseKeyFile))
	return map[string]any{"saved": err == nil, "ready": a.curseKey() != "", "environment": sourceEnvKey != ""}
}

func (a *app) saveCurseKey(key string) error {
	if !validCurseKey(key) {
		return errors.New("Check the API key. Paste it without spaces or line breaks.")
	}
	failed := errors.New("Could not save the key on this PC.")
	sealed, err := dpapi("CryptProtectData", []byte(key))
	if err != nil {
		return failed
	}
	if err = os.MkdirAll(a.home, 0700); err != nil {
		return failed
	}
	temp, err := os.CreateTemp(a.home, ".curseforge-*")
	if err != nil {
		return failed
	}
	defer os.Remove(temp.Name())
	_, err = temp.Write(sealed)
	if err = errors.Join(err, temp.Sync(), temp.Close()); err != nil {
		return failed
	}
	if os.Rename(temp.Name(), filepath.Join(a.home, curseKeyFile)) != nil {
		return failed
	}
	return nil
}

// Only these two hosts receive the key. modHTTP never follows a redirect.
func (c sourceClient) curse(ctx context.Context, link string, limit int64, out io.Writer) error {
	if c.key == "" || !(strings.HasPrefix(link, curseAPIRoot+"/") || strings.HasPrefix(link, curseCDNRoot)) {
		return errCurseBrowser
	}
	req, err := http.NewRequestWithContext(ctx, "GET", link, nil)
	if err != nil {
		return errCurseBrowser
	}
	req.Header.Set("User-Agent", "GameHarbor/0.1 (Windows desktop mod sources)")
	req.Header.Set("x-api-key", c.key)
	resp, err := modHTTP.Do(req)
	if err != nil {
		return errCurseBrowser
	}
	defer resp.Body.Close()
	if resp.StatusCode == http.StatusUnauthorized || resp.StatusCode == http.StatusForbidden {
		return errCurseKey
	}
	if resp.StatusCode != http.StatusOK || resp.ContentLength > limit {
		return errCurseBrowser
	}
	n, err := io.Copy(out, io.LimitReader(resp.Body, limit+1))
	if err != nil || n > limit {
		return errCurseBrowser
	}
	return nil
}

func (c sourceClient) curseData(ctx context.Context, path string, params url.Values, out any) error {
	link := curseAPIRoot + path
	if len(params) > 0 {
		link += "?" + params.Encode()
	}
	var raw bytes.Buffer
	if err := c.curse(ctx, link, 8<<20, &raw); err != nil {
		return err
	}
	var page struct{ Data json.RawMessage }
	if bytes.Contains(raw.Bytes(), []byte(c.key)) || json.Unmarshal(raw.Bytes(), &page) != nil || json.Unmarshal(page.Data, out) != nil {
		return errCurseBrowser
	}
	return nil
}

// Provider metadata

type modrinthMod struct {
	ID          string   `json:"id"`
	ProjectID   string   `json:"project_id"` // Search results only.
	ProjectType string   `json:"project_type"`
	Status      string   `json:"status"`
	Slug        string   `json:"slug"`
	Title       string   `json:"title"`
	Author      string   `json:"author"`
	Description string   `json:"description"`
	ClientSide  string   `json:"client_side"`
	ServerSide  string   `json:"server_side"`
	Categories  []string `json:"categories"`
	Versions    []string `json:"versions"`
}

func (m modrinthMod) project(id string) (sourceProject, error) {
	p := sourceProject{source: "modrinth", id: id, title: modText(m.Title, 128), slug: m.Slug, client: m.ClientSide, server: m.ServerSide}
	if m.ProjectType != "mod" || !modrinthID.MatchString(id) || p.title == "" || !modrinthSlug.MatchString(m.Slug) {
		return p, errSourceItem
	}
	return p, nil
}

type curseMod struct {
	ID, GameID, ClassID, Status       int64
	Name, Slug, Summary               string
	IsAvailable, AllowModDistribution bool
	Authors                           []struct{ Name string }
}

func (m curseMod) project() (sourceProject, error) {
	p := sourceProject{source: "curseforge", id: strconv.FormatInt(m.ID, 10), title: modText(m.Name, 128), slug: m.Slug, distribute: m.AllowModDistribution}
	if m.GameID != 432 || m.ClassID != 6 || m.Status != 4 || !m.IsAvailable || !validSourceID(p.source, p.id) ||
		p.title == "" || !curseSlug.MatchString(m.Slug) {
		return p, errSourceItem
	}
	return p, nil
}

type sourceRelease struct {
	modrinthRelease
	Dependencies []struct {
		Version string `json:"version_id"`
		Project string `json:"project_id"`
		Type    string `json:"dependency_type"`
	} `json:"dependencies"`
}

type curseFile struct {
	ID, GameID, ModID, FileStatus, ReleaseType, FileLength int64
	IsAvailable, IsServerPack, IsEarlyAccessContent        bool
	DisplayName, FileName, FileDate, DownloadURL           string
	GameVersions                                           []string
	Hashes                                                 []struct {
		Value string
		Algo  int
	}
	Dependencies []struct{ ModID, RelationType int64 }
}

// sourceCDN binds a link to its project, file ID and filename, then rebuilds it.
func sourceCDN(source, project, release, file, link string) string {
	if !validSourceFile(file) {
		return ""
	}
	prefix := "https://cdn.modrinth.com/data/" + project + "/versions/" + release + "/"
	if source == "curseforge" {
		match := curseLink.FindStringSubmatch(link)
		id, err := strconv.Atoi(release)
		if match == nil || err != nil {
			return ""
		}
		high, _ := strconv.Atoi(match[1])
		low, _ := strconv.Atoi(match[2])
		if high != id/1000 || low != id%1000 {
			return ""
		}
		prefix = curseCDNRoot + match[1] + "/" + match[2] + "/"
	}
	leaf, ok := strings.CutPrefix(link, prefix)
	decoded, err := url.PathUnescape(leaf)
	if !ok || err != nil || decoded != file {
		return ""
	}
	return prefix + strings.NewReplacer("+", "%2B", "@", "%40").Replace(url.PathEscape(file))
}

func (i sourceItem) check(published string) (sourceItem, error) {
	var err error
	i.published, err = time.Parse(time.RFC3339, published)
	if err != nil || !slices.Contains([]string{"release", "beta", "alpha"}, i.kind) || i.size <= 0 || i.size > maxPrismJar || !validSourceFile(i.file) {
		return i, errSourceItem
	}
	return i, nil
}

func (r sourceRelease) item(p sourceProject, game string) (sourceItem, error) {
	i := sourceItem{source: p.source, project: p.id, title: p.title, slug: p.slug, release: r.ID,
		name: modText(r.Name, 128), number: modText(r.Number, 128), kind: r.Type, side: "both", loader: p.loader}
	fits := slices.ContainsFunc(sourceLoaders(p.loader), func(l string) bool { return slices.Contains(r.Loaders, l) })
	if r.ProjectID != p.id || r.Status != "listed" || !modrinthID.MatchString(r.ID) || len(r.Files) == 0 ||
		!fits || !slices.Contains(r.GameVersions, game) || len(r.Dependencies) > 500 {
		return i, errSourceItem
	}
	// Modrinth uses the first file when none is marked as primary.
	file, primary := r.Files[0], 0
	for _, f := range r.Files {
		if f.Primary {
			file = f
			primary++
		}
	}
	i.file, i.size = file.Filename, file.Size
	i.sha1, i.sha512 = strings.ToLower(file.Hashes["sha1"]), strings.ToLower(file.Hashes["sha512"])
	if primary > 1 || !sourceSHA1.MatchString(i.sha1) || !modrinthHash.MatchString(i.sha512) {
		return i, errSourceItem
	}
	i.link = sourceCDN(p.source, p.id, r.ID, i.file, file.URL)
	// Some older links use the display version. Those stay manual so every
	// download remains tied to an exact release ID.
	if i.link == "" && (!sourceNumber.MatchString(r.Number) ||
		(sourceCDN(p.source, p.id, r.Number, i.file, file.URL) == "" &&
			sourceCDN(p.source, p.id, strings.ReplaceAll(r.Number, "+", "%2B"), i.file, file.URL) == "")) {
		return i, errSourceItem
	}
	switch r.Environment {
	case "singleplayer_only", "client_only", "client_only_server_optional":
		i.side = "client"
	case "server_only", "server_only_client_optional", "dedicated_server_only":
		i.side = "server"
	default:
		if p.server == "unsupported" {
			i.side = "client"
		} else if p.client == "unsupported" {
			i.side = "server"
		}
	}
	for _, d := range r.Dependencies {
		if d.Type != "required" && d.Type != "incompatible" {
			continue
		}
		if d.Type == "incompatible" && d.Project == "" && d.Version == "" {
			continue // A filename alone cannot identify a provider project.
		}
		if (d.Project == "" && d.Version == "") || (d.Project != "" && !modrinthID.MatchString(d.Project)) ||
			(d.Version != "" && !modrinthID.MatchString(d.Version)) {
			return i, errors.New("A dependency has no project ID. Review the author’s instructions.")
		}
		if d.Type == "incompatible" {
			i.conflicts = append(i.conflicts, sourceDep{d.Project, d.Version})
		} else {
			i.deps = append(i.deps, sourceDep{d.Project, d.Version})
		}
	}
	return i.check(r.Published)
}

func (f curseFile) item(p sourceProject, game string) (sourceItem, error) {
	name := modText(f.DisplayName, 128)
	i := sourceItem{source: p.source, project: p.id, title: p.title, slug: p.slug, release: strconv.FormatInt(f.ID, 10),
		name: name, number: name, file: f.FileName, size: f.FileLength, side: "both", loader: p.loader}
	fits := slices.ContainsFunc(sourceLoaders(p.loader), func(l string) bool { return slices.Contains(f.GameVersions, modLoaders[l].name) })
	if strconv.FormatInt(f.ModID, 10) != p.id || f.GameID != 432 || !validSourceID(p.source, i.release) || !f.IsAvailable ||
		(f.FileStatus != 4 && f.FileStatus != 10) || f.IsServerPack || f.IsEarlyAccessContent ||
		!slices.Contains(f.GameVersions, game) || !fits ||
		f.ReleaseType < 1 || f.ReleaseType > 3 || len(f.Dependencies) > 500 {
		return i, errSourceItem
	}
	i.kind = []string{"release", "beta", "alpha"}[f.ReleaseType-1]
	var hashes []string
	for _, h := range f.Hashes {
		if h.Algo == 1 {
			hashes = append(hashes, strings.ToLower(h.Value))
		}
	}
	if len(hashes) == 1 && sourceSHA1.MatchString(hashes[0]) {
		i.sha1 = hashes[0]
		// Respect authors who only allow downloads from the CurseForge site.
		if p.distribute {
			i.link = sourceCDN(p.source, p.id, i.release, i.file, f.DownloadURL)
		}
	}
	for _, d := range f.Dependencies {
		if d.RelationType != 3 && d.RelationType != 5 {
			continue
		}
		id := strconv.FormatInt(d.ModID, 10)
		if !validSourceID(p.source, id) {
			return i, errSourceItem
		}
		if d.RelationType == 5 {
			i.conflicts = append(i.conflicts, sourceDep{project: id})
		} else {
			i.deps = append(i.deps, sourceDep{project: id})
		}
	}
	return i.check(f.FileDate)
}

func (c sourceClient) project(ctx context.Context, source, id string) (sourceProject, error) {
	var p sourceProject
	var err error
	if source == "modrinth" {
		var m modrinthMod
		if err = modrinthAPI(ctx, "project/"+id, nil, &m); err != nil {
			return p, err
		}
		if m.Status != "approved" {
			return p, errSourceItem
		}
		p, err = m.project(m.ID)
	} else {
		var m curseMod
		if err = c.curseData(ctx, "/"+id, nil, &m); err != nil {
			return p, err
		}
		p, err = m.project()
	}
	if err == nil && p.id != id {
		err = errSourceItem
	}
	p.loader = c.loader
	return p, err
}

// decodeItem checks one release. Listings skip rows that fail.
func decodeItem(raw []byte, p sourceProject, game string) (sourceItem, error) {
	if p.source == "modrinth" {
		var r sourceRelease
		if json.Unmarshal(raw, &r) != nil {
			return sourceItem{}, errSourceItem
		}
		return r.item(p, game)
	}
	var f curseFile
	if json.Unmarshal(raw, &f) != nil {
		return sourceItem{}, errSourceItem
	}
	return f.item(p, game)
}

func (c sourceClient) releases(ctx context.Context, source, project, game string) ([]sourceItem, error) {
	p, err := c.project(ctx, source, project)
	if err != nil {
		return nil, err
	}
	var rows []json.RawMessage
	if source == "modrinth" {
		games, _ := json.Marshal([]string{game})
		loaders, _ := json.Marshal(sourceLoaders(c.loader))
		err = modrinthAPI(ctx, "project/"+project+"/version", url.Values{
			"loaders": {string(loaders)}, "game_versions": {string(games)}, "include_changelog": {"false"}}, &rows)
	} else {
		// CurseForge filters by one loader at a time.
		for _, loader := range sourceLoaders(c.loader) {
			var page []json.RawMessage
			if err = c.curseData(ctx, "/"+project+"/files", url.Values{"gameVersion": {game}, "modLoaderType": {modLoaders[loader].curse}, "pageSize": {"50"}}, &page); err != nil {
				break
			}
			rows = append(rows, page...)
		}
	}
	if err != nil {
		return nil, err
	}
	var items []sourceItem
	for _, raw := range rows {
		item, err := decodeItem(raw, p, game)
		if err == nil && !slices.ContainsFunc(items, func(i sourceItem) bool { return i.release == item.release }) {
			items = append(items, item)
		}
	}
	slices.SortStableFunc(items, func(x, y sourceItem) int { return y.published.Compare(x.published) })
	return items[:min(len(items), 50)], nil
}

func (c sourceClient) release(ctx context.Context, source, project, release, game string) (sourceItem, error) {
	p, err := c.project(ctx, source, project)
	if err != nil {
		return sourceItem{}, err
	}
	var raw json.RawMessage
	if source == "modrinth" {
		err = modrinthAPI(ctx, "version/"+release, nil, &raw)
	} else {
		err = c.curseData(ctx, "/"+project+"/files/"+release, nil, &raw)
	}
	if err != nil {
		return sourceItem{}, err
	}
	item, err := decodeItem(raw, p, game)
	if err != nil {
		return item, err
	}
	if item.release != release {
		return item, errors.New("The provider returned a different file.")
	}
	// Modrinth can name a required version without its project.
	missing := []string{}
	for _, d := range item.deps {
		if d.project == "" && !slices.Contains(missing, d.release) {
			missing = append(missing, d.release)
		}
	}
	if len(missing) == 0 {
		return item, nil
	}
	if len(missing) > maxSourceFiles {
		return item, errSourceItem
	}
	ids, _ := json.Marshal(missing)
	var rows []modrinthRelease
	if err = modrinthAPI(ctx, "versions", url.Values{"ids": {string(ids)}}, &rows); err != nil {
		return item, err
	}
	owners := map[string]string{}
	for _, r := range rows {
		if modrinthID.MatchString(r.ProjectID) {
			owners[r.ID] = r.ProjectID
		}
	}
	for n, d := range item.deps {
		if d.project == "" {
			if item.deps[n].project = owners[d.release]; item.deps[n].project == "" {
				return item, errors.New("A required dependency is no longer available. Review the author’s instructions.")
			}
		}
	}
	return item, nil
}

func (c sourceClient) search(ctx context.Context, source, instance, query string) (any, error) {
	profile, err := sourceProfileOnly(instance)
	if err != nil {
		return nil, err
	}
	game := profile.Minecraft
	results := []map[string]any{}
	add := func(p sourceProject, author, description string) {
		if len(results) < sourceHits {
			results = append(results, map[string]any{"project": p.id, "title": p.title, "slug": p.slug,
				"author": modText(author, 128), "description": modText(description, 300)})
		}
	}
	reply := map[string]any{"game": game, "message": ""}
	if source == "modrinth" {
		facets, _ := json.Marshal([][]string{{"project_type:mod"}, {"categories:fabric"}, {"versions:" + game}})
		index := "relevance"
		if query == "" {
			index = "downloads"
		}
		var page struct{ Hits []json.RawMessage }
		if err = modrinthAPI(ctx, "search", url.Values{"query": {query}, "facets": {string(facets)},
			"limit": {strconv.Itoa(sourceHits)}, "index": {index}}, &page); err != nil {
			return nil, err
		}
		for _, raw := range page.Hits {
			var m modrinthMod
			if json.Unmarshal(raw, &m) != nil || !slices.Contains(m.Categories, "fabric") || !slices.Contains(m.Versions, game) {
				continue
			}
			if p, err := m.project(m.ProjectID); err == nil {
				add(p, m.Author, m.Description)
			}
		}
	} else {
		params := url.Values{"gameId": {"432"}, "classId": {"6"}, "gameVersion": {game}, "modLoaderType": {"4"},
			"searchFilter": {query}, "pageSize": {strconv.Itoa(sourceHits)}}
		if query == "" {
			params.Set("sortField", "2")
			params.Set("sortOrder", "desc")
		}
		var rows []json.RawMessage
		err = c.curseData(ctx, "/search", params, &rows)
		var unavailable curseError
		if errors.As(err, &unavailable) {
			reply["message"] = unavailable.Error()
		} else if err != nil {
			return nil, err
		}
		for _, raw := range rows {
			var m curseMod
			if json.Unmarshal(raw, &m) != nil {
				continue
			}
			if p, err := m.project(); err == nil {
				var authors []string
				for _, author := range m.Authors[:min(len(m.Authors), 3)] {
					authors = append(authors, author.Name)
				}
				add(p, strings.Join(authors, ", "), m.Summary)
			}
		}
	}
	reply["results"] = results
	return reply, nil
}

func (c sourceClient) versions(ctx context.Context, source, instance, project string) (any, error) {
	profile, err := sourceProfileOnly(instance)
	if err != nil {
		return nil, err
	}
	items, err := c.releases(ctx, source, project, profile.Minecraft)
	if err != nil {
		return nil, err
	}
	rows := []map[string]any{}
	for _, i := range items {
		rows = append(rows, map[string]any{"release": i.release, "name": i.name, "number": i.number, "type": i.kind,
			"published": i.published.Format(time.DateOnly), "manual": i.manual(), "size": i.size})
	}
	return map[string]any{"versions": rows, "game": profile.Minecraft}, nil
}

// Installed profile

type sourceMeta struct {
	id, environment string
	minecraft       json.RawMessage
	sha1, sha512    string
	version         string
	depends, breaks map[string]json.RawMessage
	others          []sourceID   // Further mods in the same Forge or NeoForge file.
	provides        []string     // Aliases, for Quilt instances only.
	rules           []sourceRule // Requirements in the Quilt, Forge and NeoForge formats.
}

// readSourceJar hashes a JAR and reads its descriptor for this loader. It
// never extracts or runs it. The hashes are set even without a descriptor.
func readSourceJar(in io.ReaderAt, size int64, loader string) (sourceMeta, error) {
	var m sourceMeta
	short, long := sha1.New(), sha512.New()
	n, err := io.Copy(io.MultiWriter(short, long), io.NewSectionReader(in, 0, size))
	if err != nil || n != size {
		return m, errors.New("A mod file could not be read in full.")
	}
	m.sha1, m.sha512 = fmt.Sprintf("%x", short.Sum(nil)), fmt.Sprintf("%x", long.Sum(nil))
	err = m.describe(in, size, loader)
	return m, err
}

// checkSourceVersion rejects only a definite mismatch. Fabric evaluates the rest.
func checkSourceVersion(raw json.RawMessage, game string) error {
	var rules []string
	if len(raw) == 0 {
		return nil
	}
	if json.Unmarshal(raw, &rules) != nil {
		var rule string
		if json.Unmarshal(raw, &rule) != nil {
			return nil
		}
		rules = []string{rule}
	}
	numbers := func(value string) []int {
		var parts []int
		for _, part := range strings.Split(value, ".") {
			n, err := strconv.Atoi(part)
			if err != nil {
				return nil
			}
			parts = append(parts, n)
		}
		return parts
	}
	fails := func(term string) bool {
		m := sourceTerm.FindStringSubmatch(term)
		if m == nil {
			return false
		}
		want, have := numbers(m[2]), numbers(game)
		if want == nil || have == nil {
			return false
		}
		if m[3] != "" {
			return m[1] == "" && !slices.Equal(have[:min(len(have), len(want))], want)
		}
		for len(want) < 4 {
			want = append(want, 0)
		}
		for len(have) < 4 {
			have = append(have, 0)
		}
		order := slices.Compare(have, want)
		switch m[1] {
		case "<":
			return order >= 0
		case ">":
			return order <= 0
		case "<=":
			return order > 0
		case ">=":
			return order < 0
		}
		return order != 0
	}
	for _, rule := range rules {
		if !slices.ContainsFunc(strings.Fields(rule), fails) {
			return nil
		}
	}
	if len(rules) == 0 {
		return nil
	}
	return errors.New("This mod requires a different Minecraft version. Choose a file for " + game + ".")
}

// parsePackwiz reads the flat strings and integers in Prism's mod records.
// Anything unusual is ignored, and a record only counts if its hash matches.
func parsePackwiz(raw []byte) map[string]string {
	values, section := map[string]string{}, ""
	for _, line := range strings.Split(string(raw), "\n") {
		line = strings.TrimSpace(line)
		if strings.Contains(line, `"""`) || strings.Contains(line, `'''`) {
			return nil
		}
		if strings.HasPrefix(line, "[") {
			section = strings.TrimSpace(strings.Trim(line, "[]")) + "."
			continue
		}
		key, value, ok := strings.Cut(line, "=")
		if !ok || strings.HasPrefix(line, "#") {
			continue
		}
		key, value = section+strings.TrimSpace(key), strings.TrimSpace(value)
		switch {
		case len(value) > 1 && value[0] == '\'' && strings.IndexByte(value[1:], '\'') == len(value)-2:
			value = value[1 : len(value)-1]
		case strings.HasPrefix(value, `"`):
			text, err := strconv.Unquote(value)
			if err != nil {
				continue
			}
			value = text
		case !sourceDigits.MatchString(value):
			continue
		}
		if _, duplicate := values[key]; duplicate {
			return nil
		}
		values[key] = value
	}
	return values
}

func sourceRecords(mods *os.Root) map[string]map[string]string {
	records := map[string]map[string]string{}
	if info, err := mods.Lstat(".index"); err != nil || !info.IsDir() {
		return records
	}
	folder, err := mods.OpenRoot(".index")
	if err != nil {
		return records
	}
	defer folder.Close()
	entries, err := fs.ReadDir(folder.FS(), ".")
	if err != nil || len(entries) > 2048 {
		return records
	}
	for _, entry := range entries {
		if !strings.HasSuffix(entry.Name(), ".pw.toml") {
			continue
		}
		raw, _, err := readPrismToken(folder, entry.Name(), 65536)
		if err != nil {
			continue
		}
		record := parsePackwiz(raw)
		file := record["filename"]
		if _, ambiguous := records[file]; ambiguous {
			record = nil
		}
		if file != "" {
			records[file] = record
		}
	}
	return records
}

// sourceOrigin trusts a Prism record only when it identifies the local bytes.
func sourceOrigin(r map[string]string, m sourceMeta) (project, release string) {
	hash, format := strings.ToLower(r["download.hash"]), r["download.hash-format"]
	if !(format == "sha512" && hash == m.sha512) && !(format == "sha1" && hash == m.sha1) {
		return "", ""
	}
	if r["download.mode"] == "metadata:curseforge" {
		project, release = r["update.curseforge.project-id"], r["update.curseforge.file-id"]
		if validSourceID("curseforge", project) && validSourceID("curseforge", release) {
			return "curseforge/" + project, release
		}
		return "", ""
	}
	match := exactModrinthLink(r["download.url"], r["update.modrinth.mod-id"], r["update.modrinth.version"], r["x-prismlauncher-version-number"])
	if format == "sha512" && r["download.mode"] == "url" && match != nil {
		leaf, err := url.PathUnescape(match[3])
		if err == nil && validSourceFile(leaf) {
			return "modrinth/" + match[1], r["update.modrinth.version"]
		}
	}
	return "", ""
}

type sourceProfile struct {
	prismProfile
	revision string
	files    map[string]bool   // Lowercase names of enabled JARs.
	ids      map[string]bool   // Mod IDs.
	aliases  map[string]bool   // Other IDs that mods in a Quilt instance provide.
	hashes   map[string]bool   // SHA-1 and SHA-512.
	projects map[string]string // "provider/project" to release.
	total    int64
	jars     map[string]sourceJar // Enabled JARs by lowercase filename.
	drop     map[string]bool
	reviewed string
}

type sourceJar struct {
	meta             sourceMeta
	size             int64
	project, release string
	file             string // Original spelling.
}

// without forgets the JARs that an update will leave out of the new copy.
func (s sourceProfile) without(drop map[string]bool) sourceProfile {
	out := s
	out.drop = drop
	out.files, out.ids, out.hashes, out.projects, out.total = map[string]bool{}, map[string]bool{}, map[string]bool{}, map[string]string{}, 0
	out.aliases = map[string]bool{}
	for name, jar := range s.jars {
		if drop[name] {
			continue
		}
		out.files[name] = true
		for _, mod := range jar.meta.mods() {
			out.ids[mod.id] = true
		}
		for _, alias := range jar.meta.provides {
			out.aliases[alias] = true
		}
		out.hashes[jar.meta.sha1], out.hashes[jar.meta.sha512] = true, true
		out.total += jar.size
		if jar.project != "" {
			out.projects[jar.project] = jar.release
		}
	}
	return out
}

// openSourceProfile accepts other loaders for updates only.
func openSourceProfile(id string, update bool) (*os.Root, prismProfile, error) {
	var p prismProfile
	if id == "" || len(id) > 255 || strings.HasPrefix(id, ".") || strings.ContainsAny(id, "/\\:\x00") {
		return nil, p, errors.New("Choose a Prism profile from the list.")
	}
	dir, err := prismInstances()
	if err != nil {
		return nil, p, err
	}
	missing := errors.New("This Prism profile is unavailable. Refresh the list.")
	root, err := os.OpenRoot(dir)
	if err != nil {
		return nil, p, missing
	}
	defer root.Close()
	if info, err := root.Lstat(id); err != nil || !info.IsDir() {
		return nil, p, missing
	}
	instance, err := root.OpenRoot(id)
	if err != nil {
		return nil, p, missing
	}
	if p, err = readPrismProfile(instance, id); err != nil {
		instance.Close()
		return nil, p, missing
	}
	if !p.Fabric && !update || !sourceGame.MatchString(p.Minecraft) {
		instance.Close()
		if update {
			return nil, p, errors.New("Choose a profile for Minecraft 1.20.5–1.21.x or 26.x.")
		}
		return nil, p, errors.New("Choose a Fabric profile for Minecraft 1.20.5–1.21.x or 26.x.")
	}
	return instance, p, nil
}

func sourceProfileOnly(id string) (prismProfile, error) {
	root, p, err := openSourceProfile(id, false)
	if err == nil {
		root.Close()
	}
	return p, err
}

// inspectSources reads every enabled mod in a Fabric profile. Its revision
// changes with any of them.
func inspectSources(ctx context.Context, id string) (sourceProfile, error) {
	return inspectModSources(ctx, id, false)
}

// inspectModSources also reads the other loaders when making an update.
func inspectModSources(ctx context.Context, id string, update bool) (sourceProfile, error) {
	s := sourceProfile{files: map[string]bool{}, ids: map[string]bool{}, aliases: map[string]bool{}, hashes: map[string]bool{}, projects: map[string]string{}, jars: map[string]sourceJar{}}
	instance, p, err := openSourceProfile(id, update)
	if err != nil {
		return s, err
	}
	defer instance.Close()
	s.prismProfile = p
	unreadable := errors.New("Could not read this profile’s mods folder. Linked folders are not supported.")
	config, err := readPrism(instance, "instance.cfg", 1<<20)
	if err != nil {
		return s, unreadable
	}
	manifest, err := readPrism(instance, "mmc-pack.json", 2<<20)
	if err != nil {
		return s, unreadable
	}
	loader := manifestLoader(manifest)
	if loader == "" {
		return s, errMixedLoaders
	}
	mark := sha256.New()
	fmt.Fprintf(mark, "%q\n%q\n", config, manifest)
	game := "minecraft"
	if _, err := instance.Lstat(game); errors.Is(err, fs.ErrNotExist) {
		game = ".minecraft"
	}
	for _, path := range []string{game, game + "/mods"} {
		info, err := instance.Lstat(path)
		if errors.Is(err, fs.ErrNotExist) {
			s.revision = fmt.Sprintf("%x", mark.Sum(nil))
			return s, nil
		}
		if err != nil || !info.IsDir() {
			return s, unreadable
		}
	}
	mods, err := instance.OpenRoot(game + "/mods")
	if err != nil {
		return s, unreadable
	}
	defer mods.Close()
	entries, err := fs.ReadDir(mods.FS(), ".")
	if err != nil {
		return s, unreadable
	}
	records := sourceRecords(mods)
	for _, entry := range entries {
		name, disabled := strings.CutSuffix(entry.Name(), ".disabled")
		if !strings.HasSuffix(strings.ToLower(name), ".jar") {
			continue
		}
		if ctx.Err() != nil {
			return s, errors.New("Reading the profile took too long. Try again.")
		}
		fmt.Fprintf(mark, "%q\n", entry.Name())
		if disabled {
			continue
		}
		file, size, _, err := openPrismToken(mods, entry.Name(), maxPrismJar)
		if err != nil {
			return s, errors.New("An enabled mod is a link, is unreadable or exceeds 256 MB: " + modText(name, 160))
		}
		meta, err := readSourceJar(file, size, loader)
		file.Close()
		if err != nil {
			return s, errors.New(modText(name, 160) + ": " + err.Error())
		}
		for _, mod := range meta.mods() {
			if s.ids[mod.id] {
				return s, errors.New("Turn off duplicate copies of " + modText(mod.id, 100) + " in Prism before adding mods.")
			}
			s.ids[mod.id] = true
		}
		for _, alias := range meta.provides {
			s.aliases[alias] = true
		}
		s.total += size
		s.files[strings.ToLower(name)] = true
		s.hashes[meta.sha1], s.hashes[meta.sha512] = true, true
		if len(s.files) > maxSourceMods || s.total > maxSourceTotal {
			return s, errors.New("Use up to 500 mods and 1.5 GB per profile.")
		}
		project, release := sourceOrigin(records[name], meta)
		if project != "" {
			s.projects[project] = release
		}
		s.jars[strings.ToLower(name)] = sourceJar{meta, size, project, release, name}
		fmt.Fprintf(mark, "%s %q %q\n", meta.sha512, project, release)
	}
	s.revision = fmt.Sprintf("%x", mark.Sum(nil))
	return s, nil
}

// Review

func (c sourceClient) resolve(ctx context.Context, source, project, release string, s sourceProfile) ([]sourceItem, error) {
	var items []sourceItem
	var visit func(project, release string, top bool) error
	visit = func(project, release string, top bool) error {
		if old, ok := s.projects[source+"/"+project]; ok {
			if top || (release != "" && old != release) {
				return errors.New("A version of this mod is already enabled. Use a copy with it turned off.")
			}
			return nil
		}
		if n := slices.IndexFunc(items, func(i sourceItem) bool { return i.project == project }); n >= 0 {
			if release != "" && items[n].release != release {
				return errors.New("Two mods need different versions of a dependency.")
			}
			if release != "" {
				// A later exact requirement rules out reusing an arbitrary installed version.
				items[n].reuse = false
			}
			return nil
		}
		if len(items) >= maxSourceFiles {
			return errors.New("This selection needs over 20 files. Install a smaller group first.")
		}
		pinned := release != ""
		if !top && !pinned && s.ids["fabric-api"] && (project == "P7dR8mSH" || project == "306612") {
			return nil
		}
		if !pinned {
			choices, err := c.releases(ctx, source, project, s.Minecraft)
			if err != nil {
				return err
			}
			n := slices.IndexFunc(choices, func(i sourceItem) bool { return i.kind == "release" })
			if n < 0 {
				return errors.New("A required dependency has no stable matching file. Review it separately.")
			}
			release = choices[n].release
		}
		item, err := c.release(ctx, source, project, release, s.Minecraft)
		if err != nil {
			return err
		}
		if !top && (s.hashes[item.sha1] || s.hashes[item.sha512]) {
			return nil
		}
		item.reuse = !top && !pinned
		items = append(items, item)
		if item.manual() {
			return nil
		}
		for _, dep := range item.deps {
			if err := visit(dep.project, dep.release, false); err != nil {
				return err
			}
		}
		return nil
	}
	if err := visit(project, release, true); err != nil {
		return nil, err
	}
	return items, nil
}

func (c sourceClient) plan(ctx context.Context, source, instance, project, release string) (any, error) {
	s, err := inspectSources(ctx, instance)
	if err != nil {
		return nil, err
	}
	items, err := c.resolve(ctx, source, project, release, s)
	if err != nil {
		return nil, err
	}
	return savePlan(s, items, "Harbor reuses installed libraries when no exact release is required. Check the authors’ notes before playing.")
}

// Check the proposed copy before granting approval. Only the visual summary is capped.
func dependencyReview(s sourceProfile, items []sourceItem) ([]map[string]any, error) {
	files := map[string]updateInstalled{}
	releases := map[string]string{}
	for name, jar := range s.jars {
		if jar.project != "" && !s.drop[name] {
			files[jar.project] = updateInstalled{jar.release, jar.file}
		}
	}
	for _, item := range items {
		if item.source != "local" {
			files[item.source+"/"+item.project] = updateInstalled{item.release, item.file}
		}
	}
	for project, row := range files {
		source, _, _ := strings.Cut(project, "/")
		releases[source+"/"+row.release] = row.file
	}
	links := []map[string]any{}
	for _, item := range items {
		for _, dep := range item.conflicts {
			row := files[item.source+"/"+dep.project]
			other := row.file
			if dep.project == "" {
				other = releases[item.source+"/"+dep.release]
			} else if dep.release != "" && dep.release != row.release {
				continue
			}
			if other != "" {
				return nil, errors.New(item.file + " is marked incompatible with " + other + ". Choose a different release.")
			}
		}
		if item.manual() {
			continue
		}
		for _, dep := range item.deps {
			if len(links) >= 300 {
				break
			}
			key := item.source + "/" + dep.project
			target := files[key].file
			if target == "" {
				target = key // Fabric API aliases and exact hash matches may bypass lookup.
			}
			links = append(links, map[string]any{"parent": item.file, "target": target, "pin": dep.release, "kept": s.files[strings.ToLower(target)]})
		}
	}
	return links, nil
}

func savePlan(s sourceProfile, items []sourceItem, message string) (any, error) {
	links, err := dependencyReview(s, items)
	if err != nil {
		return nil, err
	}

	names, size, manual := map[string]bool{}, int64(0), false
	rows := []map[string]any{}
	for _, i := range items {
		name := strings.ToLower(i.file)
		if s.files[name] || names[name] {
			return nil, errors.New("A filename is already in use. Check the selected mods.")
		}
		names[name] = true
		size += i.size
		manual = manual || i.manual()
		rows = append(rows, map[string]any{"source": i.source, "project": i.project, "release": i.release, "slug": i.slug,
			"title": i.title, "number": i.number, "type": i.kind, "file": i.file, "size": i.size, "manual": i.manual(),
			"sha1": i.sha1, "sha512": i.sha512})
	}
	if len(s.files)+len(items) > maxSourceMods || s.total+size > maxSourceTotal {
		return nil, errors.New("Use up to 500 mods and 1.5 GB per profile.")
	}
	if size > maxSourceAdd {
		return nil, errors.New("Add up to 512 MB of mods at a time.")
	}
	var packs prismPackSelection
	var summary map[string]any
	if len(s.drop) > 0 && !manual {
		packs, summary, err = reviewPrismPacks(s.ID)
		if err != nil {
			return nil, err
		}
	}
	token := ""
	if manual {
		message = "The author or provider requires a separate download. Open the file page, save the JAR and choose it from Downloads. Check its dependencies separately."
	} else {
		token = rand.Text()
		sourcePlansMu.Lock()
		defer sourcePlansMu.Unlock()
		for len(sourcePlans) >= 32 {
			oldest := ""
			for id, plan := range sourcePlans {
				if oldest == "" || plan.expires.Before(sourcePlans[oldest].expires) {
					oldest = id
				}
			}
			delete(sourcePlans, oldest)
		}
		sourcePlans[token] = sourcePlan{packs: packs, instance: s.ID, revision: s.revision, expires: time.Now().Add(10 * time.Minute), items: items, drop: s.drop, reviewed: s.reviewed}
	}
	return map[string]any{"packs": summary, "plan": token, "message": message, "mods": rows, "dependencies": links, "profile": s.Name, "game": s.Minecraft}, nil
}

// Downloads folder

type downloadedJar struct {
	ID       string `json:"id"`
	File     string `json:"file"`
	Size     int64  `json:"size"`
	modified time.Time
}

func openDownloads() (*os.Root, error) {
	dir, err := sourceDownloads()
	if err != nil {
		return nil, errors.New("Could not find your Downloads folder.")
	}
	root, err := os.OpenRoot(dir)
	if err != nil {
		return nil, errors.New("Could not read your Downloads folder.")
	}
	return root, nil
}

func downloadedJars() ([]downloadedJar, error) {
	root, err := openDownloads()
	if err != nil {
		return nil, err
	}
	defer root.Close()
	entries, err := fs.ReadDir(root.FS(), ".")
	if err != nil {
		return nil, errors.New("Could not read your Downloads folder.")
	}
	files := []downloadedJar{}
	for _, entry := range entries {
		if !entry.Type().IsRegular() || !validSourceFile(entry.Name()) {
			continue
		}
		info, err := entry.Info()
		if err != nil || !info.Mode().IsRegular() || info.Size() <= 0 || info.Size() > maxPrismJar {
			continue
		}
		stamp := fmt.Sprintf("%q %d %d", entry.Name(), info.Size(), info.ModTime().UnixNano())
		files = append(files, downloadedJar{fmt.Sprintf("%x", sha256.Sum256([]byte(stamp)))[:32], entry.Name(), info.Size(), info.ModTime()})
	}
	slices.SortStableFunc(files, func(x, y downloadedJar) int { return y.modified.Compare(x.modified) })
	return files[:min(len(files), 100)], nil
}

func planLocal(ctx context.Context, instance, id string) (any, error) {
	s, err := inspectSources(ctx, instance)
	if err != nil {
		return nil, err
	}
	files, err := downloadedJars()
	if err != nil {
		return nil, err
	}
	n := slices.IndexFunc(files, func(f downloadedJar) bool { return f.ID == id })
	if n < 0 {
		return nil, errors.New("Choose an available mod from Downloads.")
	}
	root, err := openDownloads()
	if err != nil {
		return nil, err
	}
	defer root.Close()
	file, size, err := openPrism(root, files[n].File, maxPrismJar)
	if err != nil {
		return nil, errors.New("Could not read this file. Choose it again.")
	}
	defer file.Close()
	meta, err := readSourceJar(file, size, "fabric")
	if errors.Is(err, errSourceJar) {
		return nil, errors.New("This file is not a Fabric mod. Choose the Fabric download.")
	}
	if err != nil {
		return nil, err
	}
	if err = checkSourceVersion(meta.minecraft, s.Minecraft); err != nil {
		return nil, err
	}
	if s.ids[meta.id] {
		return nil, errors.New("This mod is already enabled in the profile.")
	}
	if err = s.checkChanges([]sourceMeta{meta}); err != nil {
		return nil, err
	}
	item := sourceItem{source: "local", title: modText(meta.id, 128), file: files[n].File, size: size, sha1: meta.sha1, sha512: meta.sha512}
	return savePlan(s, []sourceItem{item}, "Local file. Check the author, version and required dependencies yourself before playing.")
}

func (s sourceProfile) checkChanges(added []sourceMeta) error {
	var kept []sourceMeta
	for name, jar := range s.jars {
		if !s.drop[name] {
			kept = append(kept, jar.meta)
		}
	}
	return checkModSet(kept, added, s.Loader, s.Minecraft)
}

// Install

func (c sourceClient) fetch(ctx context.Context, i sourceItem) ([]byte, error) {
	if i.source == "local" {
		root, err := openDownloads()
		if err != nil {
			return nil, err
		}
		defer root.Close()
		data, err := readPrism(root, i.file, maxPrismJar)
		if err != nil {
			return nil, errors.New("The file in Downloads changed. Choose it again.")
		}
		return data, nil
	}
	link := sourceCDN(i.source, i.project, i.release, i.file, i.link)
	if link == "" || link != i.link {
		return nil, errSourceItem
	}
	out := bytes.NewBuffer(make([]byte, 0, i.size+bytes.MinRead))
	var err error
	if i.source == "modrinth" {
		err = modTransfer(ctx, "Modrinth", "GET", link, nil, i.size, out)
	} else {
		err = c.curse(ctx, link, i.size, out)
	}
	return out.Bytes(), err
}

func (c sourceClient) verifiedMod(ctx context.Context, home string, i sourceItem) ([]byte, sourceMeta, error) {
	if i.source != "local" {
		if i.manual() || sourceCDN(i.source, i.project, i.release, i.file, i.link) != i.link ||
			i.size <= 0 || i.size > maxPrismJar || !sourceSHA1.MatchString(i.sha1) ||
			(i.source == "modrinth" && !modrinthHash.MatchString(i.sha512)) {
			return nil, sourceMeta{}, errSourceItem
		}
		if i.source == "curseforge" && c.key == "" {
			return nil, sourceMeta{}, errCurseBrowser
		}
		if data, meta := cachedMod(ctx, home, i); data != nil {
			return data, meta, nil
		}
	}
	data, err := c.fetch(ctx, i)
	if err != nil {
		return nil, sourceMeta{}, fmt.Errorf("%s: %w", i.file, err)
	}
	if int64(len(data)) != i.size {
		return nil, sourceMeta{}, errors.New(i.file + " was incomplete. No profile was created.")
	}
	meta, err := readSourceJar(bytes.NewReader(data), i.size, i.loader)
	if !i.matches(meta) {
		return nil, sourceMeta{}, errors.New(i.file + " did not match its checksum. No profile was created.")
	}
	if err != nil {
		name := "Fabric"
		if i.loader != "" {
			name = modLoaders[i.loader].name
		}
		return nil, sourceMeta{}, errors.New(i.file + " is not a readable " + name + " mod. No profile was created.")
	}
	if i.source != "local" {
		rememberMod(ctx, home, i, data)
	}
	return data, meta, nil
}

// packwizRecord keeps the source details Prism needs. JSON strings are valid TOML strings.
func packwizRecord(i sourceItem, meta sourceMeta) []byte {
	quote := func(s string) string {
		raw, _ := json.Marshal(s)
		return string(raw)
	}
	number := i.number
	if number == "" {
		number = i.release
	}
	lines := []string{"name = " + quote(modText(i.title, 150)), "filename = " + quote(i.file), "side = " + quote(i.side),
		"x-prismlauncher-version-number = " + quote(modText(number, 80)), "x-prismlauncher-lock-update = false", "[download]"}
	if i.source == "modrinth" {
		lines = append(lines, `hash-format = "sha512"`, "hash = "+quote(meta.sha512), `mode = "url"`, "url = "+quote(i.link),
			"[update.modrinth]", "mod-id = "+quote(i.project), "version = "+quote(i.release))
	} else {
		lines = append(lines, `hash-format = "sha1"`, "hash = "+quote(meta.sha1), `mode = "metadata:curseforge"`, `url = ""`,
			"[update.curseforge]", "project-id = "+i.project, "file-id = "+i.release, "slug = "+quote(i.slug))
	}
	return []byte(strings.Join(lines, "\n") + "\n")
}

// add verifies every file before Prism's folder is touched, then makes a new
// profile. The reviewed profile stays unchanged.
func (c sourceClient) add(ctx context.Context, plan sourcePlan, name, home string) (any, error) {
	update := len(plan.drop) > 0
	s, err := inspectModSources(ctx, plan.instance, update)
	if err != nil {
		return nil, err
	}
	if s.revision != plan.revision {
		return nil, errSourceChanged
	}
	if update {
		s = s.without(plan.drop)
	}
	extras, seen := map[string][]byte{}, map[string]bool{}
	var added []sourceMeta
	for _, i := range plan.items {
		data, meta, err := c.verifiedMod(ctx, home, i)
		if err != nil {
			return nil, err
		}
		if err = checkSourceVersion(meta.minecraft, s.Minecraft); err != nil {
			return nil, err
		}
		if (i.side == "client" && meta.environment == "server") || (i.side == "server" && meta.environment == "client") {
			return nil, errors.New("The mod conflicts with its published client or server settings. Choose a different release.")
		}
		if i.replaces != "" && !meta.succeeds(s.jars[i.replaces].meta) {
			return nil, errors.New(i.file + " is a different mod from " + s.jars[i.replaces].file + ". Update it in Prism.")
		}
		all, some := s.supplies(meta)
		if all && i.reuse {
			continue // The installed library already provides this mod.
		}
		if some || slices.ContainsFunc(meta.mods(), func(m sourceID) bool { return seen[m.id] }) {
			return nil, errors.New("This selection duplicates an installed mod. Turn off the older copy first.")
		}
		for _, mod := range meta.mods() {
			seen[mod.id] = true
		}
		added = append(added, meta)
		extras[i.file] = data
		if i.source != "local" {
			extras[".index/harbor-"+meta.sha512[:32]+".pw.toml"] = packwizRecord(i, meta)
		}
	}
	if err := s.checkChanges(added); err != nil {
		return nil, err
	}
	// Downloads can take minutes. Check that the reviewed profile is still the same.
	if s, err = inspectModSources(ctx, plan.instance, update); err != nil {
		return nil, err
	}
	if s.revision != plan.revision {
		return nil, errSourceChanged
	}
	var id string
	skipped := 0
	if update {
		id, skipped, err = sourcesReplace(ctx, plan.instance, name, plan.reviewed, extras, plan.drop, plan.packs, plan.copyMemory)
	} else {
		id, err = sourcesCopy(plan.instance, name, extras)
	}
	if err != nil {
		return nil, err
	}
	return map[string]any{"instance": id, "added": len(added), "skipped": skipped, "copiedPacks": len(plan.packs["resources"]) + len(plan.packs["shaders"])}, nil
}
