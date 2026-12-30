package main

import (
	"crypto/rand"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/netip"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"sync"

	"time"
	"unsafe"

	"gameharbor/windows/internal/preflight"
	"gameharbor/windows/internal/social"
	"golang.org/x/sys/windows"
)

type terrariaProfile struct {
	ID, Name                  string
	Size, Difficulty, Players int
	Seed, Message, Mods       string
	Modded                    bool
	PendingCreation           bool `json:",omitempty"`
}
type terrariaRequest struct {
	Profile                    terrariaProfile
	Password, Backup, CopyName string
}
type terrariaState struct {
	ID, Status, Name, Address string
	Active, Ready, Stopping   bool
}
type terrariaSession struct {
	terrariaState

	done      chan struct{}
	session   string
	program   string
	pid, port int
	ip        netip.Addr
}

var terra struct {
	sync.Mutex
	current terrariaSession
}

func terrariaInstall(apps string) string {
	if !fixedDisk(apps) || !directPath(apps) {
		return ""
	}
	libs := []string{apps}
	data, _ := os.ReadFile(filepath.Join(apps, "libraryfolders.vdf"))
	for _, m := range regexp.MustCompile(`(?im)^\s*"path"\s+"([^"]+)"`).FindAllStringSubmatch(string(data), -1) {
		libs = append(libs, filepath.Join(filepath.Clean(m[1]), "steamapps"))
	}
	for _, lib := range libs {
		manifest := filepath.Join(lib, "appmanifest_105600.acf")
		exe := filepath.Join(lib, "common", "Terraria", "TerrariaServer.exe")
		if !fixedDisk(lib) || !directPath(manifest) || !regularFile(manifest) || !directPath(exe) || !regularFile(exe) {
			continue
		}
		raw, err := os.ReadFile(manifest)
		if err == nil && regexp.MustCompile(`(?im)^\s*"appid"\s+"105600"\s*$`).Match(raw) &&
			regexp.MustCompile(`(?im)^\s*"installdir"\s+"Terraria"\s*$`).Match(raw) &&
			regexp.MustCompile(`(?im)^\s*"StateFlags"\s+"4"\s*$`).Match(raw) {
			return exe
		}
	}
	return ""
}

func terrariaPort(check func(netip.Addr, int) error) (int, error) {
	for p := 7777; p < 7877; p++ {
		if check(netip.IPv4Unspecified(), p) == nil {
			return p, nil
		}
	}
	return 0, errors.New("No free Terraria port found. Close unused servers and try again.")
}

// Verify the listener's owner rather than connecting to a possibly unrelated process.
var terraTCP = windows.NewLazySystemDLL("iphlpapi.dll").NewProc("GetExtendedTcpTable")

func terrariaListening(pid, port int, ip netip.Addr) bool {
	size := uint32(16384)
	for attempt := 0; attempt < 3 && size >= 4 && size <= 16<<20; attempt++ {
		buf := make([]byte, size)
		// TCP_TABLE_OWNER_PID_LISTENER = 3. Each IPv4 row has six DWORDs.
		rc, _, _ := terraTCP.Call(uintptr(unsafe.Pointer(&buf[0])), uintptr(unsafe.Pointer(&size)), 0, windows.AF_INET, 3, 0)
		if rc == uintptr(windows.ERROR_INSUFFICIENT_BUFFER) {
			continue
		}
		if rc != 0 {
			return false
		}
		n := int(binary.LittleEndian.Uint32(buf))
		for row := buf[4:]; n > 0 && len(row) >= 24; row = row[24:] {
			n--
			addr := netip.AddrFrom4([4]byte(row[4:8]))
			if (addr == ip || addr.IsUnspecified()) && int(binary.BigEndian.Uint16(row[8:])) == port && int(binary.LittleEndian.Uint32(row[20:])) == pid {
				return true
			}
		}
		return false
	}
	return false
}

var terrariaPassword = regexp.MustCompile(`^[a-zA-Z0-9_!@.$%+-]{8,32}$`)

