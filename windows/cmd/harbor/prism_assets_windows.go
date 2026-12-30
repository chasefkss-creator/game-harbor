package main

import (
	"archive/zip"
	"context"
	"crypto/rand"
	"crypto/sha512"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"net/url"
	"os"
	"regexp"
	"slices"
	"strings"
)

var assetGame = regexp.MustCompile(`^[A-Za-z0-9._+-]{1,40}$`)
var assetLoaders = map[string][]string{"shader": {"iris", "optifine", "canvas", "vanilla", "vanilla-shader"}, "resourcepack": {"minecraft"}, "datapack": {"datapack"}}

type assetRelease struct {
	File    string   `json:"file"`
	Version string   `json:"version"`
	Size    int64    `json:"size"`
	SHA     string   `json:"sha"`
	Loaders []string `json:"loaders"`
	link    string
}

func chooseAsset(rows []modrinthRelease, q prismRequest) (assetRelease, error) {
	slices.SortStableFunc(rows, func(a, b modrinthRelease) int { return strings.Compare(b.Published, a.Published) })
	for _, row := range rows {
		if row.ProjectID != q.Project || row.Status != "listed" || row.Type != "release" || !modrinthID.MatchString(row.ID) || !slices.Contains(row.GameVersions, q.Game) || !slices.ContainsFunc(row.Loaders, func(v string) bool { return slices.Contains(assetLoaders[q.Section], v) }) {
			continue
		}
		primary := 0
		for _, f := range row.Files {
			if f.Primary {
				primary++
			}
		}
		if primary != 1 {
			continue
		}
		for _, f := range row.Files {
			if !f.Primary || !strings.HasSuffix(strings.ToLower(f.Filename), ".zip") || f.Size < 1 || f.Size > 128<<20 {
				continue
			}
			name, ok := strings.CutPrefix(f.URL, "https://cdn.modrinth.com/data/"+q.Project+"/versions/"+row.ID+"/")
			decoded, err := url.PathUnescape(name)
			digest := strings.ToLower(f.Hashes["sha512"])
			if !ok || err != nil || decoded != f.Filename || strings.ContainsAny(name, "/?#\\ ") || strings.ContainsAny(decoded, "/\\%\x00\r\n") || !modrinthHash.MatchString(digest) {
				continue
			}
			return assetRelease{f.Filename, row.ID, f.Size, digest, row.Loaders, f.URL}, nil
		}
	}
	return assetRelease{}, errors.New("No compatible stable primary ZIP up to 128 MiB. Check this project in Prism.")
}

func saveAsset(ctx context.Context, root *os.Root, meta assetRelease, dest string) error {
	tmp := ".harbor-" + rand.Text() + ".part"
	file, err := root.OpenFile(tmp, os.O_CREATE|os.O_EXCL|os.O_RDWR, 0600)
	if err != nil {
		return err
	}
	defer root.Remove(tmp)
	defer file.Close()
	digest := sha512.New()
	if err = modTransfer(ctx, "Modrinth", "GET", meta.link, nil, meta.Size, io.MultiWriter(file, digest)); err != nil {
		return err
	}
	size, err := file.Seek(0, io.SeekCurrent)
	var sig [4]byte
	_, readErr := file.ReadAt(sig[:], 0)
	if err != nil || readErr != nil || size != meta.Size || string(sig[:]) != "PK\x03\x04" || hex.EncodeToString(digest.Sum(nil)) != meta.SHA {
		return errors.New("ZIP or checksum mismatch. The download was discarded.")
	}
	if archive, e := zip.NewReader(&previewReader{file, 4 << 20}, size); e != nil || len(archive.File) == 0 {
		return errors.New("Invalid or oversized ZIP directory. The download was discarded.")
	}
	if err = file.Close(); err != nil {
		return err
	}
	if err = root.Link(tmp, dest); err != nil {
		return errors.New("Could not save the ZIP. Check for an existing file or an unsupported drive.")
	}
	return nil
}

func prismAssets(ctx context.Context, op string, q prismRequest) (any, error) {
	if !q.Confirm || !assetGame.MatchString(q.Game) || assetLoaders[q.Section] == nil {
		return nil, errInvalid
	}
	if op == "assetsearch" {
		if len([]rune(q.Name)) > 100 {
			return nil, errInvalid
		}
		facets, _ := json.Marshal([][]string{{"project_type:" + q.Section}, {"versions:" + q.Game}})
		var data struct {
			Hits []struct {
				Project       string `json:"project_id"`
				Title, Author string
			}
		}
		if err := modrinthAPI(ctx, "search", url.Values{"facets": {string(facets)}, "query": {strings.TrimSpace(q.Name)}, "limit": {"10"}}, &data); err != nil {
			return nil, err
		}
		hits := []map[string]string{}
		for _, r := range data.Hits[:min(10, len(data.Hits))] {
			if modrinthID.MatchString(r.Project) {
				hits = append(hits, map[string]string{"project": r.Project, "author": modText(r.Author, 80), "title": modText(r.Title, 100)})
			}
		}
		return map[string]any{"hits": hits}, nil
	}
	if !modrinthID.MatchString(q.Project) {
		return nil, errInvalid
	}
	game, _ := json.Marshal([]string{q.Game})
	var rows []modrinthRelease
	if err := modrinthAPI(ctx, "project/"+q.Project+"/version", url.Values{"game_versions": {string(game)}, "include_changelog": {"false"}}, &rows); err != nil {
		return nil, err
	}
	meta, err := chooseAsset(rows, q)
	if err != nil {
		return nil, err
	}
	if op == "assetreview" {
		return meta, nil
	}
	if op != "assetsave" || meta.Version != q.Release || meta.SHA != q.Plan {
		return nil, errors.New("Release changed. Review again.")
	}
	root, err := openPrismDownloads()
	if err != nil {
		return nil, err
	}
	defer root.Close()
	dest := q.Section + "-" + q.Project + "-" + q.Release + ".zip"
	if err = saveAsset(ctx, root, meta, dest); err != nil {
		return nil, err
	}
	return map[string]string{"saved": dest}, nil
}
