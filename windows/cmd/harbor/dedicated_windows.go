package main

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"gameharbor/windows/internal/preflight"
	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/registry"
	"io"
	"io/fs"
	"math"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"
)

type DedicatedGame string

const (
	Zomboid  DedicatedGame = "zomboid"
	Palworld DedicatedGame = "palworld"
)

var (
	workshopID = regexp.MustCompile(`^[1-9][0-9]{0,18}$`)
	modName    = regexp.MustCompile(`^[\pL\pN_ .,'()!+&@#\[\]-]{1,100}$`)
)

func validModName(name string) bool {
	return name != "." && name != ".." && modName.MatchString(name)
}

type DedicatedMod struct {
	Workshop, ID, Map string
}

type HostRoom struct {
	sessionPassword                            string // Per launch. Never load from or save to a profile.
	port                                       int    // Runtime only, always chosen on the hosting PC.
	recovery                                   string // One launch only. Never persist a recovery decision in a profile.
	ID, Name, Password, Admin, Preset, Network string
	Game                                       DedicatedGame
	Hours                                      int
	Settings                                   map[string]float64
	Mods                                       []DedicatedMod
	Resume                                     bool
}

func (room HostRoom) gamePort() int {
	if room.port != 0 {
		return room.port
	}
	if room.Game == Zomboid {
		return 16261
	}
	return 8211
}

// Probe gameplay and its companion port together. Zomboid uses a second
// gameplay port. PalServer binds a Steam query socket even in a private
// game, and sharing its default with another game can prevent startup.
// The game takes ownership on launch. Publish only after readiness.
func availableGamePort(game DedicatedGame, listen func(string, *net.UDPAddr) (*net.UDPConn, error)) (int, error) {
	first := (HostRoom{Game: game}).gamePort()
	const count = 2
	stride := 1
	if game == Zomboid {
		stride = 2
	}
	for port := first; port+count <= first+40; port += stride {
		var sockets []*net.UDPConn
		for n := 0; n < count; n++ {
			c, err := listen("udp4", &net.UDPAddr{Port: port + n})
			if err != nil {
				break
			}
			sockets = append(sockets, c)
		}
		for _, c := range sockets {
			c.Close()
		}
		if len(sockets) == count {
			return port, nil
		}
	}
	return 0, fmt.Errorf("No free UDP ports in %d–%d. Stop another server and try again.", first, first+39)
}

var adminCode = regexp.MustCompile("^[a-f0-9]{28}$")

// Valid restricts incoming plans to the options the local game adapters handle.
func (room HostRoom) Valid() bool {
	if !idRE.MatchString(room.ID) || !serverName.MatchString(room.Name) || strings.TrimSpace(room.Name) != room.Name ||
		room.Network != "lan" || room.Password != "" || !adminCode.MatchString(room.Admin) ||
		(room.Hours != 0 && room.Hours != 1 && room.Hours != 2 && room.Hours != 4) ||
		(room.Preset != "standard" && room.Preset != "relaxed" && room.Preset != "hard") {
		return false
	}
	within := func(key string, min, max float64, whole bool) bool {
		x, ok := room.Settings[key]
		return ok && x >= min && x <= max && (!whole || x == math.Trunc(x))
	}
	for key := range room.Settings {
		if key == "players" || key == "xp" {
			continue
		}
		switch room.Game {
		case Zomboid:
			switch key {
			case "zombies", "day":
			case "pvp", "pauseEmpty", "starterKit", "multiHit":
				if !within(key, 0, 1, true) {
					return false
				}
			case "saveMinutes":
				if !within(key, 1, 60, true) {
					return false
				}
			case "startMonth":
				if !within(key, 1, 12, true) {
					return false
				}
			default:
				return false
			}
		case Palworld:
			switch key {
			case "capture", "resources":
			case "daySpeed", "nightSpeed", "spawn":
				if !within(key, 0.1, 3, false) {
					return false
				}
			case "deterioration":
				if !within(key, 0, 5, false) {
					return false
				}
			case "raids":
				if !within(key, 0, 1, true) {
					return false
				}
			case "bases":
				if !within(key, 1, 10, true) {
					return false
				}
			default:
				return false
			}
		}
	}
	if !within("players", 1, 32, true) || !within("xp", 0.1, 10, false) {
		return false
	}
	switch room.Game {
	case Palworld:
		return len(room.Mods) == 0 && within("resources", 0.1, 5, false) && within("capture", 0.1, 10, false)
	case Zomboid:
		if len(room.Mods) > 100 || !within("zombies", 0, 4, false) || !within("day", 1, 24, true) {
			return false
		}
		ids := map[string]string{}
		for _, mod := range room.Mods {
			if !workshopID.MatchString(mod.Workshop) || !validModName(mod.ID) || (mod.Map != "" && !validModName(mod.Map)) {
				return false
			}
			if old, ok := ids[mod.ID]; ok && old != mod.Workshop {
				return false
			}
			ids[mod.ID] = mod.Workshop
		}
		return true
	}
	return false
}

var errServerTemplate = errors.New("Unexpected server defaults. Verify the dedicated server files in Steam.")

func setting(n float64) string { return strconv.FormatFloat(n, 'f', -1, 64) }

func writeOptions(file string, body string) error {
	if err := os.MkdirAll(filepath.Dir(file), 0700); err != nil {
		return err
	}
	return os.WriteFile(file, []byte(body), 0600)
}