func (p terrariaProfile) valid() bool {
	return idRE.MatchString(p.ID) && vhName.MatchString(p.Name) && p.Size >= 1 && p.Size <= 3 && p.Difficulty >= 0 && p.Difficulty <= 3 && p.Players >= 1 && p.Players <= 16 && terraSeed.MatchString(p.Seed) && terraMessage.MatchString(p.Message) && validTerraMods(p.Mods) && (p.Modded || p.Mods == "")
}
func terrariaConfig(r terrariaRequest, dir string, port int) (string, error) {
	p := r.Profile
	if p.Modded || !p.valid() || port < 7777 || port >= 7877 || strings.ContainsAny(dir, "\r\n\x00=") {
		return "", errors.New("Check your Terraria world settings and local folder.")
	}
	if !terrariaPassword.MatchString(r.Password) {
		return "", errors.New("Use 8 to 32 letters, numbers or _ ! @ . $ % + - for the password.")
	}
	extra := ""
	if p.PendingCreation {
		extra += fmt.Sprintf("worldname=%s\r\nautocreate=%d\r\ndifficulty=%d\r\n", p.Name, p.Size, p.Difficulty)
		if p.Seed != "" {
			extra += "seed=" + p.Seed + "\r\n"
		}
	} else if !terraWorldFile(filepath.Join(dir, "harbor.wld")) {
		return "", errors.New("This save is missing or unreadable. Restore a backup or choose New world.")
	}
	if p.Message != "" {
		extra += "motd=" + p.Message + "\r\n"
	}
	return extra + fmt.Sprintf("world=%s\r\nmaxplayers=%d\r\nport=%d\r\npassword=%s\r\nupnp=0\r\nsecure=1\r\nbanlist=%s\r\n", filepath.Join(dir, "harbor.wld"), p.Players, port, r.Password, filepath.Join(dir, "banlist.txt")), nil
}

func terraProfile(dir string) (terrariaProfile, bool) {
	var p terrariaProfile
	file := filepath.Join(dir, "profile.json")
	if !directPath(file) || !regularFile(file) {
		return p, false
	}
	data, err := os.ReadFile(file)
	ok := err == nil && json.Unmarshal(data, &p) == nil && p.ID == filepath.Base(dir) && p.valid()
	return p, ok
}

func (a *app) terraExecutable() string {
	exe := terrariaInstall(steamApps())
	if exe != "" && terrariaPrerequisites(exe) == nil {
		return exe
	}
	if managed := installedTerraria(a.home); managed != "" {
		return managed
	}
	return exe
}

