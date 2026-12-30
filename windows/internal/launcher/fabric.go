package launcher

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha1"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strconv"
	"strings"
)

const (
	fabricMeta  = "https://meta.fabricmc.net/v2/versions/loader/"
	fabricMaven = "https://maven.fabricmc.net/"
	// Loaders before 0.12 use another main class and more third-party libraries.
	fabricMainClass    = "net.fabricmc.loader.impl.launch.knot.KnotClient"
	fabricMinLoader    = 12
	fabricLoaderModule = "net.fabricmc:fabric-loader"
	fabricMappings     = "net.fabricmc:intermediary"
	// Makes graphics drivers recognize the game. The spaces are Fabric's.
	fabricDriverHint = "-DFabricMcEmu= net.minecraft.client.main.Main "

	fabricMaxProfile   = 1 << 20
	fabricMaxSidecar   = 256
	fabricMaxJar       = 32 << 20
	fabricMaxLibraries = 32
)

var (
	// Betas have a suffix and builds before 0.12 have "+build", so neither match.
	fabricLoaderVersion = regexp.MustCompile(`^0\.(0|[1-9][0-9]{0,2})\.(?:0|[1-9][0-9]{0,2})$`)
	fabricSHA256        = regexp.MustCompile(`^[0-9a-f]{64}$`)

	errFabricProfile = errors.New("Fabric published an unsupported loader profile")
	errFabricCommand = errors.New("Fabric needs the verified vanilla command for this Minecraft client")
)

// fabricLibrary is one entry of a Fabric profile. Fabric leaves the checksums
// out for its loader and mappings, whose SHA-1 is published next to the file.
type fabricLibrary struct {
	Name   string `json:"name"`
	URL    string `json:"url"`
	MD5    string `json:"md5"`
	SHA1   string `json:"sha1"`
	SHA256 string `json:"sha256"`
	SHA512 string `json:"sha512"`
	Size   int64  `json:"size"`

	module string // group:artifact
}

// addFabric turns a vanilla command from planArguments into one that starts the
// same client through Fabric Loader. It downloads files but runs nothing.
//
// loaderVersion must be an exact version such as 0.16.14. cache and c must be the
// ones cmd was planned with. cmd is not modified. Fabric's profile is read again
// for every call, since nothing published could prove an older copy is genuine.
//
// Errors never contain the account or anything else from cmd.
func addFabric(ctx context.Context, cache string, c PreparedClient, loaderVersion string, cmd launchCommand, transport http.RoundTripper) (launchCommand, error) {
	return addFabricFor(runtime.GOOS, runtime.GOARCH, ctx, cache, c, loaderVersion, cmd, transport)
}

