package launcher

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/netip"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"
)

const (
	launchMainClass   = "net.minecraft.client.main.Main"
	launchMinMemory   = "-Xms512M"
	launchMaxMemory   = "-Xmx2G"
	launchDefaultPort = 25565
	launchMaxLogging  = 64 << 10
	// CreateProcess accepts 32767 characters including the terminator.
	launchMaxWindowsCommand = 32766

	launchQuickPlay        = "--quickPlayMultiplayer"
	launchQuickPlayFeature = "is_quick_play_multiplayer"
)

// launchLegacyJVM stands in for the JVM arguments that metadata before 1.13
// leaves to the launcher. It passes through the same checks as Mojang's list.
const launchLegacyJVM = `[
	{"rules":[{"action":"allow","os":{"name":"windows"}}],"value":"-XX:HeapDumpPath=MojangTricksIntelDriversForPerformance_javaw.exe_minecraft.exe.heapdump"},
	"-Djava.library.path=${natives_directory}",
	"-Dminecraft.launcher.brand=${launcher_name}",
	"-Dminecraft.launcher.version=${launcher_version}",
	"-cp","${classpath}"
]`

var (
	launchName       = regexp.MustCompile(`^[A-Za-z0-9_]{1,16}$`)
	launchUUID       = regexp.MustCompile(`^(?:[0-9a-f]{32}|[0-9a-f]{8}(?:-[0-9a-f]{4}){3}-[0-9a-f]{12})$`)
	launchToken      = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._~+/=-]*$`)
	launchAssetIndex = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]{0,63}$`)
	launchNatives    = regexp.MustCompile(`^natives-[A-Z2-7]{26,64}$`)
	launchJavaDir    = regexp.MustCompile(`^java-[0-9a-f]{40}$`)
	launchLogID      = regexp.MustCompile(`^client-[0-9]+(?:\.[0-9]+)*\.xml$`)
	launchLog4j      = regexp.MustCompile(`^org\.apache\.logging\.log4j:log4j-core:2\.([0-9]{1,3})\.[0-9]+$`)
	launchHostLabel  = regexp.MustCompile(`^[A-Za-z0-9](?:[A-Za-z0-9-]{0,61}[A-Za-z0-9])?$`)
	launchPort       = regexp.MustCompile(`^[1-9][0-9]{0,4}$`)

	launchNumericLabel = regexp.MustCompile(`^(?:[0-9]+|0[xX].*)$`)

	errLaunchArguments = errors.New("Minecraft metadata has unsupported launch arguments")
	errLaunchLogging   = errors.New("this Minecraft version needs its verified logging configuration before it can start")
	errLaunchPrivate   = errors.New("launch details are private")
)

// launchIdentity holds an account for one launch. The formatting methods only
// protect the value itself: fmt bypasses them for a value kept in an unexported
// field of another struct, so do not embed it in anything that gets logged.
type launchIdentity struct {
	name, uuid, accessToken string
}

func (launchIdentity) Format(s fmt.State, _ rune)   { io.WriteString(s, "[private launch identity]") }
func (launchIdentity) MarshalJSON() ([]byte, error) { return nil, errLaunchPrivate }

// launchCommand contains the account token in args, so it has the same
// protection, and the same limit, as launchIdentity.
type launchCommand struct {
	program string
	args    []string
	dir     string
}

func (launchCommand) Format(s fmt.State, _ rune)   { io.WriteString(s, "[private launch command]") }
func (launchCommand) MarshalJSON() ([]byte, error) { return nil, errLaunchPrivate }

type launchMetadata struct {
	Type         string          `json:"type"`
	InheritsFrom json.RawMessage `json:"inheritsFrom"`
	MainClass    string          `json:"mainClass"`
	Assets       string          `json:"assets"`
	AssetIndex   struct{ ID string }
	Legacy       *string         `json:"minecraftArguments"`
	Arguments    json.RawMessage `json:"arguments"`
	Logging      json.RawMessage `json:"logging"`
	JavaVersion  struct {
		Major int `json:"majorVersion"`
	} `json:"javaVersion"`
}

