// Package launcher prepares Minecraft Java Edition client files for Game Harbor.
package launcher

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"path/filepath"
	"regexp"
	"time"
)

const (
	metadataBase = "https://piston-meta.mojang.com"
	manifestURL  = metadataBase + "/mc/game/version_manifest_v2.json"
	maxJSON      = 2 << 20
	maxClient    = 128 << 20
)

var (
	releaseID = regexp.MustCompile(`^[0-9]{1,3}(\.[0-9]{1,3}){1,3}$`)
	objectID  = regexp.MustCompile(`^[0-9a-f]{40}$`)
)

// PreparedClient describes verified files only. Libraries, assets, Java and
// account setup are separate steps before a game can run.
type PreparedClient struct {
	metadata     []byte
	VersionID    string `json:"versionId"`
	MetadataPath string `json:"metadataPath"`
	ClientPath   string `json:"clientPath"`
	JavaMajor    int    `json:"javaMajor"`
}

type download struct {
	URL  string `json:"url"`
	SHA1 string `json:"sha1"`
	Size int64  `json:"size"`
}

type release struct {
	ID   string `json:"id"`
	Type string `json:"type"`
	download
}

type versionDetails struct {
	ID          string `json:"id"`
	Type        string `json:"type"`
	JavaVersion struct {
		Major int `json:"majorVersion"`
	} `json:"javaVersion"`
	Downloads struct {
		Client download `json:"client"`
	} `json:"downloads"`
}

// PrepareClient resolves a numeric release ID or "latest-release" against
// Mojang's live catalog. cacheDir must be dedicated to Game Harbor.
func PrepareClient(ctx context.Context, cacheDir, versionID string) (PreparedClient, error) {
	return prepareClient(ctx, cacheDir, versionID, http.DefaultTransport)
}

func downloadClient(transport http.RoundTripper) *http.Client {
	return &http.Client{
		Transport:     transport,
		Timeout:       30 * time.Minute,
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
}

func prepareClient(ctx context.Context, cacheDir, versionID string, transport http.RoundTripper) (PreparedClient, error) {
	var empty PreparedClient
	if cacheDir == "" || (versionID != "latest-release" && !releaseID.MatchString(versionID)) {
		return empty, errors.New("choose a launcher cache and a Minecraft release such as 1.21.4 or latest-release")
	}
	client := downloadClient(transport)
	entry, err := lookupRelease(ctx, client, versionID)
	if err != nil {
		return empty, fmt.Errorf("Minecraft release list: %w", err)
	}

	root, err := openCache(cacheDir)
	if err != nil {
		return empty, err
	}
	defer root.Close()
	metadataName := entry.SHA1 + ".json"
	var raw bytes.Buffer
	if err := cacheDownload(ctx, client, root, metadataName, entry.download, &raw); err != nil {
		return empty, fmt.Errorf("Minecraft version metadata: %w", err)
	}
	var details versionDetails
	if json.Unmarshal(raw.Bytes(), &details) != nil || details.ID != entry.ID || details.Type != "release" || details.JavaVersion.Major < 1 {
		return empty, errors.New("invalid Minecraft version metadata")
	}
	jar := details.Downloads.Client
	path := "/v1/objects/" + jar.SHA1 + "/client.jar"
	// Older releases such as 1.7.10 still reference Mojang's legacy host.
	if !objectID.MatchString(jar.SHA1) || jar.Size <= 0 || jar.Size > maxClient ||
		(jar.URL != "https://piston-data.mojang.com"+path && jar.URL != "https://launcher.mojang.com"+path) {
		return empty, errors.New("invalid Minecraft client download details")
	}
	clientName := jar.SHA1 + ".jar"
	if err := cacheDownload(ctx, client, root, clientName, jar, nil); err != nil {
		return empty, fmt.Errorf("Minecraft client: %w", err)
	}
	return PreparedClient{
		metadata:  raw.Bytes(),
		VersionID: entry.ID, JavaMajor: details.JavaVersion.Major,
		MetadataPath: filepath.Join(cacheDir, metadataName), ClientPath: filepath.Join(cacheDir, clientName),
	}, nil
}

func lookupRelease(ctx context.Context, client *http.Client, id string) (release, error) {
	var index struct {
		Latest struct {
			Release string `json:"release"`
		} `json:"latest"`
		Versions []release `json:"versions"`
	}
	body, err := openDownload(ctx, client, manifestURL, maxJSON)
	if err != nil {
		return release{}, err
	}
	defer body.Close()
	raw, err := io.ReadAll(io.LimitReader(body, maxJSON+1))
	if err != nil {
		return release{}, err
	}
	if len(raw) > maxJSON || json.Unmarshal(raw, &index) != nil {
		return release{}, errors.New("invalid Mojang manifest")
	}
	if id == "latest-release" {
		id = index.Latest.Release
	}
	for _, item := range index.Versions {
		if item.ID != id || item.Type != "release" {
			continue
		}
		if !releaseID.MatchString(id) || !objectID.MatchString(item.SHA1) ||
			item.URL != metadataBase+"/v1/packages/"+item.SHA1+"/"+id+".json" {
			return release{}, errors.New("invalid Mojang metadata reference")
		}
		item.Size = 0 // Mojang publishes no exact length for version metadata.
		return item, nil
	}
	return release{}, errors.New("release not found in Mojang's catalog")
}

var indexURL = regexp.MustCompile(`^https://(?:piston-meta|launchermeta)\.mojang\.com/v1/packages/([a-f0-9]{40})/[a-zA-Z0-9_+.-]+\.json$`)

func fetchAssetIndex(ctx context.Context, cacheDir, url, sha1 string, size int64) ([]byte, error) {
	match := indexURL.FindStringSubmatch(url)
	if match == nil || match[1] != sha1 || size <= 0 || size > 16<<20 {
		return nil, errors.New("invalid Minecraft asset index reference")
	}
	root, err := openCache(cacheDir)
	if err != nil {
		return nil, err
	}
	defer root.Close()
	var raw bytes.Buffer
	index := download{URL: url, SHA1: sha1, Size: size}
	if err := cacheDownload(ctx, downloadClient(http.DefaultTransport), root, sha1+".json", index, &raw); err != nil {
		return nil, fmt.Errorf("Minecraft asset index: %w", err)
	}
	return raw.Bytes(), nil
}
