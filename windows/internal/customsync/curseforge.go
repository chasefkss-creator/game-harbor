package customsync

import (
	"bytes"
	"context"
	"crypto/sha512"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"regexp"
	"slices"
	"strings"
)

const (
	curseAPI     = "https://api.curseforge.com/v1/"
	curseBatch   = 50
	curseMaxBody = 12 << 20
)

var (
	curseSlug   = regexp.MustCompile(`^[a-zA-Z0-9_-]{1,150}$`)
	errCurse    = errors.New("The CurseForge check was incomplete. Try again later.")
	errCurseKey = errors.New("CurseForge did not accept the API key. Check that it is approved and complete.")
)

// ValidCurseKey checks only that a key is safe to send as a header.
func ValidCurseKey(key string) bool {
	return len(key) >= 16 && len(key) <= 512 && !strings.ContainsFunc(key, func(r rune) bool { return r < 33 || r > 126 })
}

type curseRelease struct {
	ID, ModID, GameID, FileLength, FileStatus       int64
	FileFingerprint                                 *uint32
	FileName                                        string
	IsAvailable, IsServerPack, IsEarlyAccessContent bool
	GameVersions                                    []string
	Hashes                                          []struct {
		Algo  int
		Value string
	}
}

type curseProject struct {
	ID, GameID, ClassID, Status       int64
	Slug                              string
	IsAvailable, AllowModDistribution bool
}

// curseIdentify updates outcomes for one batch, or changes nothing on error.
// Even an exact match stays manual: CurseForge files cannot be exported yet.
func curseIdentify(ctx context.Context, client *http.Client, key, game, loader string, outcomes []Outcome, batch []int, prints map[int]uint32) error {
	var wanted []uint32
	for _, i := range batch {
		wanted = append(wanted, prints[i])
	}
	slices.Sort(wanted)
	var page struct {
		Data struct {
			ExactMatches []struct {
				ID   int64
				File curseRelease
			}
		}
	}
	if err := cursePost(ctx, client, key, "fingerprints/432", map[string]any{"fingerprints": slices.Compact(wanted)}, &page); err != nil {
		return err
	}
	if page.Data.ExactMatches == nil {
		return errCurse
	}

	hits := map[int][]curseRelease{}
	var ids []int64
	for _, i := range batch {
		local := outcomes[i].File
		for _, row := range page.Data.ExactMatches {
			f := row.File
			if f.FileFingerprint == nil || *f.FileFingerprint != prints[i] || row.ID != f.ModID || !f.usable(local) {
				continue
			}
			if strings.Contains(f.FileName, key) {
				return errCurse
			}
			hits[i] = append(hits[i], f)
			ids = append(ids, f.ModID)
		}
	}
	projects := map[int64]curseProject{}
	if len(ids) > 0 {
		slices.Sort(ids)
		ids = slices.Compact(ids)
		var reply struct{ Data []curseProject }
		if err := cursePost(ctx, client, key, "mods", map[string]any{"modIds": ids}, &reply); err != nil {
			return err
		}
		if reply.Data == nil {
			return errCurse
		}
		for _, p := range reply.Data {
			if _, dup := projects[p.ID]; dup || !slices.Contains(ids, p.ID) || strings.Contains(p.Slug, key) {
				return errCurse
			}
			projects[p.ID] = p
		}
	}

	for _, i := range batch {
		o := &outcomes[i]
		switch len(hits[i]) {
		case 0:
			o.Reason = "Not found on Modrinth or CurseForge. Ask the host where it came from."
			continue
		case 1:
		default:
			o.Reason = "Matches more than one CurseForge release. Check the source with the host."
			continue
		}
		f := hits[i][0]
		p, ok := projects[f.ModID]
		if !ok || p.GameID != 432 || p.ClassID != 6 || p.Status != 4 || !p.IsAvailable || !curseSlug.MatchString(p.Slug) {
			o.Reason = "Its CurseForge project is not an available mod."
			continue
		}
		o.Source, o.ProjectID, o.ReleaseID, o.Filename = "curseforge", fmt.Sprint(f.ModID), fmt.Sprint(f.ID), f.FileName
		o.Page = fmt.Sprintf("https://www.curseforge.com/minecraft/mc-mods/%s/files/%d", p.Slug, f.ID)
		if !slices.Contains(f.GameVersions, game) || !f.supports(loader) {
			o.conflict(fmt.Sprintf("Its CurseForge release is not listed for Minecraft %s on %s.", game, loader))
			continue
		}
		o.State = StateManual
		if p.AllowModDistribution {
			o.Reason = "Exact CurseForge release. Each player must download it from the project page for now."
		} else {
			o.Reason = "Exact CurseForge release. Its author requires downloading from the project page."
		}
	}
	return nil
}

// Fingerprints are search keys only. Require one published SHA-1 as well.
func (f curseRelease) usable(local File) bool {
	var sums []string
	for _, h := range f.Hashes {
		if h.Algo == 1 {
			sums = append(sums, h.Value)
		}
	}
	return len(sums) == 1 && local.SHA1 != "" && strings.EqualFold(sums[0], local.SHA1) &&
		f.GameID == 432 && f.ID > 0 && f.ID < 1<<31 && f.ModID > 0 && f.ModID < 1<<31 && f.FileLength == local.Size &&
		f.IsAvailable && !f.IsServerPack && !f.IsEarlyAccessContent && (f.FileStatus == 4 || f.FileStatus == 10) &&
		resolveFilename(f.FileName)
}

