package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func TestCurseForge(t *testing.T) {
	jar := fakeJar(t, "apple")
	other := fakeJar(t, "berry")
	mod := extraMod{Name: "apple.jar", SHA512: digestOf(jar), Size: int64(len(jar)), Side: "both", CurseProject: 321, CurseFile: 1234056, CurseSlug: "test-mod"}
	server := extraMod{Name: "server.jar", SHA512: digestOf(other), Size: int64(len(other)), Side: "server", CurseProject: 987, CurseFile: 999}
	raw, code := customFile(t, fixture(), []extraMod{mod, server})
	const key = "mock-key"
	const download = "https://edge.forgecdn.net/files/1234/56/apple%20test.jar"
	for _, name := range []string{"available", "noKey", "timeout", "apiRedirect", "cdnRedirect", "denied", "rateLimit", "restricted", "unset", "deleted", "project", "game", "class", "file", "wrongOwner", "wrongGame", "wrongVersion", "wrongLoader", "unavailable", "noUrl", "otherHost", "otherFile", "userinfo", "query", "wrongSize", "oversize", "wrongDigest"} {
		t.Run(name, func(t *testing.T) {
			project := map[string]any{"id": 321, "gameId": 432, "classId": 6, "isAvailable": true, "allowModDistribution": true}
			file := map[string]any{"id": 1234056, "modId": 321, "gameId": 432, "isAvailable": true, "gameVersions": []string{"Fabric", "1.21.4"}, "fileLength": len(jar), "fileName": "apple test.jar", "downloadUrl": download}
			count := 3
			switch name {
			case "noKey":
				count = 0
			case "timeout", "apiRedirect", "denied", "rateLimit":
				count = 1
			case "restricted":
				project["allowModDistribution"] = false
				count = 1
			case "unset":
				project["allowModDistribution"] = nil
				count = 1
			case "deleted":
				project["isAvailable"] = false
				count = 1
			case "project":
				project["id"] = 322
				count = 1
			case "game":
				project["gameId"] = 433
				count = 1
			case "class":
				project["classId"] = 7
				count = 1
			case "file":
				file["id"] = 987
				count = 2
			case "wrongOwner":
				file["modId"] = 987
				count = 2
			case "wrongGame":
				file["gameId"] = 433
				count = 2
			case "wrongVersion":
				file["gameVersions"] = []string{"Fabric", "1.21"}
				count = 2
			case "wrongLoader":
				file["gameVersions"] = []string{"Forge", "1.21.4"}
				count = 2
			case "unavailable":
				file["isAvailable"] = false
				count = 2
			case "noUrl":
				file["downloadUrl"] = nil
				count = 2
			case "otherHost":
				file["downloadUrl"] = strings.Replace(download, ".net/", ".net.example.org/", 1)
				count = 2
			case "otherFile":
				file["downloadUrl"] = strings.Replace(download, "/56/", "/57/", 1)
				count = 2
			case "userinfo":
				file["downloadUrl"] = strings.Replace(download, ".net/", ".net@example.org/", 1)
				count = 2
			case "query":
				file["downloadUrl"] = download + "?a=1"
				count = 2
			case "wrongSize":
				file["fileLength"] = 99
				count = 2
			}
			calls := 0
			client := &http.Client{Transport: mockTransport(func(r *http.Request) (*http.Response, error) {
				calls++
				if calls > count || r.Method != "GET" || r.Header.Get("x-api-key") != key || strings.Contains(r.URL.String(), key) {
					t.Fatal("unexpected request")
				}
				data := jar
				status := 200
				switch r.URL.String() {
				case "https://api.curseforge.com/v1/mods/321":
					data, _ = json.Marshal(map[string]any{"data": project})
					switch name {
					case "apiRedirect":
						status = 302
					case "timeout":
						return nil, errors.New(key)
					case "denied":
						status = 401
						data = []byte(key)
					case "rateLimit":
						status = 429
					}
				case "https://api.curseforge.com/v1/mods/321/files/1234056":
					data, _ = json.Marshal(map[string]any{"data": file})
				case download:
					switch name {
					case "cdnRedirect":
						status = 301
					case "wrongDigest":
						data = other
					case "oversize":
						data = append(bytes.Clone(jar), 0)
					}
				default:
					t.Fatal("unexpected destination")
				}
				return &http.Response{StatusCode: status, Header: http.Header{"Location": []string{"https://example.org/"}}, Body: io.NopCloser(bytes.NewReader(data)), ContentLength: -1}, nil
			})}
			s := session{client: client, curseKey: key, launcher: "mock", cache: t.TempDir(), launch: func(string, ...string) error { t.Fatal("premature import"); return nil }}
			defer s.reset()
			if name == "noKey" {
				s.curseKey = ""
			}
			r := s.dispatch("custom", code, "", bytes.NewReader(raw))
			upload := r["upload"]
			if upload == "" || r["source:apple.jar"] == "" || r["curse:server.jar"] != "" || (r["curse:apple.jar"] == mod.SHA512) != (name != "noKey") {
				t.Fatal(r)
			}
			if s.action("curseforge", mod.SHA512, "stale")["error"] == "" || s.action("curseforge", server.SHA512, upload)["error"] == "" || calls != 0 {
				t.Fatal("network before valid approval")
			}
			r = s.action("curseforge", mod.SHA512, upload)
			b, _ := json.Marshal(r)
			if calls != count || bytes.Contains(b, []byte(key)) {
				t.Fatal("unexpected request count or sensitive output", calls)
			}
			if name != "available" {
				if r["error"] == "" || r["approval"] != "" || r["source:apple.jar"] == "" || r["upload"] != upload || len(s.custom.verified) != 0 {
					t.Fatal(r)
				}
				r = s.dispatch("extra", "", upload, bytes.NewReader(jar))
			}
			if r["approval"] == "" || len(s.custom.verified) != 1 || s.custom.verified[0] != mod || s.action("curseforge", mod.SHA512, upload)["error"] == "" || calls != count {
				t.Fatal("wrong review result")
			}
		})
	}
}

func TestIntegrationKey(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("HOME", dir)
	t.Setenv(curseEnv, "placeholder")
	check := func(want string) {
		t.Helper()
		got, err := integrationKey()
		if err != nil || got != want {
			t.Fatal("unexpected key handling")
		}
		if _, ok := os.LookupEnv(curseEnv); ok {
			t.Fatal("secret left in child environment")
		}
	}
	check("placeholder")
	check("")
	t.Setenv(curseEnv, "mock\nheader")
	check("")
	if runtime.GOOS != "linux" {
		return
	}
	base := filepath.Join(dir, ".config", "game-harbor")
	if os.MkdirAll(base, 0700) != nil {
		t.Fatal("fixture")
	}
	p := filepath.Join(base, "curseforge.key")
	if os.WriteFile(p, []byte("test\n"), 0600) != nil {
		t.Fatal("fixture")
	}
	check("test")
	t.Setenv(curseEnv, "override")
	check("override")
	if os.Chmod(p, 0644) != nil {
		t.Fatal("fixture")
	}
	check("")
	if os.Chmod(p, 0600) != nil || os.Rename(p, p+".other") != nil || os.Symlink(p+".other", p) != nil {
		t.Fatal("fixture")
	}
	check("")
}
