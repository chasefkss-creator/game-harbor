package customsync

import (
	"bytes"
	"context"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"
)

const (
	resolveAPI      = "https://api.modrinth.com/v2/"
	resolveBatch    = 100
	resolveMaxFiles = 500
	resolveMaxBody  = 32 << 20
	resolveTimeout  = 45 * time.Second
)

var (
	resolveID   = regexp.MustCompile(`^[a-zA-Z0-9]{8}$`)
	resolveGame = regexp.MustCompile(`^[0-9a-zA-Z][0-9a-zA-Z._+-]{0,63}$`)
)

type dependency struct {
	Kind    string `json:"dependency_type"`
	Project string `json:"project_id"`
	Version string `json:"version_id"`
}

// Match includes dependencies declared by the publisher, never a remote download instruction.
type Match struct {
	dependencies []dependency
	URL          string
	File         File
	ProjectID    string
	VersionID    string
	Filename     string // Modrinth's name for the file, which can differ from File.Name.
	Side         string // Client side: required, optional, unsupported (server-only) or unknown.
}

type resolveVersion struct {
	Dependencies []dependency `json:"dependencies"`
	ID           string       `json:"id"`
	ProjectID    string       `json:"project_id"`
	Status       string       `json:"status"`
	Games        []string     `json:"game_versions"`
	Loaders      []string     `json:"loaders"`
	Files        []struct {
		URL      string            `json:"url"`
		Filename string            `json:"filename"`
		Size     int64             `json:"size"`
		Hashes   map[string]string `json:"hashes"`
	} `json:"files"`
}

type resolveProject struct {
	ID         string `json:"id"`
	Type       string `json:"project_type"`
	Status     string `json:"status"`
	ClientSide string `json:"client_side"`
}

// Resolve identifies every file on Modrinth by SHA-512, returning matches in
// input order. If any file cannot be verified, it returns an error and no matches.
func Resolve(ctx context.Context, client *http.Client, game, loader string, files []File) ([]Match, error) {
	if !resolveGame.MatchString(game) {
		return nil, fmt.Errorf("unsupported Minecraft version %q", game)
	}
	if !slices.Contains([]string{"fabric", "quilt", "forge", "neoforge"}, loader) {
		return nil, fmt.Errorf("unsupported mod loader %q", loader)
	}
	if len(files) > resolveMaxFiles {
		return nil, fmt.Errorf("too many files to resolve: %d (limit %d)", len(files), resolveMaxFiles)
	}

	hashes := make([]string, len(files))
	seen := make(map[string]string, len(files))
	for i, f := range files {
		hash := strings.ToLower(f.SHA512)
		if raw, err := hex.DecodeString(hash); err != nil || len(raw) != 64 {
			return nil, fmt.Errorf("%q has an invalid SHA-512 digest", f.Name)
		}
		if f.Name == "" || f.Size <= 0 {
			return nil, fmt.Errorf("%q has an incomplete file record", f.Name)
		}
		if other, dup := seen[hash]; dup {
			return nil, fmt.Errorf("%q and %q are the same file", other, f.Name)
		}
		seen[hash] = f.Name
		hashes[i] = hash
	}

	// Work on a copy so the caller's client keeps its own redirect policy.
	safe := http.Client{}
	if client != nil {
		safe = *client
	}
	safe.Jar = nil
	safe.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }

	matches := make([]Match, 0, len(files))
	names := make(map[string]string, len(files))
	var projects []string
	for start := 0; start < len(files); start += resolveBatch {
		end := min(start+resolveBatch, len(files))
		found, err := resolveVersions(ctx, &safe, hashes[start:end])
		if err != nil {
			return nil, err
		}
		for i := start; i < end; i++ {
			version, ok := found[hashes[i]]
			if !ok {
				return nil, fmt.Errorf("%q was not found on Modrinth", files[i].Name)
			}
			match, err := version.match(files[i], hashes[i], game, loader)
			if err != nil {
				return nil, err
			}
			key := strings.ToLower(match.Filename)
			if other, dup := names[key]; dup {
				return nil, fmt.Errorf("%q and %q share the Modrinth filename %q", other, files[i].Name, match.Filename)
			}
			names[key] = files[i].Name
			matches = append(matches, match)
			projects = append(projects, match.ProjectID)
		}
	}

	slices.Sort(projects)
	projects = slices.Compact(projects)
	sides := make(map[string]string, len(projects))
	for batch := range slices.Chunk(projects, resolveBatch) {
		if err := resolveSides(ctx, &safe, batch, sides); err != nil {
			return nil, err
		}
	}
	for i := range matches {
		matches[i].Side = sides[matches[i].ProjectID]
	}
	return matches, nil
}

