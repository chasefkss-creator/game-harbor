package main

import (
	"bytes"
	"context"
	"crypto/sha1"
	"crypto/sha512"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"os"
	"sort"
	"strconv"
	"strings"
	"time"
)

// This is a read-only inventory. Matches never confer permission to download,
// install or export anything. Only opaque file IDs cross the UI boundary.
type installedMatch struct {
	ID      string `json:"id"`
	State   string `json:"state"`
	Source  string `json:"source,omitempty"`
	Project string `json:"project,omitempty"`
	Release string `json:"release,omitempty"`
	Number  string `json:"number,omitempty"`
	Via     string `json:"via,omitempty"`

	Archived    bool                  `json:"archived,omitempty"`
	Descriptors []installedDescriptor `json:"descriptors,omitempty"`

	Fabric *fabricRequirements `json:"fabric,omitempty"`

	sha1, sha512 string
	size         int64
	fingerprint  uint32
}

func (m *installedMatch) match(source, project, release, number, via string) {
	m.State, m.Source, m.Project, m.Release = "matched", source, project, release
	m.Number, m.Via = modText(number, 100), via
}

// CurseForge uses whitespace-filtered MurmurHash2 with seed 1. Count the
// filtered length on the SHA pass to avoid retaining a whole JAR in memory.
type curseLength uint32

func curseWhitespace(b byte) bool { return b == 9 || b == 10 || b == 13 || b == 32 }

func (n *curseLength) Write(p []byte) (int, error) {
	for _, b := range p {
		if !curseWhitespace(b) {
			*n++
		}
	}
	return len(p), nil
}

func curseFingerprint(r io.Reader, normalized curseLength) (uint32, error) {
	const factor = 0x5bd1e995
	hash := uint32(normalized) ^ 1
	var word, shift uint32
	buf := make([]byte, 64<<10)
	for {
		n, err := r.Read(buf)
		for _, b := range buf[:n] {
			if curseWhitespace(b) {
				continue
			}
			word |= uint32(b) << shift
			shift += 8
			if shift == 32 {
				word *= factor
				hash = hash*factor ^ (word^word>>24)*factor
				word, shift = 0, 0
			}
		}
		if err == io.EOF {
			break
		}
		if err != nil {
			return 0, err
		}
	}
	if shift > 0 {
		hash = (hash ^ word) * factor
	}
	hash = (hash ^ hash>>13) * factor
	return hash ^ hash>>15, nil
}

func readInstalled(ctx context.Context, mods *os.Root, row prismToolMod, records map[string]map[string]any, source string) (*installedMatch, error) {
	return readInstalledFile(ctx, mods, row, records, source, false)
}

func readInstalledFile(ctx context.Context, mods *os.Root, row prismToolMod, records map[string]map[string]any, source string, describe bool) (*installedMatch, error) {
	f, size, token, err := openPrismToken(mods, row.actual, maxPrismJar)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	if size != row.Size || token != row.ID {
		return nil, errPrismChanged
	}
	if source == "isolation" {
		m := &installedMatch{ID: row.ID, State: "unknown"}
		installedDescriptors(f, size, m)
		if after, err := prismToken(f, row.actual); err != nil || after != token {
			return nil, errPrismChanged
		}
		return m, nil
	}
	h1, h512 := sha1.New(), sha512.New()
	var normalized curseLength
	writers := []io.Writer{h1, h512}
	if source == "curseforge" {
		writers = append(writers, &normalized)
	}
	reader := prismReader{ctx, f}
	n, err := io.Copy(io.MultiWriter(writers...), io.LimitReader(reader, size+1))
	if err != nil || n != size {
		return nil, errPrismChanged
	}
	m := &installedMatch{ID: row.ID, State: "unknown", size: size, sha1: hex.EncodeToString(h1.Sum(nil)), sha512: hex.EncodeToString(h512.Sum(nil))}
	if r, ok := records[row.File]; ok {
		origin, valid := exportOrigin(r, m.sha1, m.sha512)
		number, _ := r["x-prismlauncher-version-number"].(string)
		switch {
		case r == nil:
			m.State = "ambiguous"
		case !valid:
			m.State = "stale"
		case origin.URL != "":
			m.match("modrinth", r["update.modrinth.mod-id"].(string), r["update.modrinth.version"].(string), number, "prism")
		default:
			m.match("curseforge", strconv.FormatInt(origin.Project, 10), strconv.FormatInt(origin.File, 10), number, "prism")
		}
	}
	if describe && m.State != "matched" {
		m.Descriptors = installedDescriptors(f, size, nil)
	}
	if m.State != "matched" && source == "curseforge" {
		if _, err := f.Seek(0, io.SeekStart); err != nil {
			return nil, err
		}
		m.fingerprint, err = curseFingerprint(io.LimitReader(reader, size), normalized)
		if err != nil {
			return nil, err
		}
	}
	if after, err := prismToken(f, row.actual); err != nil || after != token {
		return nil, errPrismChanged
	}
	return m, nil
}