// planArguments builds the command for one vanilla launch without running it.
// Call it only after the account's entitlement to Minecraft has been checked.
//
// c, cp and javaPath must come from PrepareClient, PrepareClasspath and
// provisionRuntime on the same absolute cache. Only their shape is checked
// again here, not the files. gameDir must belong to Game Harbor. server may be
// empty, a hostname, or a private or loopback IP address, with an optional port.
//
// Errors never contain the account, paths or text taken from metadata.
func planArguments(c PreparedClient, cp Classpath, javaPath, gameDir, assetsDir string, identity launchIdentity, server string) (launchCommand, error) {
	return planArgumentsFor(runtime.GOOS, runtime.GOARCH, c, cp, javaPath, gameDir, assetsDir, identity, server)
}

func planArgumentsFor(goos, goarch string, c PreparedClient, cp Classpath, javaPath, gameDir, assetsDir string, identity launchIdentity, server string) (launchCommand, error) {
	fail := func(err error) (launchCommand, error) { return launchCommand{}, err }
	if (goos != "windows" && goos != "linux") || goarch != "amd64" {
		return fail(errors.New("Minecraft can only start on 64-bit x86 Windows or Linux"))
	}
	identity.uuid = strings.ToLower(identity.uuid)
	if !launchName.MatchString(identity.name) || !launchUUID.MatchString(identity.uuid) ||
		len(identity.accessToken) > 8192 || !launchToken.MatchString(identity.accessToken) {
		return fail(errors.New("invalid Minecraft account details"))
	}
	identity.uuid = strings.ReplaceAll(identity.uuid, "-", "")
	if strings.Trim(identity.uuid, "0") == "" {
		return fail(errors.New("invalid Minecraft account details"))
	}
	host, port, err := launchServer(server)
	if err != nil {
		return fail(err)
	}

	cache, err := filepath.Abs(filepath.Dir(c.ClientPath))
	if err != nil {
		return fail(errors.New("invalid launcher cache path"))
	}
	metadataPath, err := filepath.Abs(c.MetadataPath)
	if err != nil || filepath.Dir(metadataPath) != cache || !releaseID.MatchString(c.VersionID) {
		return fail(errors.New("invalid prepared Minecraft client"))
	}
	jar, err := nativesClient(cache, c)
	if err != nil {
		return fail(errors.New("invalid prepared Minecraft client"))
	}
	files, err := PlanLibraries(c.metadata, goos, goarch)
	if err != nil {
		return fail(errors.New("Minecraft metadata has unsupported libraries"))
	}
	if !launchPath(cache) || strings.ContainsRune(cache, os.PathListSeparator) ||
		!slices.Equal(cp.Entries, launchClasspath(cache, files, jar)) ||
		filepath.Dir(cp.NativesDir) != cache || !launchNatives.MatchString(filepath.Base(cp.NativesDir)) {
		return fail(errors.New("classpath does not match the prepared Minecraft client"))
	}
	java := "java"
	if goos == "windows" {
		java = "java.exe"
	}
	javaDir := filepath.Dir(filepath.Dir(javaPath))
	if javaPath != filepath.Join(javaDir, "bin", java) || filepath.Dir(javaDir) != cache || !launchJavaDir.MatchString(filepath.Base(javaDir)) {
		return fail(errors.New("Java must be the verified runtime from the launcher cache"))
	}
	if !launchPath(gameDir) || !launchPath(assetsDir) || gameDir == cache || gameDir == assetsDir {
		return fail(errors.New("choose separate absolute game and assets folders"))
	}

	var m launchMetadata
	if json.Unmarshal(c.metadata, &m) != nil {
		return fail(errors.New("invalid Minecraft version metadata"))
	}
	if m.InheritsFrom != nil {
		return fail(errors.New("only complete vanilla Minecraft metadata can be launched"))
	}
	if m.Type != "release" || m.MainClass != launchMainClass || m.JavaVersion.Major < 1 || m.JavaVersion.Major != c.JavaMajor ||
		!launchAssetIndex.MatchString(m.AssetIndex.ID) || m.Assets != m.AssetIndex.ID {
		return fail(errors.New("Minecraft metadata has unsupported launch settings"))
	}

	jvm, game, err := launchTemplates(m, goos, goarch, host != "")
	if err != nil {
		return fail(err)
	}
	// Quick play resolves SRV records only when no port is given.
	address := host
	if strings.Contains(host, ":") {
		address = "[" + host + "]"
	}
	if port != 0 {
		address += ":" + strconv.Itoa(port)
	}
	jvm, err = launchJVMArguments(jvm, cp, files, m.JavaVersion.Major)
	if err != nil {
		return fail(err)
	}
	quickPlay := slices.Contains(game, launchQuickPlay)
	game, err = launchGameArguments(game, map[string]launchOption{
		"--username":       {"${auth_player_name}", identity.name},
		"--version":        {"${version_name}", c.VersionID},
		"--gameDir":        {"${game_directory}", gameDir},
		"--assetsDir":      {"${assets_root}", assetsDir},
		"--assetIndex":     {"${assets_index_name}", m.AssetIndex.ID},
		"--uuid":           {"${auth_uuid}", identity.uuid},
		"--accessToken":    {"${auth_access_token}", identity.accessToken},
		"--userProperties": {"${user_properties}", "{}"},
		"--userType":       {"${user_type}", "msa"},
		"--versionType":    {"${version_type}", m.Type},
		launchQuickPlay:    {"${quickPlayMultiplayer}", address},
		// Optional telemetry IDs, which launchIdentity does not carry.
		"--clientId": {"${clientid}", ""},
		"--xuid":     {"${auth_xuid}", ""},
	})
	if err != nil {
		return fail(err)
	}
	if host != "" && !quickPlay {
		// Releases before 1.20 have no quick play and take these instead.
		if port == 0 {
			port = launchDefaultPort
		}
		game = append(game, "--server", host, "--port", strconv.Itoa(port))
	}

	// Last, so that this error means everything else was accepted.
	logging, err := launchLogging(m.Logging, files, cache)
	if err != nil {
		return fail(err)
	}
	args := append([]string{launchMinMemory, launchMaxMemory}, jvm...)
	args = append(args, logging...)
	args = append(args, launchMainClass)
	args = append(args, game...)
	if goos == "windows" {
		// Bytes plus quotes and a space per argument never undercounts.
		length := len(javaPath) + 3
		for _, arg := range args {
			length += len(arg) + 3
		}
		if length > launchMaxWindowsCommand {
			return fail(errors.New("Minecraft launch command is too long for Windows; use a shorter launcher folder"))
		}
	}
	return launchCommand{program: javaPath, args: args, dir: gameDir}, nil
}