func zomboidConfig(engine, world string, room HostRoom) error {
	name := map[string]string{"standard": "Apocalypse", "relaxed": "Rising", "hard": "Extinction"}[room.Preset]
	template, err := os.ReadFile(filepath.Join(engine, "media/lua/shared/Sandbox", name+".lua"))
	if err != nil {
		return errServerTemplate
	}
	doc := strings.TrimPrefix(string(template), "\ufeff")
	header := regexp.MustCompile(`^\s*return\s*\{`)
	if !header.MatchString(doc) {
		return errServerTemplate
	}
	doc = header.ReplaceAllString(doc, "SandboxVars = {")
	day, zombies := room.Settings["day"], room.Settings["zombies"]
	// Build 42 includes 90 minutes between the one-hour and two-hour entries.
	day += 2
	if day > 3 {
		day++
	}
	density := 1
	for _, threshold := range []float64{2.5, 1.6, 1.2, .65, .15} {
		if zombies < threshold {
			density++
		}
	}
	for field, value := range map[string]float64{
		"DayLength": day, "Global": room.Settings["xp"], "PopulationMultiplier": zombies, "Zombies": float64(density),
	} {
		pattern := regexp.MustCompile(`(?m)^([ \t]*` + field + `\s*=\s*)[^,\r\n]+`)
		if len(pattern.FindAllStringIndex(doc, 2)) != 1 {
			return errServerTemplate
		}
		doc = pattern.ReplaceAllString(doc, "${1}"+setting(value))
	}
	for key, field := range map[string]string{"starterKit": "StarterKit", "multiHit": "MultiHitZombies", "startMonth": "StartMonth"} {
		if v, ok := room.Settings[key]; ok {
			pattern := regexp.MustCompile("(?m)^([ \\t]*" + field + "\\s*=\\s*)[^,\\r\\n]+")
			if len(pattern.FindAllStringIndex(doc, 2)) != 1 {
				return errServerTemplate
			}
			value := setting(v)
			if key != "startMonth" {
				value = strconv.FormatBool(v == 1)
			}
			doc = pattern.ReplaceAllString(doc, "${1}"+value)
		}
	}
	doc = regexp.MustCompile(`\bVersion\s*=`).ReplaceAllString(doc, "VERSION =")
	base := filepath.Join(world, "Server", "harbor")
	if err := writeOptions(base+"_SandboxVars.lua", doc); err != nil {
		return err
	}

	var items, mods, maps []string
	for _, mod := range room.Mods {
		if !slices.Contains(items, mod.Workshop) {
			items = append(items, mod.Workshop)
		}
		if !slices.Contains(mods, "\\"+mod.ID) {
			mods = append(mods, "\\"+mod.ID)
		}
		if mod.Map != "" && mod.Map != "Muldraugh, KY" && !slices.Contains(maps, mod.Map) {
			maps = append(maps, mod.Map)
		}
	}
	options := map[string]string{
		"PublicName": room.Name, "Password": room.sessionPassword, "Public": "false", "UPnP": "false", "PVP": "false",
		"DefaultPort": strconv.Itoa(room.gamePort()), "UDPPort": strconv.Itoa(room.gamePort() + 1), "PauseEmpty": "true", "SaveWorldEveryMinutes": "5",
		"MaxPlayers": setting(room.Settings["players"]), "RCONPassword": "",
		"WorkshopItems": strings.Join(items, ";"), "Mods": strings.Join(mods, ";"), "Map": strings.Join(append(maps, "Muldraugh, KY"), ";"),
	}
	for key, field := range map[string]string{"pvp": "PVP", "pauseEmpty": "PauseEmpty"} {
		if v, ok := room.Settings[key]; ok {
			options[field] = strconv.FormatBool(v == 1)
		}
	}
	if v, ok := room.Settings["saveMinutes"]; ok {
		options["SaveWorldEveryMinutes"] = setting(v)
	}
	// Keep generated player and reset IDs when restarting a copy of a save.
	var out strings.Builder
	if room.Resume {
		original, err := os.ReadFile(base + ".ini")
		if err != nil {
			return err
		}
		for _, line := range strings.Split(string(original), "\n") {
			key, _, _ := strings.Cut(line, "=")
			if _, replace := options[strings.TrimSpace(key)]; !replace {
				out.WriteString(strings.TrimSuffix(line, "\r") + "\n")
			}
		}
	}
	for key, value := range options {
		fmt.Fprintf(&out, "%s=%s\n", key, value)
	}
	return writeOptions(base+".ini", out.String())
}

func palworldConfig(engine, world string, room HostRoom) error {
	template, err := os.ReadFile(filepath.Join(engine, "DefaultPalWorldSettings.ini"))
	if err != nil {
		return errServerTemplate
	}
	m := regexp.MustCompile(`(?m)^OptionSettings=\((.*)\)\s*$`).FindSubmatch(template)
	if m == nil {
		return errServerTemplate
	}
	body := string(m[1])
	penalty := map[string]string{"standard": "ItemAndEquipment", "relaxed": "None", "hard": "All"}[room.Preset]
	options := map[string]string{
		"ServerName": strconv.Quote(room.Name), "ServerPassword": strconv.Quote(room.sessionPassword),
		"AdminPassword": strconv.Quote(room.Admin), "ServerPlayerMaxNum": setting(room.Settings["players"]),
		"PublicPort": strconv.Itoa(room.gamePort()), "RESTAPIEnabled": "False", "RCONEnabled": "False", "bIsPvP": "False",
		"bAutoResetGuildNoOnlinePlayers": "False", "DeathPenalty": penalty, "AutoSaveSpan": "30",
		"ExpRate": setting(room.Settings["xp"]), "PalCaptureRate": setting(room.Settings["capture"]),
		"CollectionDropRate": setting(room.Settings["resources"]),
	}
	for key, field := range map[string]string{"daySpeed": "DayTimeSpeedRate", "nightSpeed": "NightTimeSpeedRate", "spawn": "PalSpawnNumRate", "deterioration": "BuildObjectDeteriorationDamageRate", "bases": "BaseCampMaxNumInGuild"} {
		if v, ok := room.Settings[key]; ok {
			options[field] = setting(v)
		}
	}
	if v, ok := room.Settings["raids"]; ok {
		options["bEnableInvaderEnemy"] = map[bool]string{true: "True", false: "False"}[v == 1]
	}
	for key, value := range options {
		pattern := regexp.MustCompile(`(^|,)\s*` + key + `=("[^"]*"|[^,]*)`)
		if pattern.MatchString(body) {
			body = pattern.ReplaceAllString(body, "${1}"+key+"="+value)
		} else {
			body += "," + key + "=" + value
		}
	}
	return writeOptions(filepath.Join(world, "Config/WindowsServer/PalWorldSettings.ini"),
		"[/Script/Pal.PalGameWorldSettings]\nOptionSettings=("+body+")\n")
}