func (c sourceClient) identify(ctx context.Context, q prismRequest) (any, error) {
	bad := errors.New("Choose the files and approve any online lookup.")
	if len(q.IDs) == 0 || len(q.IDs) > 50 || q.Confirm != (q.Source == "modrinth" || q.Source == "curseforge") ||
		(q.Source != "local" && q.Source != "isolation" && q.Source != "modrinth" && q.Source != "curseforge") {
		return nil, bad
	}
	if q.Source == "curseforge" && !validCurseKey(c.key) {
		return nil, errors.New("Set up your approved CurseForge key before checking files.")
	}
	_, root, instance, err := openPrismInstance(q.Instance)
	if err != nil {
		return nil, err
	}
	defer root.Close()
	defer instance.Close()
	current := func() (prismState, error) {
		s, err := readPrismState(instance, q.Instance)
		if err == nil && s.revision != q.Revision {
			err = errPrismChanged
		}
		return s, err
	}
	s, err := current()
	if err != nil {
		return nil, err
	}
	mods, _, err := openPrismMods(instance)
	if err != nil {
		return nil, err
	}
	if mods == nil {
		return nil, errPrismChanged
	}
	defer mods.Close()
	// Missing or oversized indexes confer no identities. The regular JARs
	// can still be checked against published checksums with explicit consent.
	records, _ := exportRecords(mods)
	want := map[string]bool{}
	for _, id := range q.IDs {
		want[id] = true
	}
	// Compute the budget for the whole profile in stable order, even when
	// the page asks for successive batches or filters out earlier matches.
	sort.Slice(s.mods, func(i, j int) bool { return s.mods[i].actual < s.mods[j].actual })
	remaining := int64(maxPrismTotal)
	var results, pending []*installedMatch
	for _, row := range s.mods {
		allowed := row.Size > 0 && row.Size <= remaining
		if allowed {
			remaining -= row.Size
		}
		if !want[row.ID] {
			continue
		}
		if !allowed {
			results = append(results, &installedMatch{ID: row.ID, State: "skipped"})
			continue
		}
		m, err := readInstalledFile(ctx, mods, row, records, q.Source, q.Source == "local")
		if err != nil {
			return nil, err
		}
		results = append(results, m)
		if q.Confirm && m.State != "matched" {
			pending = append(pending, m)
		}
	}
	if len(results) != len(q.IDs) {
		return nil, errPrismChanged
	}
	if len(pending) > 0 {
		if _, err = current(); err != nil {
			return nil, err
		}
		if err = c.lookupInstalled(ctx, q.Source, pending); err != nil {
			return nil, errors.New("The provider check was incomplete. Try again later.")
		}
	}
	if _, err = current(); err != nil {
		return nil, err
	}
	return map[string]any{"matches": results, "curseforge": validCurseKey(c.key)}, nil
}

// modPost sends a small JSON query. Callers pass a fixed provider address.
func modPost(ctx context.Context, link, key string, payload []byte) ([]byte, error) {
	bad := errors.New("Invalid provider response.")
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, link, bytes.NewReader(payload))
	if err != nil {
		return nil, bad
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("User-Agent", "chasefkss-creator/game-harbor/0.1.0-preview.9 (github.com/chasefkss-creator/game-harbor)")
	if key != "" {
		req.Header.Set("x-api-key", key)
	}
	resp, err := modHTTP.Do(req)
	if err != nil {
		return nil, bad
	}
	defer resp.Body.Close()
	const limit = 12 << 20
	if resp.StatusCode != http.StatusOK || resp.ContentLength > limit {
		return nil, bad
	}
	raw, err := io.ReadAll(io.LimitReader(resp.Body, limit+1))
	if err != nil || len(raw) > limit {
		return nil, bad
	}
	return raw, nil
}