// launchPath accepts clean absolute paths other than a filesystem root.
func launchPath(path string) bool {
	return filepath.IsAbs(path) && filepath.Clean(path) == path && filepath.Dir(path) != path &&
		utf8.ValidString(path) && !strings.ContainsFunc(path, unicode.IsControl)
}

// launchClasspath lists the entries PrepareClasspath returns for files and jar.
func launchClasspath(cache string, files []LibraryFile, jar download) []string {
	var entries []string
	seen := map[string]bool{}
	add := func(sha1 string) {
		if !seen[sha1] {
			seen[sha1] = true
			entries = append(entries, filepath.Join(cache, sha1+".jar"))
		}
	}
	for _, file := range files {
		if !file.Extract {
			add(file.SHA1)
		}
	}
	add(jar.SHA1)
	return entries
}

// launchTemplates returns the JVM and game arguments that apply to this
// platform, with their placeholders still in place.
func launchTemplates(m launchMetadata, goos, goarch string, server bool) (jvm, game []string, err error) {
	if (m.Legacy == nil) == (m.Arguments == nil) {
		return nil, nil, errLaunchArguments
	}
	var arguments struct {
		Game []json.RawMessage `json:"game"`
		JVM  []json.RawMessage `json:"jvm"`
		// Mojang's memory and collector defaults. Game Harbor sets its own.
		UserJVM json.RawMessage `json:"default-user-jvm"`
	}
	if m.Legacy != nil {
		if json.Unmarshal([]byte(launchLegacyJVM), &arguments.JVM) != nil {
			return nil, nil, errLaunchArguments
		}
		game = strings.Fields(*m.Legacy)
	} else {
		if launcherLibStrict(m.Arguments, &arguments) != nil {
			return nil, nil, errLaunchArguments
		}
		if game, err = launchExpand(arguments.Game, goos, goarch, server); err != nil {
			return nil, nil, err
		}
	}
	jvm, err = launchExpand(arguments.JVM, goos, goarch, server)
	return jvm, game, err
}