const (
	javaServer = "jre64/bin/java.exe"
	palServer  = "Pal/Binaries/Win64/PalServer-Win64-Shipping-Cmd.exe"
)

func directPath(path string) bool {
	resolved, err := filepath.EvalSymlinks(path)
	return err == nil && strings.EqualFold(resolved, filepath.Clean(path))
}

func regularFile(path string) bool {
	f, err := os.Lstat(path)
	return err == nil && f.Mode().IsRegular() && f.Size() > 0
}

// Only use fixed locations and the fully installed Steam application state.
// The manifest does not supply executable names or command-line options.
func steamServer(apps string, game DedicatedGame) string {
	var id, folder string
	var files []string
	switch game {
	case Zomboid:
		id, folder = "380870", "Project Zomboid Dedicated Server"
		files = []string{javaServer, "java/projectzomboid.jar", "StartServer64.bat", "media/lua/shared/Sandbox/Apocalypse.lua"}
	case Palworld:
		id, folder = "2394010", "PalServer"
		files = []string{palServer, "PalServer.exe", "DefaultPalWorldSettings.ini"}
	default:
		return ""
	}
	manifest := filepath.Join(apps, "appmanifest_"+id+".acf")
	if !filepath.IsAbs(apps) || !directPath(manifest) || !regularFile(manifest) {
		return ""
	}
	raw, err := os.ReadFile(manifest)
	if err != nil {
		return ""
	}
	for key, value := range map[string]string{"appid": id, "installdir": folder, "StateFlags": "4"} {
		if !regexp.MustCompile(`(?im)^\s*"` + key + `"\s+"` + value + `"\s*$`).Match(raw) {
			return ""
		}
	}
	path := filepath.Join(apps, "common", folder)
	for _, name := range files {
		file := filepath.Join(path, name)
		if !directPath(file) || !regularFile(file) {
			return ""
		}
	}
	return path
}

// Copy into a new directory only. Refuse all links, skip game-owned saves,
// downloaded Steam content and extra mod loaders in an existing installation.
type serverFiles struct {
	fs.FS
	ctx    context.Context
	engine bool
}

func (s serverFiles) ReadDir(path string) ([]fs.DirEntry, error) {
	if err := s.ctx.Err(); err != nil {
		return nil, err
	}
	all, err := fs.ReadDir(s.FS, path)
	if err != nil {
		return nil, err
	}
	entries := all[:0]
	for _, d := range all {
		name := strings.ToLower(d.Name())
		if s.engine {
			if path == "." && (name == "steamapps" || name == "mods" || name == "harbor-world") ||
				strings.EqualFold(path, "Pal") && name == "saved" || name == "~mods" {
				continue
			}
			switch name {
			case "ue4ss", "dwmapi.dll", "winhttp.dll", "bepinex", "doorstop_config.ini":
				return nil, errInvalid
			}
		}
		if !d.IsDir() && !d.Type().IsRegular() {
			return nil, errInvalid
		}
		entries = append(entries, d)
	}
	return entries, nil
}

func copyServerFiles(ctx context.Context, src, dst string, engine bool) error {
	if !directPath(src) {
		return errInvalid
	}
	root, err := os.OpenRoot(src)
	if err != nil {
		return err
	}
	defer root.Close()
	return os.CopyFS(dst, serverFiles{root.FS(), ctx, engine})
}

func palSave(world string) (time.Time, int64) {
	files, _ := filepath.Glob(filepath.Join(world, "SaveGames", "*", "*", "Level.sav"))
	var latest time.Time
	var size int64
	for _, path := range files {
		if info, e := os.Lstat(path); e == nil && info.Mode().IsRegular() && info.Size() > 0 && info.ModTime().After(latest) {
			latest, size = info.ModTime(), info.Size()
		}
	}
	return latest, size
}

func completeSave(world string, game DedicatedGame) bool {
	if game == Palworld {
		_, size := palSave(world)
		return size > 0
	}
	for _, name := range []string{"Saves/Multiplayer/harbor/WorldDictionary.bin", "Saves/Multiplayer/harbor/players.db", "db/harbor.db"} {
		if !regularFile(filepath.Join(world, name)) {
			return false
		}
	}
	ini, err := os.ReadFile(filepath.Join(world, "Server/harbor.ini"))
	return err == nil && regexp.MustCompile(`(?m)^ResetID=\S+`).Match(ini) &&
		regexp.MustCompile(`(?m)^ServerPlayerID=\S+`).Match(ini)
}

// A room can resume only on its original PC with the original administrator.
// Each completed run gets a new numbered snapshot, never a merge or overwrite.
func roomSnapshot(local string, room HostRoom) (prior, next string, err error) {
	if !room.Valid() || !directPath(local) {
		return "", "", errInvalid
	}
	for _, name := range []string{"GameHarborWorlds", string(room.Game)} {
		local = filepath.Join(local, name)
		if e := os.Mkdir(local, 0700); (e != nil && !os.IsExist(e)) || !directPath(local) {
			return "", "", errInvalid
		}
	}
	dir := filepath.Join(local, room.ID)
	marker := filepath.Join(dir, ".harbor")
	backups := filepath.Join(dir, "backups")
	key := fmt.Sprintf("%x", sha256.Sum256([]byte(string(room.Game)+room.ID+room.Admin)))
	if _, statErr := os.Lstat(dir); os.IsNotExist(statErr) {
		if os.Mkdir(dir, 0700) != nil || os.WriteFile(marker, []byte(key), 0600) != nil || os.Mkdir(backups, 0700) != nil {
			return "", "", errors.New("A save folder already exists or cannot be created. No existing world was replaced.")
		}
	} else {
		if !directPath(marker) || !directPath(backups) {
			return "", "", errInvalid
		}
		if data, e := os.ReadFile(marker); e != nil || string(data) != key {
			return "", "", errInvalid
		}
	}
	entries, e := os.ReadDir(backups)
	if e != nil {
		return "", "", e
	}
	// Fixed width keeps directory order independent of the Windows clock.
	// Older snapshots can be moved off this disk without breaking resume.
	var latest int
	for _, d := range entries {
		n, e := strconv.Atoi(d.Name())
		if e != nil || n <= latest || !d.IsDir() || d.Name() != fmt.Sprintf("%08d", n) {
			return "", "", errInvalid
		}
		latest = n
		prior = filepath.Join(backups, d.Name())
	}
	if (room.Resume && prior == "") || (prior != "" && !directPath(prior)) {
		return "", "", errInvalid
	}
	return prior, filepath.Join(backups, fmt.Sprintf("%08d", latest+1)), nil
}

