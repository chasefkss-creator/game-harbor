package main

import (
	"context"
	"crypto/rand"
	_ "embed"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"gameharbor.local/pack-helper/internal/packverify"
	"io"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"sync"
	"time"
)

//go:embed index.html
var page []byte

func ticket() string {
	var nonce [32]byte
	rand.Read(nonce[:])
	return hex.EncodeToString(nonce[:])
}

func run(program string, args ...string) error {
	command := exec.Command(program, args...)
	if err := command.Start(); err != nil {
		return err
	}
	return command.Process.Release()
}

func browser(link string) error {
	if runtime.GOOS == "windows" {
		root := os.Getenv("SystemRoot")
		if !filepath.IsAbs(root) {
			return os.ErrNotExist
		}
		return run(filepath.Join(root, "System32", "rundll32.exe"), "url.dll,FileProtocolHandler", link)
	}
	return run("/usr/bin/xdg-open", link)
}
func prism() string {
	paths := []string{"/usr/bin/prismlauncher", "/usr/local/bin/prismlauncher"}
	if runtime.GOOS == "windows" {
		paths = nil
		for _, base := range []string{os.Getenv("ProgramFiles"), os.Getenv("LOCALAPPDATA")} {
			if !filepath.IsAbs(base) {
				continue
			}
			for _, dir := range []string{"PrismLauncher", "Prism Launcher", "Programs/PrismLauncher", "Programs/Prism Launcher"} {
				paths = append(paths, filepath.Join(base, dir, "prismlauncher.exe"))
			}
		}
	}
	for _, name := range paths {
		if f, err := os.Stat(name); err == nil && f.Mode().IsRegular() {
			return name
		}
	}
	return ""
}

type session struct {
	touched                                time.Time
	custom                                 *customPack
	curseKey                               string
	host, token, approval, launcher, cache string
	client                                 *http.Client
	launch                                 func(string, ...string) error
	lock                                   sync.Mutex
	pack                                   []byte
	finished                               bool
}
type result map[string]string