// launchExpand evaluates conditional arguments. Values that do not apply are
// dropped unread, but every rule must be understood.
func launchExpand(entries []json.RawMessage, goos, goarch string, server bool) ([]string, error) {
	var result []string
	for _, raw := range entries {
		var plain string
		if raw = bytes.TrimSpace(raw); len(raw) > 0 && raw[0] == '"' {
			if json.Unmarshal(raw, &plain) != nil {
				return nil, errLaunchArguments
			}
			result = append(result, plain)
			continue
		}
		var entry struct {
			Rules []json.RawMessage `json:"rules"`
			Value json.RawMessage   `json:"value"`
		}
		if launcherLibStrict(raw, &entry) != nil || len(entry.Rules) == 0 || entry.Value == nil {
			return nil, errLaunchArguments
		}
		allowed := false
		for _, raw := range entry.Rules {
			action, applies, err := launchRule(raw, goos, goarch, server)
			if err != nil {
				return nil, err
			}
			if applies {
				allowed = action == "allow"
			}
		}
		if !allowed {
			continue
		}
		if json.Unmarshal(entry.Value, &plain) == nil && !bytes.Equal(entry.Value, []byte("null")) {
			result = append(result, plain)
			continue
		}
		var values []string
		if launcherLibStrict(entry.Value, &values) != nil {
			return nil, errLaunchArguments
		}
		result = append(result, values...)
	}
	return result, nil
}

func launchRule(raw json.RawMessage, goos, goarch string, server bool) (action string, applies bool, err error) {
	var rule struct {
		Action   string          `json:"action"`
		OS       json.RawMessage `json:"os"`
		Features json.RawMessage `json:"features"`
	}
	if launcherLibStrict(raw, &rule) != nil || (rule.Action != "allow" && rule.Action != "disallow") {
		return "", false, errLaunchArguments
	}
	applies = true
	if rule.OS != nil {
		var system launcherLibRuleOS
		if launcherLibStrict(rule.OS, &system) != nil {
			return "", false, errLaunchArguments
		}
		// Always true on Windows here: Go programs need Windows 10 or newer, and
		// Windows 11 still reports version 10.0.
		if system.Name != nil && *system.Name == "windows" && system.Version != nil && *system.Version == `^10\.` {
			system.Version = nil
		}
		condition, err := json.Marshal(system)
		if err != nil {
			return "", false, errLaunchArguments
		}
		if applies, err = launcherLibRuleApplies(condition, goos, goarch); err != nil {
			return "", false, errLaunchArguments
		}
	}
	if rule.Features != nil {
		var features map[string]*bool
		if launcherLibStrict(rule.Features, &features) != nil || len(features) == 0 {
			return "", false, errLaunchArguments
		}
		for name, want := range features {
			enabled := false
			switch name {
			case launchQuickPlayFeature:
				enabled = server
			case "is_demo_user", "has_custom_resolution", "has_quick_plays_support", "is_quick_play_singleplayer", "is_quick_play_realms":
			default:
				return "", false, errLaunchArguments
			}
			if want == nil {
				return "", false, errLaunchArguments
			}
			applies = applies && *want == enabled
		}
	}
	return rule.Action, applies, nil
}