var (
	loadedMod  = regexp.MustCompile(`^LOG\s*:\s*Mod\s+[^>]*> loading (.+)$`)
	zomboidEnd = regexp.MustCompile(`^LOG\s*:\s*General\s+[^>]*> Shutdown handling finished$`)
)

// os/exec serializes writes to a shared Stdout/Stderr. Keep one bounded line
// and never pass raw console text or credentials to the UI or coordinator.
type serverOutput struct {
	game    DedicatedGame
	line    []byte
	pending map[string]bool
	started chan error
	clean   bool
}

func newServerOutput(room HostRoom) *serverOutput {
	out := &serverOutput{game: room.Game, pending: map[string]bool{}, started: make(chan error, 1)}
	for _, mod := range room.Mods {
		out.pending[mod.ID] = true
	}
	return out
}

func (out *serverOutput) Write(data []byte) (int, error) {
	for _, b := range data {
		if b != '\n' && b != '\r' {
			if len(out.line) < 4096 {
				out.line = append(out.line, b)
			}
			continue
		}
		line := strings.TrimSpace(string(out.line))
		out.line = out.line[:0]
		if out.game == Zomboid {
			if zomboidEnd.MatchString(line) {
				out.clean = true
			}
			if m := loadedMod.FindStringSubmatch(line); m != nil {
				delete(out.pending, m[1])
			}
			if !strings.Contains(line, "*** SERVER STARTED ***") {
				continue
			}
		} else if !strings.Contains(line, "Running Palworld dedicated server on") && !strings.Contains(line, "Game Server Started") {
			continue
		}
		var err error
		if len(out.pending) > 0 {
			err = errors.New("Zomboid did not load all requested mods. Check the Workshop IDs, dependencies and game version.")
		}
		select {
		case out.started <- err:
		default:
		}
	}
	return len(data), nil
}

func dedicatedWorld(engine string, game DedicatedGame) string {
	if game == Palworld {
		return filepath.Join(engine, "Pal/Saved")
	}
	return filepath.Join(engine, "harbor-world")
}

func prepareServer(ctx context.Context, room HostRoom, installed, engine, prior string) (*exec.Cmd, string, error) {
	if !room.Valid() || room.Resume != (prior != "") {
		return nil, "", errInvalid
	}
	if err := copyServerFiles(ctx, installed, engine, true); err != nil {
		return nil, "", errors.New("Could not copy a clean Steam server. Check local disk space and verify the installation.")
	}
	world := dedicatedWorld(engine, room.Game)
	if room.Resume {
		if copyServerFiles(ctx, prior, world, false) != nil || !completeSave(world, room.Game) {
			return nil, "", errors.New("The latest save is incomplete or could not be copied. The original was left in place.")
		}
	}
	var cmd *exec.Cmd
	if room.Game == Zomboid {
		if err := zomboidConfig(engine, world, room); err != nil {
			return nil, "", err
		}
		cmd = exec.Command(filepath.Join(engine, javaServer), "-Djava.awt.headless=true", "-Dzomboid.steam=1", "-Dzomboid.znetlog=1",
			"-XX:+UseZGC", "-XX:-OmitStackTraceInFastThrow", "-Xmx8g", "-Djava.library.path=natives/",
			"-cp", "java/;java/projectzomboid.jar", "zombie.network.GameServer", "-cachedir="+world, "-servername", "harbor")
	} else {
		if err := palworldConfig(engine, world, room); err != nil {
			return nil, "", err
		}
		cmd = exec.Command(filepath.Join(engine, palServer), "-port="+strconv.Itoa(room.gamePort()), "-QueryPort="+strconv.Itoa(room.gamePort()+1), "-NoMods", "-stdout", "-FullStdOutLogOutput")
	}
	cmd.Dir = engine
	cmd.WaitDelay = 3 * time.Second
	return cmd, world, nil
}

// The server owns all game files until Wait completes. Never kill a possibly
// saving server, even when its first shutdown request was slow or ignored.
func supervise(ctx context.Context, room HostRoom, world string, stdin io.Writer, out *serverOutput,
	ended <-chan error, interrupt func() bool, kill func() error, ready func()) error {
	timeout := time.NewTimer(10 * time.Minute)
	defer timeout.Stop()
	var startupErr error
	running := false
	if room.Game == Zomboid && !room.Resume {
		if _, err := io.WriteString(stdin, strings.Repeat(room.Admin+"\n", 2)); err != nil {
			startupErr = errors.New("Could not initialize the Zomboid administrator.")
		}
	}
	if startupErr == nil {
		select {
		case <-ended:
			return errors.New("Server exited before startup. Verify Steam and the game ports.")
		case <-ctx.Done():
			startupErr = errors.New("Server stopped before it was ready.")
		case <-timeout.C:
			startupErr = errors.New("Server startup timed out.")
		case startupErr = <-out.started:
			if startupErr == nil {
				running = true
				ready()
				select {
				case <-ctx.Done():
				case <-ended:
					return errors.New("The server closed unexpectedly. The session files were retained.")
				}
			}
		}
	}
	fresh := true
	if room.Game == Zomboid {
		if _, err := io.WriteString(stdin, "save\nquit\n"); err != nil {
			interrupt()
		}
	} else {
		if running {
			fresh = false
			requested := time.Now()
			var previous time.Time
			var bytes int64
			for time.Since(requested) < 65*time.Second {
				select {
				case <-ended:
					return errors.New("Palworld closed while waiting for an autosave.")
				case <-time.After(time.Second):
				}
				stamp, size := palSave(world)
				if !stamp.Before(requested) && stamp.Equal(previous) && size == bytes {
					fresh = true
					break
				}
				previous, bytes = stamp, size
			}
		}
		interrupt()
	}
	var err error
	select {
	case err = <-ended:
	case <-time.After(90 * time.Second):
		interrupt()
		select {
		case err = <-ended:
		case <-time.After(30 * time.Second):
			if e := kill(); e != nil && !errors.Is(e, os.ErrProcessDone) {
				return errors.New("Server did not exit. Check Task Manager. The session files were retained.")
			}
			<-ended
			return errors.New("The server failed to shut down cleanly. The session files were retained for recovery.")
		}
	}
	if startupErr != nil {
		return startupErr
	}
	var exit *exec.ExitError
	if room.Game == Palworld && errors.As(err, &exit) && uint32(exit.ExitCode()) == 0xc000013a {
		err = nil
	}
	if err != nil || room.Game == Zomboid && !out.clean || !fresh || !completeSave(world, room.Game) {
		return errors.New("Could not confirm a clean save. Session files were retained for recovery.")
	}
	return nil
}