func (a *app) terraria(action, payload string) (any, error) {
	terra.Lock()
	defer terra.Unlock()
	s := &terra.current
	root := filepath.Join(a.home, "Terraria")
	switch action {
	case "list":
		items := []terrariaProfile{}
		dirs, err := os.ReadDir(root)
		if err != nil && !os.IsNotExist(err) {
			return nil, err
		}
		for _, d := range dirs {
			if d.IsDir() && idRE.MatchString(d.Name()) {
				if p, ok := terraProfile(filepath.Join(root, d.Name())); ok {
					items = append(items, p)
				}
			}
		}
		exe := a.terraExecutable()
		var missing string
		if exe != "" {
			if err := terrariaPrerequisites(exe); err != nil {
				missing = err.Error()
			}
		}
		return map[string]any{"profiles": items, "installed": exe != "", "missingRuntime": missing, "state": s.terrariaState}, nil
	case "modpage":
		var item struct{ ID string }
		if json.Unmarshal([]byte(payload), &item) != nil || !terraWorkshop.MatchString(item.ID) {
			return nil, errInvalid
		}
		return nil, a.open("https://steamcommunity.com/sharedfiles/filedetails/?id=" + item.ID)
	case "modloader":
		return nil, a.open("https://store.steampowered.com/app/1281930/tModLoader/")
	case "workshop":
		return terraWorkshopFiles(steamApps()), nil
	case "details":
		var req terrariaRequest
		if json.Unmarshal([]byte(payload), &req) != nil || !idRE.MatchString(req.Profile.ID) {
			return nil, errInvalid
		}
		dir := filepath.Join(root, req.Profile.ID)
		if _, ok := terraProfile(dir); !ok {
			return nil, errInvalid
		}
		return map[string]any{"generated": terraWorldFile(filepath.Join(dir, "harbor.wld")), "backups": terraBackups(dir)}, nil
	case "status":
		return s.terrariaState, nil
	case "save", "stop":
		if err := s.control(action); err != nil {
			return nil, err
		}
		return s.terrariaState, nil
	case "start", "profile", "backup", "restore":
	default:
		return nil, errors.New("Unknown Terraria action.")
	}
	if s.Active {
		return nil, errors.New("Stop the current Terraria server first.")
	}
	var r terrariaRequest
	if json.Unmarshal([]byte(payload), &r) != nil {
		return nil, errInvalid
	}
	var nonce [32]byte
	if _, err := rand.Read(nonce[:]); err != nil {
		return nil, err
	}
	p := &r.Profile
	fresh := p.ID == ""
	if fresh {
		p.ID = hex.EncodeToString(nonce[:16])
	}
	p.Name = strings.TrimSpace(p.Name)
	if !p.valid() {
		return nil, errors.New("Check settings and use a world name of 1 to 40 letters, numbers or spaces.")
	}
	dir := filepath.Join(root, p.ID)
	var conf, exe string
	var port int
	var cfg preflight.Settings
	var err error
	if action == "start" {
		if p.Modded {
			return nil, errors.New("Use tModLoader Host & Play for this mod list. Vanilla Terraria cannot load mods.")
		}
		cfg, err = preflight.Load(a.home)
		if err != nil || preflight.ValidateNetwork(cfg.Network) != nil {
			return nil, errors.New("Choose your current home network first.")
		}
		exe = a.terraExecutable()
		if exe == "" {
			return nil, errors.New("Get the dedicated server or install Terraria in Steam, then refresh.")
		}
		if err = terrariaPrerequisites(exe); err != nil {
			return nil, err
		}
		port, err = terrariaPort(preflight.CheckPort)
		if err != nil {
			return nil, err
		}
		if !terrariaPassword.MatchString(r.Password) {
			return nil, errors.New("Use 8 to 32 letters, numbers or _ ! @ . $ % + - for the password.")
		}
	}
	if !fixedDisk(root) || !directPath(a.home) {
		return nil, errors.New("Use a local Game Harbor folder.")
	}
	if err := os.Mkdir(root, 0700); (err != nil && !os.IsExist(err)) || !directPath(root) {
		return nil, errors.New("Could not open the Terraria folder.")
	}
	lock, err := valheimLock(root)
	if err != nil {
		return nil, errors.New("Another Game Harbor window is hosting Terraria.")
	}
	started := false
	defer func() {
		if !started {
			lock.Close()
		}
	}()
	record := filepath.Join(root, "server.json")
	if recordedProcessRunning(record) {
		return nil, errStillRunning
	}
	if action == "backup" || action == "restore" {
		saved, ok := terraProfile(dir)
		if fresh || !ok || saved.Modded {
			return nil, errInvalid
		}
		if action == "backup" {
			err := backupTerraWorld(dir, "manual")
			if made := terraBackups(dir); err == nil && interruptedSession(dir) && len(made) > 0 {
				err = os.WriteFile(filepath.Join(dir, "snapshots", made[0]+unsureSuffix), []byte("1"), 0600)
			}
			return saved, err
		}
		saved.PendingCreation = false
		saved.Name = strings.TrimSpace(r.CopyName)
		saved.ID = hex.EncodeToString(nonce[:16])
		if !saved.valid() || saved.Name == p.Name || !terraSnapshot.MatchString(r.Backup) {
			return nil, errors.New("Choose a backup and give the restored copy a new name.")
		}
		target := filepath.Join(root, saved.ID)
		if err := os.Mkdir(target, 0700); err != nil {
			return nil, err
		}
		err := copyTerraWorld(filepath.Join(dir, "snapshots", r.Backup), target, "restore")
		if err == nil {
			err = writeValheim(filepath.Join(target, "profile.json"), saved)
		}
		if err != nil {
			os.Remove(filepath.Join(target, "harbor.wld"))
			os.Remove(target)
			return nil, err
		}
		return saved, nil
	}
	// Only a newly saved draft may generate terrain. Never trust a flag from the UI.
	p.PendingCreation = fresh && !p.Modded
	if fresh {
		if err := os.Mkdir(dir, 0700); err != nil {
			return nil, err
		}
	} else {
		saved, ok := terraProfile(dir)
		p.PendingCreation = saved.PendingCreation
		if !ok || saved.Name != p.Name || saved.Size != p.Size || saved.Difficulty != p.Difficulty || saved.Seed != p.Seed || saved.Modded != p.Modded {
			return nil, errors.New("Refresh and choose an existing world.")
		}
	}
	files, err := os.ReadDir(dir)
	if err != nil {
		return nil, err
	}
	for _, file := range files {
		if file.Name() != "profile.json" {
			p.PendingCreation = false
		}
		if !directPath(filepath.Join(dir, file.Name())) || file.Type()&os.ModeSymlink != 0 {
			return nil, errors.New("Remove links from the Terraria world folder first.")
		}
	}
	if action == "start" {
		conf, err = terrariaConfig(r, dir, port)
		if err != nil {
			return nil, err
		}
		// Consume the one-time creation permission before the engine can write its first save.
		p.PendingCreation = false
		if _, e := os.Lstat(filepath.Join(dir, "harbor.wld")); e == nil {
			if err := backupTerraWorld(dir, "start"); err != nil {
				return nil, err
			}
		} else if !os.IsNotExist(e) {
			return nil, e
		}
	}
	if err := writeValheim(filepath.Join(dir, "profile.json"), *p); err != nil {
		return nil, err
	}
	if action == "profile" {
		return *p, nil
	}
	// Keep the password off the process command line and out of saved profiles.
	file, err := os.CreateTemp(root, "launch-*.txt")
	if err != nil {
		return nil, err
	}
	defer func() {
		if !started {
			os.Remove(file.Name())
		}
	}()
	_, err = io.WriteString(file, conf)
	closeErr := file.Close()
	if err != nil {
		return nil, err
	}
	if closeErr != nil {
		return nil, closeErr
	}
	ip := cfg.Network.Address
	cmd := exec.Command(exe, "-config", file.Name(), "-ip", ip.String(), "-noupnp", "-savedirectory", dir)
	// Keep logs and runtime files separate from the verified server binaries.
	cwd, err := os.MkdirTemp(root, ".run-")
	if err != nil {
		return nil, err
	}
	defer func() {
		if !started {
			os.Remove(cwd)
		}
	}()
	cmd.Dir = cwd
	proc, err := terraStart(cmd, lock)
	if err != nil {
		return nil, err
	}
	started = true
	openSession(dir)
	if err := recordProcess(record, proc.Pid); err != nil {
		os.Remove(record)
	}
	*s = terrariaSession{terrariaState: terrariaState{Active: true, ID: p.ID, Name: p.Name, Status: "Starting. New worlds may take several minutes."}, done: make(chan struct{}), session: hex.EncodeToString(nonce[16:]), pid: proc.Pid, ip: ip, port: port, program: cmd.Path}
	go superviseTerraria(proc, dir, cwd, file.Name(), lock)
	return s.terrariaState, nil
}