func (f curseRelease) supports(loader string) bool {
	return slices.ContainsFunc(f.GameVersions, func(v string) bool { return strings.EqualFold(v, loader) })
}

// The key goes only to the fixed HTTPS API. The caller's client must block
// redirects. Errors never include the request, headers or provider's response.
func cursePost(ctx context.Context, client *http.Client, key, route string, body, out any) error {
	ctx, cancel := context.WithTimeout(ctx, resolveTimeout)
	defer cancel()
	payload, err := json.Marshal(body)
	if err != nil {
		return errCurse
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, curseAPI+route, bytes.NewReader(payload))
	if err != nil {
		return errCurse
	}
	req.Header.Set("Accept", "application/json")
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("User-Agent", "modpack-sync/1")
	req.Header.Set("x-api-key", key)
	resp, err := client.Do(req)
	if err != nil {
		return errCurse
	}
	defer resp.Body.Close()
	if resp.StatusCode == http.StatusUnauthorized || resp.StatusCode == http.StatusForbidden {
		return errCurseKey
	}
	if resp.StatusCode != http.StatusOK {
		return errCurse
	}
	raw, err := io.ReadAll(io.LimitReader(resp.Body, curseMaxBody+1))
	if err != nil || len(raw) > curseMaxBody || bytes.Contains(raw, []byte(key)) || json.Unmarshal(raw, out) != nil {
		return errCurse
	}
	return nil
}

// curseFingerprints rereads only the Modrinth misses. Scan returns files in
// listing order, so staged display names never act as paths. SHA-512 confirms
// that each fingerprint describes the scanned bytes.
func curseFingerprints(ctx context.Context, stamp *Snapshot, files []File, misses []int) (map[int]uint32, error) {
	root, err := os.OpenRoot(stamp.dir)
	if err != nil {
		return nil, scanChanged
	}
	defer root.Close()
	if st, err := root.Stat("."); err != nil || !scanSame(stamp.info, st) {
		return nil, scanChanged
	}
	prints := make(map[int]uint32, len(misses))
	for _, i := range misses {
		name := stamp.list.names[i]
		value, err := curseFingerprintFile(ctx, root, name, stamp.list.entries[name], files[i])
		if err != nil {
			return nil, err
		}
		prints[i] = value
	}
	return prints, nil
}

func curseFingerprintFile(ctx context.Context, root *os.Root, name string, st os.FileInfo, want File) (uint32, error) {
	f, err := root.OpenFile(name, os.O_RDONLY|scanOpenFlags, 0)
	if err != nil {
		return 0, scanChanged
	}
	defer f.Close()
	if opened, err := f.Stat(); err != nil || !scanSame(st, opened) {
		return 0, scanChanged
	}
	// The initial state depends on the filtered length, so read twice.
	var length uint32
	err = curseRead(ctx, io.LimitReader(f, want.Size+1), func(p []byte) {
		for _, b := range p {
			if !curseSpace(b) {
				length++
			}
		}
	})
	if err != nil {
		return 0, err
	}
	if _, err := f.Seek(0, io.SeekStart); err != nil {
		return 0, scanChanged
	}
	h, m := sha512.New(), newCurseHash(length)
	err = curseRead(ctx, io.LimitReader(f, want.Size+1), func(p []byte) {
		h.Write(p)
		m.write(p)
	})
	if err != nil {
		return 0, err
	}
	if after, err := f.Stat(); err != nil || !scanSame(st, after) || hex.EncodeToString(h.Sum(nil)) != want.SHA512 {
		return 0, scanChanged
	}
	return m.sum(), nil
}

func curseRead(ctx context.Context, r io.Reader, use func([]byte)) error {
	buf := make([]byte, 128<<10)
	for {
		if err := ctx.Err(); err != nil {
			return err
		}
		n, err := r.Read(buf)
		use(buf[:n])
		if err == io.EOF {
			return nil
		}
		if err != nil {
			return scanChanged
		}
	}
}

// CurseForge uses whitespace-filtered MurmurHash2 with seed 1. Keep this in
// step with the installed mod checks in cmd/harbor.
const curseFactor = 0x5bd1e995

type curseHash struct{ hash, word, shift uint32 }

func curseSpace(b byte) bool { return b == 9 || b == 10 || b == 13 || b == 32 }

func newCurseHash(length uint32) *curseHash { return &curseHash{hash: length ^ 1} }

func (m *curseHash) write(p []byte) {
	for _, b := range p {
		if curseSpace(b) {
			continue
		}
		m.word |= uint32(b) << m.shift
		m.shift += 8
		if m.shift == 32 {
			m.word *= curseFactor
			m.hash = m.hash*curseFactor ^ (m.word^m.word>>24)*curseFactor
			m.word, m.shift = 0, 0
		}
	}
}

func (m *curseHash) sum() uint32 {
	h := m.hash
	if m.shift > 0 {
		h = (h ^ m.word) * curseFactor
	}
	h = (h ^ h>>13) * curseFactor
	return h ^ h>>15
}