func addFabricFor(goos, goarch string, ctx context.Context, cache string, c PreparedClient, loaderVersion string, cmd launchCommand, transport http.RoundTripper) (launchCommand, error) {
	fail := func(err error) (launchCommand, error) { return launchCommand{}, err }
	match := fabricLoaderVersion.FindStringSubmatch(loaderVersion)
	if match == nil {
		return fail(errors.New("choose an exact stable Fabric Loader version such as 0.16.14"))
	}
	if minor, err := strconv.Atoi(match[1]); err != nil || minor < fabricMinLoader {
		return fail(errors.New("Fabric Loader 0.12.0 or newer is required"))
	}
	mapped, ok := fabricGame(c.VersionID)
	if !ok {
		return fail(errors.New("Fabric needs Minecraft 1.14 or newer"))
	}

	// Everything local is checked before the first request.
	if cache == "" {
		return fail(errors.New("choose a launcher cache"))
	}
	cache, err := filepath.Abs(cache)
	if err != nil {
		return fail(errors.New("invalid launcher cache path"))
	}
	jar, err := nativesClient(cache, c)
	if err != nil {
		return fail(errFabricCommand)
	}
	vanilla, err := PlanLibraries(c.metadata, goos, goarch)
	if err != nil {
		return fail(errors.New("Minecraft metadata has unsupported libraries"))
	}
	separator := string(os.PathListSeparator)
	cp := slices.Index(cmd.args, "-cp") + 1
	if cp == 0 || cp == len(cmd.args) || cmd.args[cp] != strings.Join(launchClasspath(cache, vanilla, jar), separator) {
		return fail(errFabricCommand)
	}
	main := slices.Index(cmd.args[cp:], launchMainClass) + cp
	if main < cp {
		return fail(errFabricCommand)
	}

	client := downloadClient(transport)
	raw, err := fabricGet(ctx, client, fabricMeta+c.VersionID+"/"+loaderVersion+"/profile/json", fabricMaxProfile)
	if err != nil {
		return fail(fmt.Errorf("Fabric Loader %s for Minecraft %s: %w", loaderVersion, c.VersionID, err))
	}
	libraries, hint, workaround, err := fabricProfile(raw, c.VersionID, loaderVersion, mapped)
	if err != nil {
		return fail(err)
	}

	root, err := openCache(cache)
	if err != nil {
		return fail(errors.New("could not open the launcher cache"))
	}
	defer root.Close()
	var entries []string
	replaced := map[string]bool{}
	for _, library := range libraries {
		sum, err := library.provision(ctx, client, root)
		if err != nil {
			return fail(fmt.Errorf("Fabric library %s: %w", library.Name, err))
		}
		replaced[library.module] = true
		entries = append(entries, filepath.Join(cache, sum+".jar"))
	}
	// Fabric refuses to start with two copies of ASM, which some Minecraft
	// releases also ship. Like the official launcher, prefer Fabric's version.
	vanilla = slices.DeleteFunc(vanilla, func(file LibraryFile) bool {
		coord, err := launcherLibParseName(file.Name)
		return err == nil && coord.classifier == "" && replaced[coord.group+":"+coord.artifact]
	})
	// The client jar stays last. Fabric finds the game by searching the classpath.
	for _, entry := range launchClasspath(cache, vanilla, jar) {
		if !slices.Contains(entries, entry) {
			entries = append(entries, entry)
		}
	}

	args := slices.Clone(cmd.args[:main])
	args[cp] = strings.Join(entries, separator)
	// Java 8 rejects UseBASE64Intrinsics. Never forward raw provider arguments.
	if workaround && c.JavaMajor >= 11 {
		args = append(args, "-XX:+UnlockDiagnosticVMOptions", "-XX:-UseBASE64Intrinsics")
	}
	if hint {
		args = append(args, fabricDriverHint)
	}
	args = append(args, fabricMainClass)
	args = append(args, cmd.args[main+1:]...)
	if goos == "windows" {
		// The same estimate as planArguments, which measured a shorter command.
		length := len(cmd.program) + 3
		for _, arg := range args {
			length += len(arg) + 3
		}
		if length > launchMaxWindowsCommand {
			return fail(errors.New("Fabric launch command is too long for Windows; use a shorter launcher folder"))
		}
	}
	return launchCommand{program: cmd.program, args: args, dir: cmd.dir}, nil
}

// fabricGame reports whether Fabric supports a release, and whether it needs
// mappings. Releases from 26.1 are not obfuscated and have none.
func fabricGame(version string) (mapped, ok bool) {
	if !releaseID.MatchString(version) {
		return false, false
	}
	parts := strings.Split(version, ".")
	major, _ := strconv.Atoi(parts[0])
	minor, _ := strconv.Atoi(parts[1])
	if major == 1 {
		return true, minor >= 14
	}
	return false, major >= 26
}

// fabricProfile checks a profile and returns its libraries in order. Nothing in
// it is ever copied into the command: hint only selects fabricDriverHint.
func fabricProfile(raw []byte, game, loader string, mapped bool) (libraries []fabricLibrary, hint, workaround bool, err error) {
	var profile struct {
		ID           string            `json:"id"`
		InheritsFrom string            `json:"inheritsFrom"`
		MainClass    string            `json:"mainClass"`
		Legacy       json.RawMessage   `json:"minecraftArguments"`
		Arguments    json.RawMessage   `json:"arguments"`
		Libraries    []json.RawMessage `json:"libraries"`
	}
	if json.Unmarshal(raw, &profile) != nil || profile.ID != "fabric-loader-"+loader+"-"+game ||
		profile.InheritsFrom != game || profile.MainClass != fabricMainClass || profile.Legacy != nil ||
		len(profile.Libraries) == 0 || len(profile.Libraries) > fabricMaxLibraries {
		return nil, false, false, errFabricProfile
	}
	if profile.Arguments != nil {
		var arguments struct {
			Game []json.RawMessage `json:"game"`
			JVM  []string          `json:"jvm"`
		}
		if launcherLibStrict(profile.Arguments, &arguments) != nil || len(arguments.Game) != 0 {
			return nil, false, false, errFabricProfile
		}
		// Recent Fabric metadata includes a HotSpot workaround. Recognize
		// only the exact pair, never arbitrary JVM flags from a pack.
		if len(arguments.JVM) >= 2 && arguments.JVM[0] == "-XX:+UnlockDiagnosticVMOptions" && arguments.JVM[1] == "-XX:-UseBASE64Intrinsics" {
			workaround = true
			arguments.JVM = arguments.JVM[2:]
		}
		if len(arguments.JVM) > 1 {
			return nil, false, false, errFabricProfile
		}
		for _, argument := range arguments.JVM {
			if strings.TrimSpace(argument) != strings.TrimSpace(fabricDriverHint) {
				return nil, false, false, errFabricProfile
			}
			hint = true
		}
	}

	versions := map[string]string{}
	for _, raw := range profile.Libraries {
		var library fabricLibrary
		if launcherLibStrict(raw, &library) != nil || library.URL != fabricMaven || strings.Contains(library.Name, "@") {
			return nil, false, false, errFabricProfile
		}
		coord, err := launcherLibParseName(library.Name)
		if err != nil || coord.classifier != "" || (coord.group != "net.fabricmc" && coord.group != "org.ow2.asm") {
			return nil, false, false, errFabricProfile
		}
		library.SHA1, library.SHA256 = strings.ToLower(library.SHA1), strings.ToLower(library.SHA256)
		if (library.SHA1 != "" && !objectID.MatchString(library.SHA1)) ||
			(library.SHA256 != "" && !fabricSHA256.MatchString(library.SHA256)) ||
			library.Size < 0 || library.Size > fabricMaxJar {
			return nil, false, false, errFabricProfile
		}
		library.module = coord.group + ":" + coord.artifact
		if _, repeated := versions[library.module]; repeated {
			return nil, false, false, errFabricProfile
		}
		versions[library.module] = coord.version
		library.URL += strings.ReplaceAll(coord.group, ".", "/") + "/" + coord.artifact + "/" + coord.version +
			"/" + coord.artifact + "-" + coord.version + ".jar"
		libraries = append(libraries, library)
	}
	mappings, found := versions[fabricMappings]
	if versions[fabricLoaderModule] != loader || (mapped && !found) || (found && mappings != game) {
		return nil, false, false, errFabricProfile
	}
	return libraries, hint, workaround, nil
}