// Recovery never runs an old engine. The chosen save is copied to a
// clean Steam installation using the same checks as a regular snapshot.
type recoveryChoice struct {
	ID, Label      string
	engine, source string
}

var errRecovery = errors.New("An interrupted server session needs your attention. Choose Save and start again to review your saves.")

// next and prior come from roomSnapshot, after checking the room owner.
// The UI only sees opaque choices, bound to this exact set of sessions.
func recoveryChoices(game DedicatedGame, prior, next string) ([]recoveryChoice, error) {
	dir := filepath.Dir(filepath.Dir(next))
	if recordedProcessRunning(filepath.Join(dir, "server.json")) {
		return nil, errStillRunning
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil, err
	}
	var choices []recoveryChoice
	stamp := sha256.New()
	fmt.Fprintln(stamp, next)
	for _, d := range entries {
		if !strings.HasPrefix(d.Name(), "run-") {
			continue
		}
		engine := filepath.Join(dir, d.Name())
		if !d.IsDir() || !directPath(engine) {
			return nil, errRecovery
		}
		if _, e := os.Lstat(filepath.Join(engine, ".harbor-reviewed")); e == nil {
			continue
		} else if !os.IsNotExist(e) {
			return nil, errRecovery
		}
		// Also protect worlds from older builds without a process record.
		// Windows refuses write access to an executable in use.
		exe := javaServer
		if game == Palworld {
			exe = palServer
		}
		path := filepath.Join(engine, exe)
		if _, e := os.Lstat(path); !os.IsNotExist(e) {
			if e != nil || !directPath(path) {
				return nil, errRecovery
			}
			f, e := os.OpenFile(path, os.O_RDWR, 0)
			if e != nil {
				return nil, errStillRunning
			}
			f.Close()
		}
		world := dedicatedWorld(engine, game)
		info, e := os.Lstat(world)
		if os.IsNotExist(e) {
			continue
		} // A clean stop already moved the world to backups.
		if e != nil || !info.IsDir() || !directPath(world) {
			return nil, errRecovery
		}
		mod := info.ModTime()
		choice := recoveryChoice{engine: engine}
		if completeSave(world, game) {
			choice.source = world
			if game == Palworld {
				mod, _ = palSave(world)
			} else if players, e := os.Lstat(filepath.Join(world, "Saves/Multiplayer/harbor/players.db")); e == nil {
				mod = players.ModTime()
			}
		}
		choice.Label = mod.Local().Format("Jan 2, 2006 at 3:04:05 PM")
		fmt.Fprintln(stamp, d.Name(), mod.UnixNano(), choice.source != "")
		choices = append(choices, choice)
	}
	if len(choices) == 0 {
		return nil, nil
	}
	base := fmt.Sprintf("%x", stamp.Sum(nil))
	for i := range choices {
		if choices[i].source != "" {
			choices[i].ID = base + "-" + strconv.Itoa(i)
		}
	}
	label := "Use the last clean save"
	if prior == "" {
		label = "Start a new world"
	}
	return append(choices, recoveryChoice{ID: base + "-clean", Label: label, source: prior}), nil
}

func chooseDedicatedSave(choices []recoveryChoice, id, prior string) (string, error) {
	if len(choices) == 0 && id == "" {
		return prior, nil
	}
	for _, c := range choices {
		if id != "" && id == c.ID {
			return c.source, nil
		}
	}
	return "", errRecovery
}

// Keep the originals. Only stop prompting after a clean replacement save.
func finishRecovery(choices []recoveryChoice) error {
	for _, c := range choices {
		if c.engine != "" && (!directPath(c.engine) || os.Mkdir(filepath.Join(c.engine, ".harbor-reviewed"), 0700) != nil) {
			return errors.New("World saved. Game Harbor could not mark the interrupted session as reviewed, so it may appear again.")
		}
	}
	return nil
}

func runServer(ctx context.Context, room HostRoom, local, installed string, ready, recovered func(), configure func(*exec.Cmd), signal func(int) bool) error {
	prior, next, err := roomSnapshot(local, room)
	if err != nil {
		return errors.New("Check this PC’s GameHarborWorlds folder and the original room. No existing save was replaced.")
	}
	choices, err := recoveryChoices(room.Game, prior, next)
	if err != nil {
		return err
	}
	selected, err := chooseDedicatedSave(choices, room.recovery, prior)
	if err != nil {
		return err
	}
	if selected != prior {
		recovered()
		prior = selected
	}
	room.Resume = prior != ""
	dir := filepath.Dir(filepath.Dir(next))
	engine, err := os.MkdirTemp(dir, "run-")
	if err != nil {
		return err
	}
	cleanup := true
	defer func() {
		if cleanup {
			os.RemoveAll(engine)
		}
	}()
	cmd, world, err := prepareServer(ctx, room, installed, engine, prior)
	if err != nil {
		return err
	}
	configure(cmd)
	stdin, err := cmd.StdinPipe()
	if err != nil {
		return err
	}
	out := newServerOutput(room)
	cmd.Stdout, cmd.Stderr = out, out
	if ctx.Err() != nil {
		stdin.Close()
		return ctx.Err()
	}
	if err := startListening(cmd.Start); err != nil {
		return errors.New("Could not launch the dedicated server. Verify its Steam installation.")
	}
	cleanup = false
	record := filepath.Join(dir, "server.json")
	if err := recordProcess(record, cmd.Process.Pid); err != nil {
		// Recovery still checks the server program itself.
		os.Remove(record)
	}
	ended, exited := make(chan error, 1), make(chan struct{})
	go func() {
		err := cmd.Wait()
		close(exited)
		ended <- err
	}()
	reachedReady := false
	if err := supervise(ctx, room, world, stdin, out, ended, func() bool { return signal(cmd.Process.Pid) }, cmd.Process.Kill, func() {
		reachedReady = true
		ready()
	}); err != nil {
		select {
		case <-exited:
			// A failed start leaves a full server copy. Keep it only for new progress.
			cleanup = !reachedReady && sameSave(world, prior, room.Game)
		default:
		}
		return err
	}
	keeping := startKeeping(dir)
	if !directPath(world) || os.Rename(world, next) != nil {
		return errors.New("Could not archive the save. Session files were retained for recovery.")
	}
	cleanup = true
	if keeping == nil {
		cleanSnapshots(dir)
	}
	return finishRecovery(choices)
}