func (v resolveVersion) match(f File, hash, game, loader string) (Match, error) {
	if !resolveID.MatchString(v.ID) || !resolveID.MatchString(v.ProjectID) || !resolvePublic(v.Status, "listed") {
		return Match{}, fmt.Errorf("%q has no usable Modrinth release", f.Name)
	}
	if !slices.Contains(v.Games, game) || !slices.Contains(v.Loaders, loader) {
		return Match{}, fmt.Errorf("%q is not published for Minecraft %s on %s", f.Name, game, loader)
	}
	index := -1
	for i, remote := range v.Files {
		if strings.ToLower(remote.Hashes["sha512"]) != hash {
			continue
		}
		if index >= 0 {
			return Match{}, fmt.Errorf("%q matches more than one file in its Modrinth release", f.Name)
		}
		index = i
	}
	if index < 0 {
		return Match{}, fmt.Errorf("Modrinth's release for %q does not contain that file", f.Name)
	}
	remote := v.Files[index]
	if f.SHA1 != "" && !strings.EqualFold(remote.Hashes["sha1"], f.SHA1) {
		return Match{}, fmt.Errorf("%q does not match the published checksums", f.Name)
	}
	if remote.Size != f.Size {
		return Match{}, fmt.Errorf("%q is %d bytes, but Modrinth lists %d", f.Name, f.Size, remote.Size)
	}
	if !resolveFilename(remote.Filename) {
		return Match{}, fmt.Errorf("%q has an unsafe Modrinth filename %q", f.Name, remote.Filename)
	}
	return Match{dependencies: v.Dependencies, URL: remote.URL, File: f, ProjectID: v.ProjectID, VersionID: v.ID, Filename: remote.Filename}, nil
}

func resolveVersions(ctx context.Context, client *http.Client, hashes []string) (map[string]resolveVersion, error) {
	body, err := json.Marshal(map[string]any{"hashes": hashes, "algorithm": "sha512"})
	if err != nil {
		return nil, err
	}
	var found map[string]resolveVersion
	if err := resolveJSON(ctx, client, http.MethodPost, resolveAPI+"version_files", body, &found); err != nil {
		return nil, err
	}
	for hash := range found {
		if !slices.Contains(hashes, hash) {
			return nil, errors.New("Modrinth returned a file that was not requested")
		}
	}
	return found, nil
}

func resolveSides(ctx context.Context, client *http.Client, ids []string, sides map[string]string) error {
	query, err := json.Marshal(ids)
	if err != nil {
		return err
	}
	var projects []resolveProject
	link := resolveAPI + "projects?" + url.Values{"ids": {string(query)}}.Encode()
	if err := resolveJSON(ctx, client, http.MethodGet, link, nil, &projects); err != nil {
		return err
	}
	for _, p := range projects {
		if !slices.Contains(ids, p.ID) {
			return errors.New("Modrinth returned a project that was not requested")
		}
		if _, dup := sides[p.ID]; dup {
			return fmt.Errorf("Modrinth returned project %s more than once", p.ID)
		}
		if p.Type != "mod" || !resolvePublic(p.Status, "approved") {
			return fmt.Errorf("Modrinth project %s is not an available mod", p.ID)
		}
		if !slices.Contains([]string{"required", "optional", "unsupported", "unknown"}, p.ClientSide) {
			return fmt.Errorf("Modrinth project %s has invalid client support %q", p.ID, p.ClientSide)
		}
		sides[p.ID] = p.ClientSide
	}
	for _, id := range ids {
		if _, ok := sides[id]; !ok {
			return fmt.Errorf("Modrinth did not return project %s", id)
		}
	}
	return nil
}

func resolveJSON(ctx context.Context, client *http.Client, method, link string, body []byte, out any) error {
	ctx, cancel := context.WithTimeout(ctx, resolveTimeout)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, method, link, bytes.NewReader(body))
	if err != nil {
		return err
	}
	req.Header.Set("Accept", "application/json")
	req.Header.Set("User-Agent", "chasefkss-creator/game-harbor/preview-28")
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	resp, err := client.Do(req)
	if err != nil {
		return fmt.Errorf("contact Modrinth: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("Modrinth returned HTTP %d", resp.StatusCode)
	}
	raw, err := io.ReadAll(io.LimitReader(resp.Body, resolveMaxBody+1))
	if err != nil {
		return fmt.Errorf("read Modrinth response: %w", err)
	}
	if len(raw) > resolveMaxBody {
		return errors.New("Modrinth response is too large")
	}
	if err := json.Unmarshal(raw, out); err != nil {
		return fmt.Errorf("decode Modrinth response: %w", err)
	}
	return nil
}

// Archived entries are hidden from search but still downloadable.
func resolvePublic(status, normal string) bool {
	return status == normal || status == "archived"
}

// resolveFilename accepts only a plain .jar name that Windows can store as is.
func resolveFilename(name string) bool {
	if len(name) > 200 || !utf8.ValidString(name) || !strings.HasSuffix(strings.ToLower(name), ".jar") ||
		name[0] == '.' || name[0] == ' ' || strings.ContainsAny(name, `<>:"/\|?*`) ||
		strings.ContainsFunc(name, func(r rune) bool { return !unicode.IsPrint(r) }) {
		return false
	}
	stem, _, _ := strings.Cut(strings.ToUpper(name), ".")
	stem = strings.TrimRight(stem, " ")
	if slices.Contains([]string{"CON", "PRN", "AUX", "NUL", "CONIN$", "CONOUT$"}, stem) {
		return false
	}
	for _, prefix := range []string{"COM", "LPT"} {
		if rest, ok := strings.CutPrefix(stem, prefix); ok && utf8.RuneCountInString(rest) == 1 && strings.ContainsAny(rest, "0123456789¹²³") {
			return false
		}
	}
	return true
}
