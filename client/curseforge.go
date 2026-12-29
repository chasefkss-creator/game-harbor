package main

import (
	"encoding/json"
	"fmt"
	"gameharbor.local/pack-helper/internal/packverify"
	"io"
	"math"
	"net/http"
	"net/url"
	"os"
	"slices"
	"strings"
	"time"
)

const curseEnv = "GAME_HARBOR_CURSEFORGE_KEY"
const curseAPI = "https://api.curseforge.com/v1/mods/"
const curseCDN = "https://edge.forgecdn.net/files/"

func ignoredKey() string {
	fmt.Println("Could not use the CurseForge key. Check its format and file permissions. You can still select files manually.")
	return ""
}

func integrationKey() (string, error) {
	key, present := os.LookupEnv(curseEnv)
	if present {
		// Do not pass the secret to the browser or Prism.
		if err := os.Unsetenv(curseEnv); err != nil {
			return "", err
		}
	} else {
		key = localCurseKey()
	}
	key = strings.TrimSuffix(strings.TrimSuffix(key, "\n"), "\r")
	if len(key) > 512 || strings.IndexFunc(key, func(r rune) bool { return r < 33 || r > 126 }) >= 0 {
		return ignoredKey(), nil
	}
	return key, nil
}

func (m extraMod) hasCurseIDs() bool {
	return m.CurseProject > 0 && m.CurseProject <= math.MaxInt32 && m.CurseFile > 0 && m.CurseFile <= math.MaxInt32
}

// Only send the key on these two HTTPS paths. Ignore redirects, cookies and
// caller-provided URL components. Never expose provider responses to the browser.
func (s *session) curseGet(endpoint string, limit int64, timeout time.Duration) []byte {
	if s.curseKey == "" || !(strings.HasPrefix(endpoint, curseAPI) || strings.HasPrefix(endpoint, curseCDN)) {
		return nil
	}
	req, err := http.NewRequest("GET", endpoint, nil)
	if err != nil {
		return nil
	}
	req.Header.Set("User-Agent", "GameHarbor-PackHelper/0.1 (desktop import)")
	req.Header.Set("x-api-key", s.curseKey)
	client := &http.Client{Transport: s.client.Transport, Timeout: timeout,
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	res, err := client.Do(req)
	if err != nil {
		return nil
	}
	defer res.Body.Close()
	if res.StatusCode != 200 || res.ContentLength > limit {
		return nil
	}
	b, err := io.ReadAll(io.LimitReader(res.Body, limit+1))
	if err != nil || int64(len(b)) > limit {
		return nil
	}
	return b
}

func (s *session) curseDownload(mod extraMod, game string) []byte {
	if !mod.hasCurseIDs() || mod.Size <= 0 || mod.Size > packverify.MaxPack {
		return nil
	}
	const minecraftID, modsClass = 432, 6
	project := fmt.Sprintf("%s%d", curseAPI, mod.CurseProject)
	var info struct {
		Data struct {
			ID, GameID, ClassID               int64
			IsAvailable, AllowModDistribution bool
		}
	}
	p := &info.Data
	if json.Unmarshal(s.curseGet(project, 2<<20, 20*time.Second), &info) != nil ||
		p.ID != mod.CurseProject || p.GameID != minecraftID || p.ClassID != modsClass ||
		!p.IsAvailable || !p.AllowModDistribution {
		return nil
	}
	release := fmt.Sprintf("%s/files/%d", project, mod.CurseFile)
	var meta struct {
		Data struct {
			ID, GameID, ModID, FileLength int64
			IsAvailable                   bool
			FileName, DownloadURL         string
			GameVersions                  []string
		}
	}
	f := &meta.Data
	if json.Unmarshal(s.curseGet(release, 2<<20, 20*time.Second), &meta) != nil ||
		!f.IsAvailable || f.ID != mod.CurseFile || f.GameID != minecraftID || f.ModID != mod.CurseProject ||
		f.FileLength != mod.Size || !slices.Contains(f.GameVersions, game) || !slices.Contains(f.GameVersions, "Fabric") ||
		!packverify.LocalName(f.FileName) || strings.Contains(f.FileName, "/") || !strings.HasSuffix(strings.ToLower(f.FileName), ".jar") {
		return nil
	}
	// Require an actual provider-supplied download URL. Never derive a
	// replacement if the provider withholds a URL or returns another host.
	path := fmt.Sprintf("%d/%d/%s", f.ID/1000, f.ID%1000, f.FileName)
	decoded, err := url.PathUnescape(f.DownloadURL)
	if err != nil || !strings.HasPrefix(f.DownloadURL, curseCDN) || decoded != curseCDN+path {
		return nil
	}
	return s.curseGet(f.DownloadURL, mod.Size, 3*time.Minute)
}

func (s *session) fromCurseForge(digest, challenge string) result {
	p := s.custom
	if p == nil || challenge == "" || p.upload != challenge || len(p.waiting) == 0 {
		return result{"error": "Check the custom pack again."}
	}
	for _, mod := range p.waiting {
		if mod.SHA512 == digest && mod.hasCurseIDs() && s.curseKey != "" {
			data := s.curseDownload(mod, p.minecraft)
			if int64(len(data)) == mod.Size {
				return s.stage(data, digest)
			}
			break
		}
	}
	r := s.review()
	r["error"] = "Couldn’t get this exact file from CurseForge. Choose the matching file manually."
	return r
}
