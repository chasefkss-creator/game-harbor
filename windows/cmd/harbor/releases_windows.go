package main

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"time"
)

const releasesBase = "https://github.com/chasefkss-creator/game-harbor/releases/tag/"

var publicTag = regexp.MustCompile(`^(?:windows-host-)?v([0-9]{1,5}\.[0-9]{1,5}\.[0-9]{1,5})(?:-preview\.([1-9][0-9]{0,4}))?$`)

func publicWindowsTags(data []byte) ([]string, error) {
	var rows []struct {
		Tag               string `json:"tag_name"`
		Draft, Prerelease *bool
		Assets            []struct {
			Name, State string
			Size        int64
		}
	}
	if json.Unmarshal(data, &rows) != nil || rows == nil {
		return nil, errInvalid
	}
	tags := []string{}
	for _, row := range rows {
		m := publicTag.FindStringSubmatch(row.Tag)
		if m == nil || row.Draft == nil || *row.Draft || (m[2] == "" && (row.Prerelease == nil || *row.Prerelease)) {
			continue
		}
		version := m[1]
		if m[2] != "" {
			version = "Preview-" + m[2]
		}
		var setup, checks bool
		for _, file := range row.Assets {
			if file.State != "uploaded" || file.Size <= 0 {
				continue
			}
			switch file.Name {
			case "SHA256SUMS":
				checks = true
			case "Game-Harbor-Lighthouse-Setup-x64.exe", "Game-Harbor-Lighthouse-" + version + "-Setup-x64.exe":
				setup = true
			}
		}
		if setup && checks {
			tags = append(tags, row.Tag)
		}
	}
	return tags, nil
}

func checkHarborReleases() (any, error) {
	return startModJob(8*time.Second, func(ctx context.Context) (any, error) {
		failure := errors.New("Unable to check GitHub releases. Try again later.")
		client := http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
		req, err := http.NewRequestWithContext(ctx, "GET", "https://api.github.com/repos/chasefkss-creator/game-harbor/releases?per_page=100", nil)
		if err != nil {
			return nil, failure
		}
		response, err := client.Do(req)
		if err != nil {
			return nil, failure
		}
		defer response.Body.Close()
		if response.StatusCode != 200 {
			return nil, failure
		}
		const limit = 4 << 20
		data, err := io.ReadAll(io.LimitReader(response.Body, limit+1))
		if err != nil || len(data) > limit {
			return nil, failure
		}
		tags, err := publicWindowsTags(data)
		if err != nil {
			return nil, failure
		}
		return map[string]any{"tags": tags}, nil
	})
}

// No preference, unreadable data and unfamiliar values all mean no network traffic.
func releaseNotices(home, change string) (map[string]string, error) {
	path := filepath.Join(home, "release-notices.json")
	value := "off"
	switch change {
	case "":
		if info, err := os.Lstat(path); err == nil && info.Mode().IsRegular() && info.Size() <= 64 {
			raw, err := os.ReadFile(path)
			var saved string
			if err == nil && json.Unmarshal(raw, &saved) == nil && (saved == "preview" || saved == "stable") {
				value = saved
			}
		}
	case "off", "stable", "preview":
		if err := writeValheim(path, change); err != nil {
			return nil, err
		}
		value = change
	default:
		return nil, errInvalid
	}
	return map[string]string{"channel": value}, nil
}