// launchJVMArguments fills in the JVM arguments Mojang is known to publish.
// Any other flag is refused, since one could load code or change security.
func launchJVMArguments(templates []string, cp Classpath, files []LibraryFile, javaMajor int) ([]string, error) {
	const libraryPath = "-Djava.library.path=${natives_directory}"
	known := map[string]string{
		"-Dminecraft.launcher.brand=${launcher_name}":      "-Dminecraft.launcher.brand=game-harbor",
		"-Dminecraft.launcher.version=${launcher_version}": "-Dminecraft.launcher.version=1",
		"${classpath}": strings.Join(cp.Entries, string(os.PathListSeparator)),
	}
	literals := []string{
		"-cp",
		"-Xss1M",
		"-Dos.name=Windows 10",
		"-Dos.version=10.0",
		"-XX:HeapDumpPath=MojangTricksIntelDriversForPerformance_javaw.exe_minecraft.exe.heapdump",
	}
	// Flags whose value is the following argument, and the only value allowed.
	operands := map[string]string{"-cp": "${classpath}"}

	// Releases on Java 25, such as 26.4.1, give each component its own natives
	// folder, which the component creates. A list may not mix the two layouts.
	split := slices.Contains(templates, libraryPath+"/java")
	if split {
		// PrepareClasspath unpacks into the top folder, where this layout would
		// not find the files. Releases that use it have nothing to unpack.
		if javaMajor < 25 || slices.ContainsFunc(files, func(file LibraryFile) bool { return file.Extract }) {
			return nil, errLaunchArguments
		}
	}
	if javaMajor >= 25 {
		const export = "java.base/jdk.internal.misc=ALL-UNNAMED"
		literals = append(literals, "-XX:StackShadowPages=32", "--enable-native-access=ALL-UNNAMED", "--add-exports", export)
		operands["--add-exports"] = export
	}
	for _, literal := range literals {
		known[literal] = literal
	}
	for _, item := range [][2]string{
		{"-Djava.library.path=", "java"},
		{"-Djna.tmpdir=", "jna"},
		{"-Dorg.lwjgl.system.SharedLibraryExtractPath=", "lwjgl"},
		{"-Dio.netty.native.workdir=", "netty"},
	} {
		property, folder := item[0], item[1]
		if split {
			known[property+"${natives_directory}/"+folder] = property + filepath.Join(cp.NativesDir, folder)
		} else {
			known[property+"${natives_directory}"] = property + cp.NativesDir
		}
	}

	var result []string
	seen := map[string]bool{}
	expected := "" // the value the previous flag still needs
	for _, template := range templates {
		value, ok := known[template]
		if !ok || seen[template] {
			return nil, errLaunchArguments
		}
		isOperand := false
		for _, operand := range operands {
			isOperand = isOperand || template == operand
		}
		if (expected != "" || isOperand) && template != expected {
			return nil, errLaunchArguments
		}
		expected = operands[template]
		seen[template] = true
		result = append(result, value)
	}
	if expected != "" || !seen["${classpath}"] || (!seen[libraryPath] && !split) {
		return nil, errLaunchArguments
	}
	return result, nil
}

// launchOption is the one placeholder a game option may have, and its value.
// An option with an empty value is left out.
type launchOption struct{ placeholder, value string }

func launchGameArguments(templates []string, known map[string]launchOption) ([]string, error) {
	if len(templates)%2 != 0 {
		return nil, errLaunchArguments
	}
	var result []string
	seen := map[string]bool{}
	for i := 0; i < len(templates); i += 2 {
		name := templates[i]
		option, ok := known[name]
		if !ok || seen[name] || templates[i+1] != option.placeholder {
			return nil, errLaunchArguments
		}
		seen[name] = true
		if option.value != "" {
			result = append(result, name, option.value)
		}
	}
	for _, name := range []string{"--username", "--version", "--gameDir", "--assetsDir", "--assetIndex", "--uuid", "--accessToken"} {
		if !seen[name] {
			return nil, errLaunchArguments
		}
	}
	return result, nil
}

