package main

import (
	"bufio"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"syscall"
	"time"

	"gameharbor/windows/internal/preflight"
	"golang.org/x/sys/windows/registry"
)

type valheimProfile struct {
	ID, Name, Network         string
	Hours                     int
	Preset, ModPack           string
	SaveInterval, AutoBackups int
}
type valheimRequest struct {
	Profile          valheimProfile
	Password         string
	Backup, CopyName string
	TrustMods        bool
}
type valheimState struct {
	Name, Status, Join, Session, ModPack string
	ID                                   string
	Started                              int64
}

var vhID = regexp.MustCompile("^[a-f0-9]{24}$")
var vhName = regexp.MustCompile("^[\\p{L}\\p{N}][\\p{L}\\p{N} _.'-]{0,39}$")
var vhCode = regexp.MustCompile("(?i)\\bjoin code\\s*[:=]?\\s*([0-9]{6})\\b")

func valheimExecutable() string {
	root := filepath.Join(os.Getenv("ProgramFiles(x86)"), "Steam")
	key, err := registry.OpenKey(registry.CURRENT_USER, "Software\\Valve\\Steam", registry.QUERY_VALUE)
	if err == nil {
		defer key.Close()
		if p, _, e := key.GetStringValue("SteamPath"); e == nil && filepath.IsAbs(p) {
			root = p
		}
	}
	libraries := []string{root}
	raw, _ := os.ReadFile(filepath.Join(root, "steamapps", "libraryfolders.vdf"))
	pattern := regexp.MustCompile(`"path"\s+"([^"]+)"`)
	for _, match := range pattern.FindAllStringSubmatch(string(raw), -1) {
		libraries = append(libraries, strings.ReplaceAll(match[1], `\\`, `\`))
	}
	for _, dir := range libraries {
		if !filepath.IsAbs(dir) || strings.HasPrefix(dir, `\\`) {
			continue
		}
		path := filepath.Join(dir, "steamapps", "common", "Valheim dedicated server", "valheim_server.exe")
		if info, e := os.Lstat(path); e == nil && info.Mode().IsRegular() {
			return path
		}
	}
	return ""
}

func validValheim(p valheimProfile) bool {
	return valheimOptionsOK(p) && vhID.MatchString(p.ID) && vhName.MatchString(p.Name) && (p.Network == "lan" || p.Network == "crossplay") && (p.Hours == 0 || p.Hours == 1 || p.Hours == 2 || p.Hours == 4)
}

func writeValheim(path string, value any) error {
	f, err := os.CreateTemp(filepath.Dir(path), ".vh-*")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	err = json.NewEncoder(f).Encode(value)
	if err == nil {
		err = f.Sync() // A power cut must not leave an empty file.
	}
	closeErr := f.Close()
	if err != nil {
		return err
	}
	if closeErr != nil {
		return closeErr
	}
	return os.Rename(f.Name(), path)
}

func valheimLock(root string) (*os.File, error) {
	path, err := syscall.UTF16PtrFromString(filepath.Join(root, "session.lock"))
	if err != nil {
		return nil, err
	}
	handle, err := syscall.CreateFile(path, syscall.GENERIC_WRITE, 0, nil, syscall.OPEN_ALWAYS, syscall.FILE_ATTRIBUTE_NORMAL, 0)
	if err != nil {
		return nil, err
	}
	return os.NewFile(uintptr(handle), filepath.Join(root, "session.lock")), nil
}

func valheimStatus(root string) valheimState {
	var state valheimState
	data, _ := os.ReadFile(filepath.Join(root, "status.json"))
	json.Unmarshal(data, &state)
	if lock, err := valheimLock(root); err == nil {
		lock.Close()
		if !strings.HasPrefix(state.Status, "Stopped") && !strings.HasPrefix(state.Status, "Could") {
			return valheimState{}
		}
	}
	return state
}

func handleValheim(home, action, payload string) (any, error) {
	root := filepath.Join(home, "Valheim")
	if err := os.MkdirAll(root, 0700); err != nil {
		return nil, err
	}
	if !directPath(root) {
		return nil, errInvalid
	}
	switch action {
	case "list":
		profiles := []valheimProfile{}
		files, err := os.ReadDir(root)
		if err != nil {
			return nil, err
		}
		for _, dir := range files {
			if !dir.IsDir() || !vhID.MatchString(dir.Name()) {
				continue
			}
			data, err := os.ReadFile(filepath.Join(root, dir.Name(), "profile.json"))
			var p valheimProfile
			if err == nil && json.Unmarshal(data, &p) == nil && p.ID == dir.Name() && validValheim(p) {
				profiles = append(profiles, p)
			}
		}
		return map[string]any{"profiles": profiles, "installed": valheimExecutable() != ""}, nil
	case "status":
		return valheimStatus(root), nil
	case "stop":
		return nil, os.WriteFile(filepath.Join(root, "stop"), nil, 0600)
	case "save", "start", "backup", "backups", "restore", "playerPack":
	default:
		return nil, errors.New("Unknown Valheim action.")
	}
	var req valheimRequest
	if json.Unmarshal([]byte(payload), &req) != nil {
		return nil, errors.New("Check your server profile.")
	}
	p := &req.Profile
	p.Name = strings.TrimSpace(p.Name)
	if action == "playerPack" {
		return exportValheimClient(root, p.ModPack)
	}
	if !valheimOptionsOK(*p) {
		return nil, errors.New("Check your Valheim preset, mods and save settings.")
	}
	fresh := p.ID == ""
	if fresh {
		if action != "save" {
			return nil, errors.New("Save the profile first.")
		}
		var id [12]byte
		if _, err := rand.Read(id[:]); err != nil {
			return nil, err
		}
		p.ID = hex.EncodeToString(id[:])
	}
	if !validValheim(*p) {
		return nil, errors.New("Use a server name of 1–40 letters or numbers, spaces, apostrophes, periods, underscores or hyphens.")
	}
	dir := filepath.Join(root, p.ID)
	if fresh {
		if err := os.Mkdir(dir, 0700); err != nil {
			return nil, err
		}
	} else if info, err := os.Lstat(dir); err != nil || !info.IsDir() || info.Mode()&os.ModeSymlink != 0 {
		return nil, errors.New("Reopen this Valheim profile.")
	}
	if !directPath(dir) {
		return nil, errInvalid
	}
	if action == "backups" {
		return valheimBackups(home, p.ID), nil
	}
	if action == "start" && p.ModPack != "" && !req.TrustMods {
		return nil, errors.New("Review the selected Valheim mods before starting.")
	}
	if action == "save" || action == "backup" || action == "restore" {
		lock, e := valheimLock(root)
		if e != nil {
			return nil, errors.New("Save and stop Valheim before editing worlds or backups.")
		}
		defer lock.Close()
		if action == "save" {
			if !fresh {
				old, err := valheimReadProfile(dir, p.ID)
				if err != nil {
					return nil, err
				}
				if old.ModPack != p.ModPack && valheimHasSaves(dir) {
					return nil, errors.New("Choose New world to use a different modpack. Saved worlds keep their original mods.")
				}
			}
			return p, writeValheim(filepath.Join(dir, "profile.json"), p)
		}
		if action == "restore" {
			return valheimRestore(home, req)
		}
		if source := valheimSavedWorld(dir); source != "" {
			out, err := valheimBackup(home, dir, p.ID, source)
			if err == nil && interruptedSession(dir) {
				err = os.WriteFile(out+unsureSuffix, []byte("1"), 0600)
			}
			return out, err
		}
		return nil, errors.New("No saved Valheim world found. Start the server and save it first.")
	}
	if valheimExecutable() == "" {
		return nil, errors.New("Install Valheim Dedicated Server in Steam, then refresh.")
	}
	if err := checkValheimPassword(req); err != nil {
		return nil, err
	}
	lock, err := valheimLock(root)
	if err != nil {
		return nil, errors.New("Stop the current Valheim server first.")
	}
	lock.Close()
	exe, err := os.Executable()
	if err != nil {
		return nil, err
	}
	input, _ := json.Marshal(req)
	cmd := exec.Command(exe, "--valheim-worker")
	cmd.Stdin = strings.NewReader(string(input))
	cmd.SysProcAttr = &syscall.SysProcAttr{CreationFlags: 0x10, HideWindow: true}
	if err := startListening(cmd.Start); err != nil {
		return nil, err
	}
	go cmd.Wait()
	return p, nil
}

func checkValheimPassword(req valheimRequest) error {
	pass := req.Password
	if pass == "" && req.Profile.Network == "lan" {
		return nil
	}
	if len(pass) < 5 || len(pass) > 64 || strings.ContainsAny(pass, "\x00\r\n") || strings.Contains(strings.ToLower(req.Profile.Name), strings.ToLower(pass)) || strings.Contains("harbor", strings.ToLower(pass)) || strings.HasPrefix(pass, "-") {
		return errors.New("Choose a dedicated password of 5–64 characters that is not part of the server name.")
	}
	return nil
}

func valheimArgs(dir string, req valheimRequest, port int) []string {
	args := []string{"-nographics", "-batchmode", "-name", req.Profile.Name, "-port", strconv.Itoa(port), "-world", "Harbor", "-savedir", dir, "-public", "0", "-logFile", "-"}
	if req.Profile.Preset != "" {
		args = append(args, "-preset", req.Profile.Preset)
	}
	if req.Profile.SaveInterval != 0 {
		args = append(args, "-saveinterval", strconv.Itoa(req.Profile.SaveInterval))
	}
	if req.Profile.AutoBackups != 0 {
		args = append(args, "-backups", strconv.Itoa(req.Profile.AutoBackups))
	}
	if req.Password != "" {
		args = append(args, "-password", req.Password)
	}
	if req.Profile.Network == "crossplay" {
		args = append(args, "-crossplay")
	}
	return args
}

func valheimPort() int {
	for port := 2456; port < 2496; port += 2 {
		first, e := net.ListenUDP("udp4", &net.UDPAddr{Port: port})
		if e != nil {
			continue
		}
		second, e := net.ListenUDP("udp4", &net.UDPAddr{Port: port + 1})
		first.Close()
		if e == nil {
			second.Close()
			return port
		}
	}
	return 0
}

// A dedicated console lets us send Ctrl+C to this server only.
func valheimWorker() bool {
	if len(os.Args) != 2 || os.Args[1] != "--valheim-worker" {
		return false
	}
	home, err := preflight.Home()
	if err != nil {
		return true
	}
	root := filepath.Join(home, "Valheim")
	var req valheimRequest
	if json.NewDecoder(os.Stdin).Decode(&req) != nil || !validValheim(req.Profile) || checkValheimPassword(req) != nil {
		return true
	}
	lock, err := valheimLock(root)
	if err != nil {
		return true
	}
	defer lock.Close()
	vhCleanStages(root, lock)
	sessionID := rand.Text()
	var started int64
	var lastJoin string
	status := func(message, join string) {
		if message == "Running" && join != "" {
			if lastJoin != "" && lastJoin != join {
				sessionID = rand.Text()
			}
			lastJoin = join
		}
		if message == "Running" && started == 0 {
			started = time.Now().UnixMilli()
		}
		writeValheim(filepath.Join(root, "status.json"), valheimState{Name: req.Profile.Name, Status: message, Join: join, Session: sessionID, ID: req.Profile.ID, Started: started, ModPack: req.Profile.ModPack})
	}
	kernel := syscall.NewLazyDLL("kernel32.dll")
	// A GUI subsystem executable may start without a console. Allocate one
	// before launching the server so the stop signal can reach it.
	console, _, _ := kernel.NewProc("GetConsoleWindow").Call()
	if console == 0 {
		allocated, _, _ := kernel.NewProc("AllocConsole").Call()
		if allocated == 0 {
			status("Could not create the private Valheim session.", "")
			return true
		}
		defer kernel.NewProc("FreeConsole").Call()
	}
	// Outlive the stop signal until the server has saved, and never pass on
	// an inherited setting that would make the server ignore it.
	if !keepOnCtrlC() {
		status("Could not create the private Valheim session.", "")
		return true
	}
	ignoreCtrlC(false)
	os.Remove(filepath.Join(root, "stop"))
	status("Starting…", "")
	network, err := preflight.Load(home)
	if err != nil || preflight.ValidateNetwork(network.Network) != nil {
		status("Could not verify your network. Open Network settings.", "")
		return true
	}
	port := valheimPort()
	if port == 0 {
		status("Could not find free Valheim ports.", "")
		return true
	}
	dir := filepath.Join(root, req.Profile.ID)
	stop := filepath.Join(root, "stop")
	path := valheimExecutable()
	saved, e := valheimReadProfile(dir, req.Profile.ID)
	if e != nil || saved != req.Profile || path == "" {
		status("Could not confirm the saved world. Refresh and try again.", "")
		return true
	}
	if req.Profile.ModPack != "" {
		if !req.TrustMods {
			status("Could not verify mod approval.", "")
			return true
		}
		stage, e := valheimStage(root, filepath.Dir(path), req.Profile.ModPack)
		if e != nil {
			status("Could not prepare the selected mods. "+e.Error(), "")
			return true
		}
		path = filepath.Join(stage, "valheim_server.exe")
		if preflight.ValidateNetwork(network.Network) != nil {
			status("Could not verify the network after preparing mods. Check Network settings.", "")
			return true
		}
		if _, e = os.Stat(stop); e == nil {
			status("Stopped", "")
			return true
		}
	}
	if valheimAutoBackup(home, dir, req.Profile.ID, "start") != nil {
		status("Could not back up this world, so it was not started. Check free disk space.", "")
		return true
	}
	cmd := exec.Command(path, valheimArgs(dir, req, port)...)
	cmd.Dir = filepath.Dir(path)
	cmd.Env = append(os.Environ(), "SteamAppId=892970")
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true}
	stdout, err := cmd.StdoutPipe()
	cmd.Stderr = cmd.Stdout
	if err == nil {
		interrupted := interruptedSession(dir)
		openSession(dir)
		if err = startWithWorldLock(cmd, lock); err != nil && !interrupted {
			closeSession(dir) // It never ran, so nothing was interrupted.
		}
	}
	if err != nil {
		status("Could not start Valheim Dedicated Server. Verify its Steam installation.", "")
		return true
	}
	interrupt := make(chan os.Signal, 1)
	signal.Notify(interrupt, os.Interrupt)
	defer signal.Stop(interrupt)
	joins := make(chan string, 1)
	done := make(chan error, 1)
	go func() {
		scanner := bufio.NewScanner(stdout)
		scanner.Buffer(make([]byte, 4096), 1024*1024)
		for scanner.Scan() {
			line := strings.TrimSpace(scanner.Text())
			join := ""
			if req.Profile.Network == "lan" && strings.HasSuffix(strings.ToLower(line), "game server connected") {
				join = fmt.Sprintf("%s:%d", network.Network.Address, port)
			}
			if m := vhCode.FindStringSubmatch(line); m != nil && req.Profile.Network == "crossplay" {
				join = "Join code " + m[1]
			}
			if join != "" {
				select {
				case joins <- join:
				default:
				}
			}
		}
		done <- cmd.Wait()
	}()
	poll := time.NewTicker(time.Second)
	defer poll.Stop()
	var deadline time.Time
	stopping := false
	for {
		select {
		case join := <-joins:
			if !stopping {
				status("Running", join)
				if deadline.IsZero() && req.Profile.Hours > 0 {
					deadline = time.Now().Add(time.Duration(req.Profile.Hours) * time.Hour)
				}
			}
		case <-poll.C:
			_, err := os.Stat(stop)
			if !stopping && (err == nil || (!deadline.IsZero() && time.Now().After(deadline))) {
				sent, _, _ := kernel.NewProc("GenerateConsoleCtrlEvent").Call(0, 0)
				if sent != 0 {
					status("Saving and stopping…", "")
					stopping = true
				} else {
					status("Could not send the stop request. Check the server process.", "")
				}
			}
		case err := <-done:
			// Remove the private engine while the status still says saving.
			// Stopped enables backups and a new launch immediately in the UI.
			if req.Profile.ModPack != "" {
				vhCleanStages(root, lock)
			}
			if err != nil && !stopping {
				status("Could not run Valheim. Check Steam and this world’s settings.", "")
				return true
			}
			kind := "auto"
			if err == nil {
				closeSession(dir)
			} else {
				kind = "start" // It may not have saved everything. Do not count this as a good copy.
			}
			if valheimAutoBackup(home, dir, req.Profile.ID, kind) != nil {
				status("Stopped. The automatic backup failed. Check free disk space.", "")
			} else {
				status("Stopped", "")
			}
			return true
		}
	}
}