func (s *session) action(command, code, approval string) result {
	return s.dispatch(command, code, approval, nil)
}
func (s *session) dispatch(command, code, approval string, reader io.Reader) result {
	if !s.lock.TryLock() {
		return result{"error": "Already checking a pack. Wait for the result."}
	}
	defer func() { s.touched = time.Now(); s.lock.Unlock() }()
	if s.finished {
		return result{"error": "This import is finished. Reopen Game Harbor Pack Helper for another."}
	}
	switch command {
	case "custom":
		s.reset()
		if reader == nil {
			return result{"error": "Choose the matching pack file."}
		}
		raw, err := io.ReadAll(io.LimitReader(reader, maxCustom+1))
		if err != nil || len(raw) > maxCustom {
			return result{"error": "Use the Game Harbor export, up to 1 MiB."}
		}
		pack, err := customManifest(raw, code)
		if err != nil {
			return result{"error": err.Error()}
		}
		if pack.count == 0 && len(pack.waiting) == 0 && pack.serverOnly > 0 {
			return result{"message": "All mods run on the server. Open Minecraft Java " + pack.minecraft + " and join using the host’s address."}
		}
		if s.launcher == "" {
			return result{"error": "Install Prism Launcher in its standard location and reopen this helper."}
		}
		s.custom = pack
		return s.review()
	case "extra":
		if reader == nil {
			return result{"error": "Choose a matching mod file."}
		}
		return s.supply(reader, approval)
	case "curseforge":
		return s.fromCurseForge(code, approval)
	case "check":
		s.reset()
		c, err := packverify.Parse(code)
		if err != nil {
			return result{"error": err.Error()}
		}
		if s.launcher == "" {
			return result{"error": "Install Prism Launcher in its standard location and reopen this helper, or review the release manually.", "url": c.Page()}
		}
		title, data, err := c.Check(s.client)
		if err != nil {
			response := result{"error": err.Error()}
			if err == packverify.Unsupported || err == packverify.ManualImport {
				response["url"] = c.Page()
			}
			return response
		}
		s.pack = data.Data
		fabric := ""
		if data.Loader == "fabric" {
			fabric = data.LoaderVersion
		}
		s.approval = ticket()
		return result{
			"omissions": data.Omissions(),
			"summary":   fmt.Sprintf("Prism will see %d client files in this pack.", len(data.Files)),
			"title":     title, "minecraft": c.Minecraft, "loader": data.Loader, "loaderVersion": data.LoaderVersion, "fabric": fabric,
			"release": c.Release, "url": c.Page(), "approval": s.approval,
		}
	case "import":
		if approval == "" || approval != s.approval || (len(s.pack) == 0 && s.custom == nil) {
			return result{"error": "Check your code again before importing."}
		}
		defer s.reset()
		folder, err := os.MkdirTemp(s.cache, "GameHarbor-")
		if err != nil {
			return result{"error": "Could not save the import. Check free space and try again."}
		}
		filename := "Game-Harbor.mrpack"
		if s.custom != nil {
			filename = "Game-Harbor-" + s.custom.code + "-" + ticket()[:8] + ".mrpack"
		}
		name := filepath.Join(folder, filename)
		if s.custom != nil {
			var file *os.File
			file, err = os.OpenFile(name, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
			if err == nil {
				err = s.custom.write(file)
				if closeErr := file.Close(); err == nil {
					err = closeErr
				}
			}
		} else {
			err = os.WriteFile(name, s.pack, 0600)
		}
		if err != nil {
			os.RemoveAll(folder)
			return result{"error": "Could not save the import. Check free space and try again."}
		}
		if err = s.launch(s.launcher, "-I", name); err != nil {
			os.RemoveAll(folder)
			return result{"error": "Could not open Prism Launcher. Check its installation and try again."}
		}
		s.finished = true
		return result{"message": "Finish the import in Prism Launcher. Choose a new instance and wait for Prism to finish downloading the mods. Then launch it yourself and join the server."}
	}
	return result{"error": "Check your invite code first."}
}
func (s *session) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Referrer-Policy", "no-referrer")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Content-Security-Policy", "default-src 'none'; script-src 'unsafe-inline'; style-src 'unsafe-inline'; connect-src 'self'; frame-ancestors 'none'; base-uri 'none'; form-action 'none'")
	deny := func() { http.Error(w, "Open the helper from your PC.", http.StatusForbidden) }
	site := r.Header.Get("Sec-Fetch-Site")
	if r.Host != s.host || r.URL.RawQuery != "" || (site != "" && site != "none" && site != "same-origin") {
		deny()
		return
	}
	if r.Method == "GET" && r.URL.Path == "/" {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.Write(page)
		return
	}
	if r.Method != "POST" || r.Header.Get("Origin") != "http://"+s.host || len(r.Header.Values("Origin")) != 1 ||
		r.Header.Get("X-Harbor") != s.token || len(r.Header.Values("X-Harbor")) != 1 {
		deny()
		return
	}
	if (r.URL.Path == "/custom" || r.URL.Path == "/extra") && r.Header.Get("Content-Type") == "application/octet-stream" {
		w.Header().Set("Content-Type", "application/json")
		result := s.dispatch(r.URL.Path[1:], r.Header.Get("X-Pack-Code"), r.Header.Get("X-File-Check"), http.MaxBytesReader(w, r.Body, packverify.MaxPack))
		json.NewEncoder(w).Encode(result)
		return
	}
	if r.URL.Path != "/pack" || r.Header.Get("Content-Type") != "application/json" {
		deny()
		return
	}
	body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, 16384))
	var cmd struct{ Action, Code, Approval string }
	if err != nil || json.Unmarshal(body, &cmd) != nil {
		http.Error(w, "Invalid request.", 400)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(s.action(cmd.Action, cmd.Code, cmd.Approval))
}
func main() {
	key, err := integrationKey()
	if err != nil {
		fmt.Println("Could not isolate the CurseForge key. Remove it and reopen Pack Helper.")
		return
	}
	listener, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		fmt.Println("Could not start Game Harbor Pack Helper.")
		return
	}
	cache, err := os.UserCacheDir()
	if err != nil || !filepath.IsAbs(cache) {
		fmt.Println("Check your user cache folder.")
		return
	}
	if os.MkdirAll(cache, 0700) != nil {
		return
	}
	client := &http.Client{Timeout: 3 * time.Minute, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	s := &session{touched: time.Now(), host: listener.Addr().String(), token: ticket(), client: client, cache: cache, launcher: prism(), launch: run, curseKey: key}
	defer func() { s.lock.Lock(); defer s.lock.Unlock(); s.reset() }()
	server := &http.Server{Handler: s, ReadTimeout: 2 * time.Minute, ReadHeaderTimeout: 10 * time.Second, WriteTimeout: 10 * time.Minute, IdleTimeout: 20 * time.Second, MaxHeaderBytes: 8192}
	go server.Serve(listener)
	defer server.Close()
	url := "http://" + s.host + "/#" + s.token
	fmt.Println("Keep this window open while checking your pack. This private link closes after 15 minutes of inactivity. Do not share it.")
	fmt.Println(url)
	if browser(url) != nil {
		fmt.Println("Open the private link above in your browser.")
	}
	// End the helper after one handoff, or expire an unused local session.
	tick := time.NewTicker(time.Second)
	defer tick.Stop()
	for range tick.C {
		if !s.lock.TryLock() {
			continue
		}
		stop := s.finished || time.Since(s.touched) >= 15*time.Minute
		if stop {
			s.finished = true
		}
		s.lock.Unlock()
		if stop {
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			server.Shutdown(ctx)
			cancel()
			return
		}
	}
}