// launchLogging returns the option for Mojang's Log4j configuration. Releases
// before 1.18.1 rely on that file to stop chat messages running remote code
// (CVE-2021-44228), so they are refused without a verified copy, which belongs
// in the cache as <sha1>.xml. Log4j 2.17 and newer are safe without it.
func launchLogging(raw json.RawMessage, files []LibraryFile, cache string) ([]string, error) {
	var found, unsafe bool
	for _, file := range files {
		if !strings.HasPrefix(file.Name, "org.apache.logging.log4j:log4j-core:") {
			continue
		}
		found = true
		minor := 0
		if match := launchLog4j.FindStringSubmatch(file.Name); match != nil {
			minor, _ = strconv.Atoi(match[1])
		}
		unsafe = unsafe || minor < 17
	}
	if found && !unsafe {
		return nil, nil
	}

	var logging struct {
		Client struct {
			Argument string `json:"argument"`
			Type     string `json:"type"`
			File     struct {
				ID string `json:"id"`
				download
			} `json:"file"`
		} `json:"client"`
	}
	if raw == nil || launcherLibStrict(raw, &logging) != nil {
		return nil, errLaunchLogging
	}
	file := logging.Client.File
	object := ".mojang.com/v1/objects/" + file.SHA1 + "/" + file.ID
	if logging.Client.Argument != "-Dlog4j.configurationFile=${path}" || logging.Client.Type != "log4j2-xml" ||
		!launchLogID.MatchString(file.ID) || !objectID.MatchString(file.SHA1) || file.Size <= 0 || file.Size > launchMaxLogging ||
		(file.URL != "https://piston-data"+object && file.URL != "https://launcher"+object) {
		return nil, errLaunchLogging
	}
	path := filepath.Join(cache, file.SHA1+".xml")
	// Log4j reads the value as a list of URIs with substitutions. If it cannot
	// find the file it silently uses its unsafe defaults.
	if strings.ContainsAny(path, ",%#?$") {
		return nil, errors.New("this Minecraft version cannot start from a launcher folder containing , % # ? or $")
	}
	before, err := os.Lstat(path)
	if err != nil || !before.Mode().IsRegular() {
		return nil, errLaunchLogging
	}
	f, err := os.Open(path)
	if err != nil {
		return nil, errLaunchLogging
	}
	defer f.Close()
	opened, err := f.Stat()
	if err != nil || !os.SameFile(before, opened) || file.verify(f, io.Discard, file.Size) != nil {
		return nil, errLaunchLogging
	}
	return []string{"-Dlog4j.configurationFile=" + path}, nil
}

// launchServer splits a server address. port is 0 when none was given.
func launchServer(server string) (host string, port int, err error) {
	if server == "" {
		return "", 0, nil
	}
	bad := errors.New("enter a server hostname or a private network address, such as 192.168.1.20:25565")
	if len(server) > 300 {
		return "", 0, bad
	}
	host = server
	var portText string
	var hasPort bool
	if rest, ok := strings.CutPrefix(server, "["); ok {
		host, rest, ok = strings.Cut(rest, "]")
		if !ok || !strings.Contains(host, ":") {
			return "", 0, bad
		}
		if rest != "" {
			if portText, hasPort = strings.CutPrefix(rest, ":"); !hasPort {
				return "", 0, bad
			}
		}
	} else if strings.Count(server, ":") == 1 {
		host, portText, hasPort = strings.Cut(server, ":")
	}
	if hasPort {
		if !launchPort.MatchString(portText) {
			return "", 0, bad
		}
		if port, err = strconv.Atoi(portText); err != nil || port > 65535 {
			return "", 0, bad
		}
	}
	if ip, err := netip.ParseAddr(host); err == nil {
		ip = ip.Unmap()
		if ip.Zone() != "" || (!ip.IsPrivate() && !ip.IsLoopback()) {
			return "", 0, bad
		}
		return ip.String(), port, nil
	}
	if len(host) > 253 {
		return "", 0, bad
	}
	labels := strings.Split(host, ".")
	for _, label := range labels {
		if !launchHostLabel.MatchString(label) {
			return "", 0, bad
		}
	}
	// Resolvers read names such as 134744072 and 0x8.8 as IP addresses.
	if launchNumericLabel.MatchString(labels[len(labels)-1]) {
		return "", 0, bad
	}
	return host, port, nil
}
