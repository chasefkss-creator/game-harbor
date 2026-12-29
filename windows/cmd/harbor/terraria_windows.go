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
	"syscall"
	"time"
	"unsafe"

	"gameharbor/windows/internal/preflight"
	"gameharbor/windows/internal/social"
	"golang.org/x/sys/windows"
)

type terrariaProfile struct {
	ID, Name                  string
	Size, Difficulty, Players int
}
type terrariaRequest struct {
	Profile  terrariaProfile
	Password string
}
type terrariaState struct {
	ID, Status, Name, Address string
	Active, Ready, Stopping   bool
}
type terrariaSession struct {
	terrariaState
	stdin     io.WriteCloser
	done      chan struct{}
	session   string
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
	return idRE.MatchString(p.ID) && vhName.MatchString(p.Name) && p.Size >= 1 && p.Size <= 3 && p.Difficulty >= 0 && p.Difficulty <= 3 && p.Players >= 1 && p.Players <= 16
}
func terrariaConfig(r terrariaRequest, dir string, port int) (string, error) {
	p := r.Profile
	if !p.valid() || port < 7777 || port >= 7877 || strings.ContainsAny(dir, "\r\n\x00=") {
		return "", errors.New("Check your Terraria world settings and local folder.")
	}
	if !terrariaPassword.MatchString(r.Password) {
		return "", errors.New("Use 8 to 32 letters, numbers or _ ! @ . $ % + - for the password.")
	}
	return fmt.Sprintf("world=%s\r\nworldname=%s\r\nautocreate=%d\r\ndifficulty=%d\r\nmaxplayers=%d\r\nport=%d\r\npassword=%s\r\nupnp=0\r\nsecure=1\r\nbanlist=%s\r\n", filepath.Join(dir, "harbor.wld"), p.Name, p.Size, p.Difficulty, p.Players, port, r.Password, filepath.Join(dir, "banlist.txt")), nil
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
		return map[string]any{"profiles": items, "installed": terrariaInstall(steamApps()) != "", "state": s.terrariaState}, nil
	case "status":
		return s.terrariaState, nil
	case "save", "stop":
		if err := s.control(action); err != nil {
			return nil, err
		}
		return s.terrariaState, nil
	case "start":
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
	cfg, err := preflight.Load(a.home)
	if err != nil || preflight.ValidateNetwork(cfg.Network) != nil {
		return nil, errors.New("Choose your current home network first.")
	}
	exe := terrariaInstall(steamApps())
	if exe == "" {
		return nil, errors.New("Install or verify Terraria in Steam, then refresh.")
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
	port, err := terrariaPort(preflight.CheckPort)
	if err != nil {
		return nil, err
	}
	conf, err := terrariaConfig(r, dir, port)
	if err != nil {
		return nil, err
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
	if fresh {
		if err := os.Mkdir(dir, 0700); err != nil {
			return nil, err
		}
	} else {
		saved, ok := terraProfile(dir)
		if !ok || saved.Name != p.Name || saved.Size != p.Size || saved.Difficulty != p.Difficulty {
			return nil, errors.New("Refresh and choose an existing world.")
		}
	}
	files, err := os.ReadDir(dir)
	if err != nil {
		return nil, err
	}
	for _, file := range files {
		if !directPath(filepath.Join(dir, file.Name())) || file.Type()&os.ModeSymlink != 0 {
			return nil, errors.New("Remove links from the Terraria world folder first.")
		}
	}
	if err := writeValheim(filepath.Join(dir, "profile.json"), *p); err != nil {
		return nil, err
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
	cmd.Dir = filepath.Dir(exe)
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true, CreationFlags: windows.CREATE_NEW_CONSOLE}
	stdin, err := cmd.StdinPipe()
	if err != nil {
		return nil, err
	}
	if err := startWithWorldLock(cmd, lock); err != nil {
		stdin.Close()
		return nil, err
	}
	started = true
	if err := recordProcess(record, cmd.Process.Pid); err != nil {
		os.Remove(record)
	}
	*s = terrariaSession{terrariaState: terrariaState{Active: true, ID: p.ID, Name: p.Name, Status: "Starting. New worlds may take several minutes."}, stdin: stdin, done: make(chan struct{}), session: hex.EncodeToString(nonce[16:]), pid: cmd.Process.Pid, ip: ip, port: port}
	go superviseTerraria(cmd, file.Name(), lock)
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
		if _, err := io.WriteString(s.stdin, "save\r\n"); err != nil {
			return err
		}
		s.Status = "Running. Save requested."
	case "stop":
		// Terraria's exit command saves the world before shutting down.
		if _, err := io.WriteString(s.stdin, "exit\r\n"); err != nil {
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

func superviseTerraria(cmd *exec.Cmd, config string, lock *os.File) {
	finished := make(chan error, 1)
	go func() { finished <- cmd.Wait() }()
	tick := time.NewTicker(time.Second)
	defer tick.Stop()
	for {
		select {
		case err := <-finished:
			terra.Lock()
			os.Remove(config)
			lock.Close()
			s := &terra.current
			status := "Server exited unexpectedly. Verify Terraria in Steam and try again."
			if s.Stopping && err == nil {
				status = "Stopped."
			}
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
	return social.Room{Game: "Terraria", Address: s.Address, Session: s.session}, true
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