// No caller-selected hosts, file paths, URLs or filenames. The shared mod
// client blocks redirects and each lookup has its own tighter time limit.
func (c sourceClient) lookupInstalled(ctx context.Context, source string, files []*installedMatch) error {
	bad := errors.New("Invalid provider response.")
	ctx, cancel := context.WithTimeout(ctx, 12*time.Second)
	defer cancel()
	var payload []byte
	var link string
	hashes := map[string]bool{}
	switch source {
	case "modrinth":
		link = "https://api.modrinth.com/v2/version_files"
		var ids []string
		for _, m := range files {
			if !hashes[m.sha512] {
				ids = append(ids, m.sha512)
			}
			hashes[m.sha512] = true
		}
		payload, _ = json.Marshal(map[string]any{"algorithm": "sha512", "hashes": ids})
	case "curseforge":
		if !validCurseKey(c.key) {
			return bad
		}
		link = "https://api.curseforge.com/v1/fingerprints/432"
		seen := map[uint32]bool{}
		var ids []uint32
		for _, m := range files {
			if !seen[m.fingerprint] {
				ids = append(ids, m.fingerprint)
			}
			seen[m.fingerprint] = true
		}
		payload, _ = json.Marshal(map[string]any{"fingerprints": ids})
	default:
		return bad
	}
	key := ""
	if source == "curseforge" {
		key = c.key
	}
	raw, err := modPost(ctx, link, key, payload)
	if err != nil {
		return bad
	}
	if source == "modrinth" {
		var page map[string]modrinthRelease
		if json.Unmarshal(raw, &page) != nil || page == nil {
			return bad
		}
		for hash, r := range page {
			if !hashes[hash] || !modrinthID.MatchString(r.ID) || !modrinthID.MatchString(r.ProjectID) || r.Files == nil {
				return bad
			}
		}
		for _, m := range files {
			r, ok := page[m.sha512]
			if !ok || (r.Status != "listed" && r.Status != "archived") {
				continue
			}
			// Match the individual JAR, which need not be the primary file.
			hits := 0
			for _, f := range r.Files {
				if f.Size == m.size && strings.HasSuffix(strings.ToLower(f.Filename), ".jar") &&
					strings.ToLower(f.Hashes["sha512"]) == m.sha512 {
					if sum, ok := f.Hashes["sha1"]; !ok || strings.ToLower(sum) == m.sha1 {
						hits++
					}
				}
			}
			if hits == 1 {
				m.match(source, r.ProjectID, r.ID, r.Number, "online")
				m.Archived = r.Status == "archived"
			} else if hits > 1 {
				m.State = "ambiguous"
			}
		}
		return nil
	}
	var page struct {
		Data struct {
			ExactMatches []struct {
				ID   int64
				File struct {
					curseFile
					FileFingerprint *uint32
				}
			}
		}
	}
	if bytes.Contains(raw, []byte(c.key)) || json.Unmarshal(raw, &page) != nil || page.Data.ExactMatches == nil {
		return bad
	}
	for _, m := range files {
		var hits []curseFile
		for _, row := range page.Data.ExactMatches {
			f := row.File
			if f.FileFingerprint == nil || *f.FileFingerprint != m.fingerprint || row.ID != f.ModID || f.GameID != 432 ||
				f.ModID <= 0 || f.ModID >= 1<<31 || f.ID <= 0 || f.ID >= 1<<31 || f.FileLength != m.size ||
				!f.IsAvailable || f.IsServerPack || f.IsEarlyAccessContent || (f.FileStatus != 4 && f.FileStatus != 10) ||
				!strings.HasSuffix(strings.ToLower(f.FileName), ".jar") {
				continue
			}
			// Fingerprints are search keys only. Require a single published SHA-1.
			var sums []string
			for _, h := range f.Hashes {
				if h.Algo == 1 {
					sums = append(sums, strings.ToLower(h.Value))
				}
			}
			if len(sums) == 1 && sums[0] == m.sha1 {
				if strings.Contains(f.DisplayName, c.key) {
					return bad
				}
				hits = append(hits, f.curseFile)
			}
		}
		if len(hits) == 1 {
			f := hits[0]
			m.match(source, strconv.FormatInt(f.ModID, 10), strconv.FormatInt(f.ID, 10), f.DisplayName, "online")
		} else if len(hits) > 1 {
			m.State = "ambiguous"
		}
	}
	return nil
}