func (s *terrariaSession) control(action string) error {
	if !s.Active || s.Stopping {
		return errors.New("No active Terraria server to control.")
	}
	switch action {
	case "save":
		if !s.Ready {
			return errors.New("Wait for Terraria to start.")
		}
		if err := terraCommand(s.pid, "save"); err != nil {
			return err
		}
		s.Status = "Running. Save requested."
	case "stop":
		// Terraria's exit command saves the world before shutting down.
		if err := terraCommand(s.pid, "exit"); err != nil {
			return err
		}
		s.Ready = false
		s.Stopping = true
		s.Status = "Saving and stopping..."
		s.Address = ""
	default:
		return errInvalid
	}
	return nil
}

func superviseTerraria(proc *os.Process, dir, cwd, config string, lock *os.File) {
	finished := make(chan error, 1)
	go func() {
		state, err := proc.Wait()
		if err == nil && !state.Success() {
			err = errors.New("Terraria exited with an error.")
		}
		finished <- err
	}()
	tick := time.NewTicker(time.Second)
	defer tick.Stop()
	for {
		select {
		case err := <-finished:
			if strings.HasPrefix(filepath.Base(cwd), ".run-") {
				os.Remove(cwd)
			}
			terra.Lock()
			os.Remove(config)
			s := &terra.current
			status := "Server exited unexpectedly. Check Terraria and its Windows runtime dependencies."
			if s.Stopping && err == nil {
				closeSession(dir)
				status = "Stopped."
				if terraWorldFile(filepath.Join(dir, "harbor.wld")) {
					status = "Stopped. World backed up."
					if backupTerraWorld(dir, "auto") != nil {
						status = "Stopped. World saved, but the backup failed. Check free disk space."
					}
				}
			}
			lock.Close()
			close(s.done)
			*s = terrariaSession{terrariaState: terrariaState{Status: status}}
			terra.Unlock()
			return
		case <-tick.C:
			terra.Lock()
			s := &terra.current
			if !s.Stopping {
				listening := terrariaListening(s.pid, s.port, s.ip)
				if listening && !s.Ready {
					os.Remove(config)
					s.Ready = true
					s.Status = "Running"
					s.Address = netip.AddrPortFrom(s.ip, uint16(s.port)).String()
				} else if !listening && s.Ready {
					s.Ready = false
					s.Status = "Waiting for Terraria to listen again."
					s.Address = ""
				}
			}
			terra.Unlock()
		}
	}
}

func (a *app) terrariaRoom() (social.Room, bool) {
	terra.Lock()
	defer terra.Unlock()
	s := &terra.current
	if !s.Ready || !terrariaListening(s.pid, s.port, s.ip) {
		return social.Room{}, false
	}
	return social.Room{Game: "Terraria", World: s.Name, Pack: "Vanilla", Address: s.Address, Session: s.session}, true
}

func (a *app) stopTerraria() {
	terra.Lock()
	s := &terra.current
	done := s.done
	if s.Active && !s.Stopping {
		_ = s.control("stop")
	}
	terra.Unlock()
	if done != nil {
		select {
		case <-done:
		case <-time.After(45 * time.Second):
		}
	}
}