func fixedDisk(path string) bool {
	drive := filepath.VolumeName(path)
	if !filepath.IsAbs(path) || len(drive) != 2 {
		return false
	}
	root, err := windows.UTF16PtrFromString(drive + "\\")
	return err == nil && windows.GetDriveType(root) == windows.DRIVE_FIXED
}

func steamApps() string {
	steam := filepath.Join(os.Getenv("ProgramFiles(x86)"), "Steam")
	if key, err := registry.OpenKey(registry.CURRENT_USER, `Software\Valve\Steam`, registry.QUERY_VALUE); err == nil {
		defer key.Close()
		if path, _, err := key.GetStringValue("SteamPath"); err == nil && path != "" {
			steam = path
		}
	}
	if !fixedDisk(steam) {
		return ""
	}
	return filepath.Join(steam, "steamapps")
}

func RunDedicated(ctx context.Context, room HostRoom, ready func(string), recovered func()) error {
	if !room.Valid() || room.sessionPassword == "" || ready == nil || recovered == nil {
		return errInvalid
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	installed := dedicatedInstall(room.Game)
	if installed == "" {
		return errors.New("Verify the dedicated server in your Steam library.")
	}
	local, err := windows.KnownFolderPath(windows.FOLDERID_LocalAppData, 0)
	if err != nil || !fixedDisk(local) {
		return errors.New("Local Windows storage is unavailable.")
	}
	name, _ := windows.UTF16PtrFromString(`Local\GameHarbor-` + string(room.Game))
	lock, err := windows.CreateMutex(nil, false, name)
	if lock != 0 {
		defer windows.CloseHandle(lock)
	}
	if err != nil {
		return errors.New("Another Game Harbor server may already be running.")
	}
	// Keep the game mutex alive if the dashboard crashes while the
	// child is still writing its run folder.
	if windows.SetHandleInformation(lock, windows.HANDLE_FLAG_INHERIT, windows.HANDLE_FLAG_INHERIT) != nil {
		return errors.New("Could not protect the active save. Restart Game Harbor and try again.")
	}
	// Each launch runs its own isolated server copy, outside the Steam installation.
	var program string
	return runServer(ctx, room, local, installed, func() { ready(program) }, recovered, func(cmd *exec.Cmd) {
		program = cmd.Path
		cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true, CreationFlags: windows.CREATE_NEW_CONSOLE, AdditionalInheritedHandles: []syscall.Handle{syscall.Handle(lock)}}
	}, signalServer)
}

// Only target the private console created for this child.
func signalServer(pid int) bool {
	consoleMu.Lock()
	defer consoleMu.Unlock()
	kernel := windows.NewLazySystemDLL("kernel32.dll")
	if ok, _, _ := kernel.NewProc("AttachConsole").Call(uintptr(pid)); ok == 0 {
		return false
	}
	defer func() {
		kernel.NewProc("FreeConsole").Call()
		// Delivery is asynchronous. Stop ignoring only once it has passed.
		time.Sleep(time.Second)
		ignoreCtrlC(false)
	}()
	if !ignoreCtrlC(true) {
		return false
	}
	return windows.GenerateConsoleCtrlEvent(windows.CTRL_C_EVENT, 0) == nil
}

var idRE = regexp.MustCompile("^[a-f0-9]{32}$")
var serverName = regexp.MustCompile("^[a-zA-Z0-9 _.-]{1,40}$")
var errInvalid = errors.New("Check the profile name, settings and mod IDs. Use 1–40 letters, numbers, spaces, dots, underscores or hyphens for the name.")

func dedicatedInstall(game DedicatedGame) string {
	apps := steamApps()
	if apps == "" {
		return ""
	}
	if p := steamServer(apps, game); p != "" {
		return p
	}
	data, err := os.ReadFile(filepath.Join(apps, "libraryfolders.vdf"))
	if err != nil {
		return ""
	}
	for _, match := range regexp.MustCompile("(?im)^\\s*\"path\"\\s+\"([^\"]+)\"").FindAllStringSubmatch(string(data), -1) {
		lib := filepath.Clean(match[1])
		if fixedDisk(lib) {
			if p := steamServer(filepath.Join(lib, "steamapps"), game); p != "" {
				return p
			}
		}
	}
	return ""
}

type dedicatedSession struct {
	password                      string
	program                       string
	Name                          string
	Mods                          []DedicatedMod
	ID, Status, Session, Endpoint string
	Started                       int64
	expires                       int64
	stopTimer                     *time.Timer
	cancel                        context.CancelFunc
	done                          chan struct{}
}