// provision makes sure the cache holds the verified jar as <sha1>.jar, the name
// all launcher libraries use, and returns that SHA-1.
func (l fabricLibrary) provision(ctx context.Context, client *http.Client, root *os.Root) (string, error) {
	if l.SHA1 == "" {
		sidecar, err := fabricGet(ctx, client, l.URL+".sha1", fabricMaxSidecar)
		if err != nil {
			return "", fmt.Errorf("published checksum: %w", err)
		}
		l.SHA1 = strings.ToLower(string(bytes.TrimSpace(sidecar)))
		if !objectID.MatchString(l.SHA1) {
			return "", errors.New("invalid published checksum")
		}
	}
	name := l.SHA1 + ".jar"
	info, err := root.Lstat(name)
	if err == nil {
		if !info.Mode().IsRegular() {
			return "", errors.New("expected a regular launcher cache file")
		}
		f, err := root.Open(name)
		if err != nil {
			return "", err
		}
		opened, statErr := f.Stat()
		raw, readErr := io.ReadAll(io.LimitReader(nativesReader{ctx, f}, fabricMaxJar+1))
		f.Close()
		if err := errors.Join(statErr, readErr); err != nil {
			return "", err
		}
		if !os.SameFile(info, opened) {
			return "", errors.New("launcher cache file changed while opening")
		}
		if l.verify(raw) == nil {
			return l.SHA1, nil
		}
	} else if !os.IsNotExist(err) {
		return "", err
	}

	raw, err := fabricGet(ctx, client, l.URL, fabricMaxJar)
	if err != nil {
		return "", err
	}
	if err := l.verify(raw); err != nil {
		return "", err
	}
	tmp := "." + rand.Text() + ".part"
	f, err := root.OpenFile(tmp, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err != nil {
		return "", err
	}
	defer root.Remove(tmp)
	_, err = f.Write(raw)
	if err == nil {
		err = f.Sync()
	}
	if err = errors.Join(err, f.Close()); err != nil {
		return "", err
	}
	return l.SHA1, root.Rename(tmp, name)
}

func (l fabricLibrary) verify(raw []byte) error {
	short, long := sha1.Sum(raw), sha256.Sum256(raw)
	if len(raw) == 0 || len(raw) > fabricMaxJar || (l.Size != 0 && int64(len(raw)) != l.Size) ||
		hex.EncodeToString(short[:]) != l.SHA1 || (l.SHA256 != "" && hex.EncodeToString(long[:]) != l.SHA256) {
		return errors.New("file does not match Fabric's published size or checksum")
	}
	return nil
}

func fabricGet(ctx context.Context, client *http.Client, url string, limit int64) ([]byte, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return nil, err
	}
	resp, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("unexpected Fabric response (HTTP %d)", resp.StatusCode)
	}
	raw, err := io.ReadAll(io.LimitReader(resp.Body, limit+1))
	if err != nil {
		return nil, err
	}
	if int64(len(raw)) > limit {
		return nil, errors.New("Fabric response is too large")
	}
	return raw, nil
}