// Called with dedicatedMu held. Stop can lose a race with a callback already
// waiting for the lock, so only the current timer may stop the game.
func (s *dedicatedSession) setStopTimer(minutes int) {
	if s.stopTimer != nil {
		s.stopTimer.Stop()
		s.stopTimer = nil
	}
	s.expires = 0
	if minutes == 0 {
		return
	}
	delay := time.Duration(minutes) * time.Minute
	s.expires = time.Now().Add(delay).UnixMilli()
	var timer *time.Timer
	timer = time.AfterFunc(delay, func() {
		dedicatedMu.Lock()
		defer dedicatedMu.Unlock()
		if s.stopTimer == timer && s.cancel != nil {
			s.saveAndStop()
		}
	})
	s.stopTimer = timer
}

func (s *dedicatedSession) saveAndStop() {
	s.setStopTimer(0)
	s.password = ""
	s.Status = "Stopping and saving…"
	s.cancel()
}

// Export a stopped world separately from the live save or automatic snapshots.
// Never merge files into an earlier backup, even for two copies in one second.
func backupServerWorld(home, game, id, src string) (string, error) {
	if !directPath(src) || !directPath(home) {
		return "", errors.New("Check the local save and backup folders.")
	}
	parent := home
	for _, segment := range []string{"Backups", game, id} {
		if !filepath.IsLocal(segment) || filepath.Base(segment) != segment || segment == "." {
			return "", errInvalid
		}
		parent = filepath.Join(parent, segment)
		if e := os.Mkdir(parent, 0700); (e != nil && !os.IsExist(e)) || !directPath(parent) {
			return "", errors.New("Could not open the local backup folder.")
		}
	}
	staging, err := os.MkdirTemp(parent, ".partial-")
	if err != nil {
		return "", err
	}
	defer os.RemoveAll(staging)
	if err = copyServerFiles(context.Background(), src, staging, false); err != nil {
		return "", errors.New("Could not copy the world. Check disk space and file permissions.")
	}
	out := filepath.Join(parent, time.Now().Format("20060102-150405")+"-"+rand.Text()[:8])
	if err = os.Rename(staging, out); err != nil {
		return "", err
	}
	return out, nil
}

func backupDedicated(home, local string, room HostRoom) (string, error) {
	if !room.Valid() || !directPath(filepath.Join(local, "GameHarborWorlds", string(room.Game), room.ID, "backups")) {
		return "", errors.New("Start this world and save it before backing it up.")
	}
	room.Resume = true
	prior, _, err := roomSnapshot(local, room)
	if err != nil || prior == "" || !completeSave(prior, room.Game) {
		return "", errors.New("No complete saved world found.")
	}
	return backupServerWorld(home, string(room.Game), room.ID, prior)
}

var dedicatedMu sync.Mutex
var dedicatedRuns = map[DedicatedGame]*dedicatedSession{}

func dedicatedBusy() bool {
	dedicatedMu.Lock()
	defer dedicatedMu.Unlock()
	for _, s := range dedicatedRuns {
		if s.cancel != nil {
			return true
		}
	}
	return false
}
func stopDedicated() {
	dedicatedMu.Lock()
	var wait []chan struct{}
	for _, s := range dedicatedRuns {
		if s.cancel != nil {
			s.saveAndStop()
			wait = append(wait, s.done)
		}
	}
	dedicatedMu.Unlock()
	for _, c := range wait {
		<-c
	}
}

func dedicatedRooms(home string, game DedicatedGame) ([]HostRoom, error) {
	rooms := []HostRoom{}
	raw, err := os.ReadFile(filepath.Join(home, "dedicated-"+string(game)+".json"))
	if os.IsNotExist(err) {
		return rooms, nil
	}
	if err != nil {
		return nil, err
	}
	if json.Unmarshal(raw, &rooms) != nil {
		return nil, errInvalid
	}
	for _, r := range rooms {
		if r.Game != game || !r.Valid() {
			return nil, errInvalid
		}
	}
	return rooms, nil
}

// addDedicated brings in a save from another drive as a new profile.
func addDedicated(home, local, src string, room HostRoom) error {
	dedicatedMu.Lock()
	defer dedicatedMu.Unlock()
	rooms, err := dedicatedRooms(home, room.Game)
	if err != nil {
		return err
	}
	var secret [30]byte
	if _, err = rand.Read(secret[:]); err != nil {
		return err
	}
	room.ID, room.Admin = fmt.Sprintf("%x", secret[:16]), fmt.Sprintf("%x", secret[16:])
	room.Name, room.Network, room.Password, room.Resume = strings.TrimSpace(room.Name), "lan", "", false
	if !room.Valid() {
		return errors.New("Choose a name of 1 to 40 letters, numbers or spaces.")
	}
	for _, r := range rooms {
		if strings.EqualFold(r.Name, room.Name) {
			return errors.New("Choose a different profile name.")
		}
	}
	if err = placeDedicated(local, src, room); err != nil {
		return err
	}
	return writeValheim(filepath.Join(home, "dedicated-"+string(room.Game)+".json"), append(rooms, room))
}

func handleDedicated(home, action, payload string) (any, error) {
	dedicatedMu.Lock()
	defer dedicatedMu.Unlock()
	var room HostRoom
	if json.Unmarshal([]byte(payload), &room) != nil || room.Game != Zomboid && room.Game != Palworld {
		return nil, errInvalid
	}
	game := room.Game
	file := filepath.Join(home, "dedicated-"+string(game)+".json")
	rooms, err := dedicatedRooms(home, game)
	if err != nil {
		return nil, err
	}
	idx := -1
	for i, r := range rooms {
		if r.ID == room.ID {
			idx = i
		}
	}
	s := dedicatedRuns[game]
	if s == nil {
		s = &dedicatedSession{}
		dedicatedRuns[game] = s
	}
	switch action {
	case "status":
	case "timer":
		var req struct {
			Session string
			Minutes *int
		}
		if idx < 0 || s.cancel == nil || s.ID != room.ID || !strings.HasPrefix(s.Status, "Running ") ||
			json.Unmarshal([]byte(payload), &req) != nil || req.Session == "" || req.Session != s.Session {
			return nil, errors.New("Refresh the running world before changing its timer.")
		}
		if req.Minutes == nil || !slices.Contains([]int{0, 15, 30, 60, 120}, *req.Minutes) {
			return nil, errors.New("Choose a listed stop time or cancel the timer.")
		}
		s.setStopTimer(*req.Minutes)
	case "workshop":
		if game != Zomboid {
			return nil, errInvalid
		}
		return localZomboidWorkshop(steamApps()), nil
	case "copies":
		if idx < 0 || s.cancel != nil {
			return nil, errInvalid
		}
		local, e := localData()
		if e != nil {
			return nil, e
		}
		return dedicatedCopies(home, local, rooms[idx])
	case "backup":
		if idx < 0 || s.cancel != nil {
			return nil, errors.New("Choose a saved world and stop its server before backing up.")
		}
		local, e := localData()
		if e != nil {
			return nil, e
		}
		return backupDedicated(home, local, rooms[idx])
	case "save", "restore":
		if s.cancel != nil {
			return nil, errors.New("Stop the server before editing profiles.")
		}
		var restoreSource, restoreKey string
		if action == "restore" {
			var req struct{ Backup string }
			if idx < 0 || json.Unmarshal([]byte(payload), &req) != nil || req.Backup == "" {
				return nil, errInvalid
			}
			restoreSource = room.ID
			restoreKey = req.Backup
			name := room.Name
			room = rooms[idx]
			room.Name = name
			room.ID = ""
			idx = -1
		}
		room.Network = "lan"
		room.Resume = false
		room.Name = strings.TrimSpace(room.Name)
		if room.ID == "" {
			var secret [30]byte
			if _, err := rand.Read(secret[:]); err != nil {
				return nil, err
			}
			room.ID = fmt.Sprintf("%x", secret[:16])
			if action != "restore" {
				room.Admin = fmt.Sprintf("%x", secret[16:])
			}
			rooms = append(rooms, room)
		} else {
			if idx < 0 {
				return nil, errInvalid
			}
			room.Admin = rooms[idx].Admin
			rooms[idx] = room
		}
		if !room.Valid() {
			return nil, errInvalid
		}
		for i, r := range rooms {
			if i != idx && r.ID != room.ID && strings.EqualFold(r.Name, room.Name) {
				return nil, errors.New("Choose a different profile name.")
			}
		}
		temp, err := os.CreateTemp(home, "dedicated-*.tmp")
		if err != nil {
			return nil, err
		}
		defer os.Remove(temp.Name())
		err = json.NewEncoder(temp).Encode(rooms)
		closeErr := temp.Close()
		if err != nil {
			return nil, err
		}
		if closeErr != nil {
			return nil, closeErr
		}
		if action == "restore" {
			local, e := localData()
			if e != nil {
				return nil, e
			}
			source := room
			source.ID = restoreSource
			if e = restoreDedicated(home, local, source, room, restoreKey); e != nil {
				return nil, e
			}
		}
		if err = os.Rename(temp.Name(), file); err != nil {
			return nil, err
		}
	case "start":
		if idx < 0 || s.cancel != nil {
			return nil, errors.New("Choose a saved profile and stop any active server first.")
		}
		room = rooms[idx]
		conf, e := preflight.Load(home)
		if e != nil || preflight.ValidateNetwork(conf.Network) != nil {
			return nil, errors.New("Run network setup again before hosting.")
		}
		if dedicatedInstall(game) == "" {
			return nil, errors.New("Install or update the dedicated server through Steam first.")
		}
		var selection struct{ Recovery string }
		if json.Unmarshal([]byte(payload), &selection) != nil {
			return nil, errInvalid
		}
		room.recovery = selection.Recovery
		if room.recovery == "" {
			local, e := localData()
			if e != nil || !fixedDisk(local) {
				return nil, errors.New("Local Windows storage is unavailable.")
			}
			prior, next, e := roomSnapshot(local, room)
			if e != nil {
				return nil, e
			}
			choices, e := recoveryChoices(room.Game, prior, next)
			if e != nil {
				return nil, e
			}
			if len(choices) > 0 {
				return map[string]any{"recovery": choices}, nil
			}
		}
		room.port, e = availableGamePort(game, net.ListenUDP)
		if e != nil {
			return nil, e
		}
		ctx, cancel := context.WithCancel(context.Background())
		s.program = ""
		s.ID = room.ID
		s.Name = room.Name
		s.Mods = slices.Clone(room.Mods)
		s.Session = rand.Text()
		room.sessionPassword = rand.Text()[:16]
		s.Started = 0
		s.Endpoint = fmt.Sprintf("%s:%d", conf.Network.Address.String(), room.gamePort())
		s.cancel = cancel
		s.done = make(chan struct{})
		s.Status = "Preparing " + room.Name + " in an isolated folder. This can take several minutes."
		note := ""
		go func() {
			defer cancel()
			err := RunDedicated(ctx, room, func(program string) {
				dedicatedMu.Lock()
				defer dedicatedMu.Unlock()
				if ctx.Err() != nil {
					return
				}
				s.program = program
				s.password = room.sessionPassword
				s.Status = fmt.Sprintf("Running %s · %s%s", room.Name, s.Endpoint, note)
				s.Started = time.Now().UnixMilli()
				s.setStopTimer(room.Hours * 60)
			}, func() {
				dedicatedMu.Lock()
				defer dedicatedMu.Unlock()
				note = " · Using a copy of the interrupted session you chose."
			})
			dedicatedMu.Lock()
			defer dedicatedMu.Unlock()
			s.setStopTimer(0)
			s.password = ""
			s.Status = "Stopped. World saved."
			if err != nil {
				s.Status = err.Error()
			}
			s.cancel = nil
			close(s.done)
		}()
	case "stop":
		if s.cancel != nil {
			s.saveAndStop()
		}
	default:
		return nil, errInvalid
	}
	for i := range rooms {
		rooms[i].Admin = ""
	}
	endpoint, password := "", ""
	if s.cancel != nil && strings.HasPrefix(s.Status, "Running ") {
		endpoint, password = s.Endpoint, s.password
	}
	return map[string]any{"profiles": rooms, "id": room.ID, "active": s.ID, "status": s.Status, "busy": s.cancel != nil,
		"installed": dedicatedInstall(game) != "", "endpoint": endpoint, "password": password, "started": s.Started, "session": s.Session, "expires": s.expires}, nil
}
