package launcher

import (
	"context"
	"encoding/base64"
	"errors"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"time"
)

//go:generate sh bootstrap/generate.sh

// DirectPlay is a build-time opt-in until the registered desktop app has
// passed live account and multiplayer checks. Invites cannot change it.
var DirectPlay string

const desktopID = "360c8a72-f38c-4902-a7a5-eecd7094634b"

func Enabled() bool {
	return DirectPlay == "test" && runtime.GOARCH == "amd64" && (runtime.GOOS == "windows" || runtime.GOOS == "linux")
}

var ErrPackSpace = errors.New("Free some disk space before installing this Minecraft pack.")

type PlayRequest struct {
	Version, Server, Fabric string
	MemoryGB                int
	ExpectedUUID            string // Set only by the local account chooser.
	// Install may only return the directory of a locally reviewed Fabric pack.
	Install func(context.Context) (string, error)
	Status  func(string)
	// Confirm checks that the user still wants this player and destination.
	Confirm func(context.Context, string) error
}

func openSignIn(address string) error {
	var cmd *exec.Cmd
	if runtime.GOOS == "windows" {
		cmd = exec.Command("rundll32.exe", "url.dll,FileProtocolHandler", address)
	} else {
		cmd = exec.Command("xdg-open", address)
	}
	if err := cmd.Start(); err != nil {
		return err
	}
	done := make(chan error, 1)
	go func() { done <- cmd.Wait() }()
	select {
	case err := <-done:
		return err
	case <-time.After(1200 * time.Millisecond):
		return nil
	}
}

func Play(ctx context.Context, r PlayRequest) error {
	if !Enabled() {
		return errors.New("Direct play is awaiting verification. Choose Prism to play.")
	}
	return playDesktop(ctx, r, openSignIn, http.DefaultTransport)
}

func playDesktop(ctx context.Context, r PlayRequest, browser func(string) error, auth http.RoundTripper) error {
	if !slices.Contains([]int{0, 2, 4, 6, 8}, r.MemoryGB) {
		return errors.New("Choose a supported memory limit.")
	}
	if r.Status == nil || r.Confirm == nil || (r.Fabric != "") != (r.Install != nil) || (!releaseID.MatchString(r.Version) && (r.Server != "" || r.Version != "latest-release")) {
		return errors.New("Choose a supported Minecraft release.")
	}
	if _, _, err := launchServer(r.Server); err != nil {
		return err
	}
	base, err := os.UserCacheDir()
	if err != nil || !filepath.IsAbs(base) {
		return errors.New("No launcher cache is available.")
	}
	cache := filepath.Join(base, "GameHarbor", "launcher")
	r.Status("Sign in to Microsoft in your browser. Return here to confirm the player.")
	ms, err := signInMicrosoft(ctx, desktopID, browser, auth)
	if err != nil {
		return err
	}
	r.Status("Checking Minecraft ownership, profile and multiplayer permissions…")
	checked := time.Now()
	player, err := minecraftAccount(ctx, ms, auth)
	if err != nil {
		return err
	}
	if err := checkLinkedPlayer(r.ExpectedUUID, player); err != nil {
		return err
	}
	r.Status("Checking Minecraft, Java and game assets. The first download can take several minutes.")
	c, err := PrepareClient(ctx, cache, r.Version)
	if err != nil {
		return errors.New("Could not verify that Minecraft release. Check the version and connection.")
	}
	files, err := PlanLibraries(c.metadata, runtime.GOOS, runtime.GOARCH)
	if err != nil || len(files) == 0 || len(files) > 512 {
		return errors.New("Unsupported Minecraft libraries.")
	}
	var size int64
	for _, f := range files {
		size += f.Size
	}
	if size > 2<<30 || provisionLibraries(ctx, cache, files, http.DefaultTransport) != nil || provisionLogging(ctx, cache, c, files, http.DefaultTransport) != nil {
		return errors.New("Could not verify Minecraft libraries or logging settings.")
	}
	java, err := provisionRuntime(ctx, cache, c.metadata, runtime.GOOS, runtime.GOARCH, http.DefaultTransport)
	if err != nil {
		return errors.New("Could not prepare Java. Check free space and your connection.")
	}
	assets, err := provisionAssets(ctx, cache, c)
	if err != nil {
		return errors.New("Could not verify game assets. Check free space and your connection.")
	}
	cp, err := PrepareClasspath(ctx, cache, c, runtime.GOOS, runtime.GOARCH)
	if err != nil {
		return errors.New("Could not verify Minecraft’s classpath.")
	}
	defer os.RemoveAll(cp.NativesDir)
	var dir string
	if r.Install != nil {
		r.Status("Installing and checking your approved Fabric pack…")
		dir, err = r.Install(ctx)
	} else {
		dir, err = vanillaDirectory(c.VersionID)
	}
	if errors.Is(err, ErrPackSpace) {
		return ErrPackSpace
	}
	if err != nil {
		return errors.New("Could not prepare the game folder. Check the pack and free space.")
	}
	// Never construct an OS command containing the real bearer token.
	token := player.accessToken
	player.accessToken = "FROM_STDIN"
	command, err := planArguments(c, cp, java, dir, assets, player, r.Server)
	if err != nil {
		return err
	}
	if r.MemoryGB != 0 {
		idx := slices.Index(command.args, launchMaxMemory)
		if idx < 0 {
			return errLaunchArguments
		}
		command.args[idx] = "-Xmx" + strconv.Itoa(r.MemoryGB) + "G"
	}
	if r.Fabric != "" {
		command, err = addFabric(ctx, cache, c, r.Fabric, command, http.DefaultTransport)
		if err != nil {
			return errors.New("Could not verify this Fabric loader. Choose Prism to play this pack.")
		}
	}
	if time.Since(checked) > 2*time.Minute {
		fresh, e := minecraftAccount(ctx, ms, auth)
		if e != nil {
			return e
		}
		if fresh.uuid != player.uuid || fresh.name != player.name {
			return errors.New("The Minecraft player changed. Sign in again.")
		}
		token = fresh.accessToken
	}
	process, err := gameProcess(command, cp.NativesDir, token)
	if err != nil {
		return err
	}
	confirmCtx, cancel := context.WithTimeout(ctx, 90*time.Second)
	defer cancel()
	if err = r.Confirm(confirmCtx, player.name); err != nil {
		return err
	}
	if confirmCtx.Err() != nil {
		return confirmCtx.Err()
	}
	if process.Start() != nil {
		return errors.New("Java could not start Minecraft.")
	}
	r.Status("Minecraft is running. Keep Game Harbor open while you play.")
	if process.Wait() != nil {
		return errors.New("Minecraft exited unexpectedly. Check the game log before trying again.")
	}
	return nil
}

func vanillaDirectory(version string) (string, error) {
	home, err := os.UserConfigDir()
	if err != nil || !filepath.IsAbs(home) || !releaseID.MatchString(version) {
		return "", errors.New("invalid game folder")
	}
	root, err := openCache(filepath.Join(home, "GameHarbor", "games"))
	if err != nil {
		return "", err
	}
	defer root.Close()
	dir, err := assetDirectory(root, version)
	if err != nil {
		return "", err
	}
	defer dir.Close()
	return dir.Name(), nil
}

func gameProcess(c launchCommand, natives, token string) (*exec.Cmd, error) {
	invalid := errors.New("Could not prepare the private Minecraft launch.")
	cp := slices.Index(c.args, "-cp")
	entry := slices.Index(c.args, launchMainClass)
	if entry < 0 {
		entry = slices.Index(c.args, fabricMainClass)
	}
	if cp < 0 || entry < cp+2 || !launchToken.MatchString(token) || len(token) > 8192 {
		return nil, invalid
	}
	dir, err := os.MkdirTemp(natives, "start-")
	if err != nil {
		return nil, invalid
	}
	data, err := base64.StdEncoding.DecodeString(bootstrapBase64)
	if err != nil || os.WriteFile(filepath.Join(dir, "HarborStart.class"), data, 0600) != nil {
		return nil, invalid
	}
	args := slices.Insert(slices.Clone(c.args), entry, "HarborStart")
	args[cp+1] = dir + string(os.PathListSeparator) + args[cp+1]
	cmd := exec.Command(c.program, args...)
	configureProcess(cmd)
	cmd.Dir = c.dir
	cmd.Stdin = strings.NewReader(token + "\n")
	if runtime.GOOS == "windows" {
		length := len(cmd.Path) + 3
		for _, arg := range args {
			length += len(arg) + 3
		}
		if length > launchMaxWindowsCommand {
			return nil, errors.New("The launcher path is too long for Windows. Choose a shorter cache path.")
		}
	}
	cmd.Env = []string{}
	for _, v := range os.Environ() {
		key, _, _ := strings.Cut(v, "=")
		key = strings.ToUpper(key)
		// Pass only desktop/runtime settings. Build credentials, account
		// tokens and JVM injection options have no place in a modded game.
		switch key {
		case "HOME", "USER", "LOGNAME", "USERPROFILE", "USERNAME", "PATH", "PATHEXT", "TEMP", "TMP", "TMPDIR", "LANG", "LANGUAGE", "TZ", "SYSTEMROOT", "WINDIR", "SYSTEMDRIVE", "COMSPEC", "LOCALAPPDATA", "APPDATA", "PROGRAMDATA", "PROGRAMFILES", "PROGRAMFILES(X86)", "COMMONPROGRAMFILES", "HOMEDRIVE", "HOMEPATH", "PROCESSOR_ARCHITECTURE", "NUMBER_OF_PROCESSORS",
			"DISPLAY", "WAYLAND_DISPLAY", "XAUTHORITY", "XDG_RUNTIME_DIR", "XDG_DATA_HOME", "XDG_CONFIG_HOME", "XDG_CACHE_HOME", "XDG_DATA_DIRS", "XDG_SESSION_TYPE", "XDG_CURRENT_DESKTOP", "DBUS_SESSION_BUS_ADDRESS", "PULSE_SERVER", "PIPEWIRE_REMOTE", "DRI_PRIME", "__NV_PRIME_RENDER_OFFLOAD", "__GLX_VENDOR_LIBRARY_NAME", "__VK_LAYER_NV_OPTIMUS":
		default:
			if !strings.HasPrefix(key, "LC_") {
				continue
			}
		}
		cmd.Env = append(cmd.Env, v)
	}
	return cmd, nil
}

// LocalVersions lists the isolated vanilla game folders on this PC.
func LocalVersions() []string {
	home, err := os.UserConfigDir()
	if err != nil || !filepath.IsAbs(home) {
		return nil
	}
	path := filepath.Join(home, "GameHarbor", "games")
	if st, e := os.Lstat(path); e != nil || !st.IsDir() {
		return nil
	}
	entries, err := os.ReadDir(path)
	if err != nil {
		return nil
	}
	var versions []string
	for _, entry := range entries {
		if entry.IsDir() && entry.Type()&os.ModeSymlink == 0 && releaseID.MatchString(entry.Name()) {
			versions = append(versions, entry.Name())
		}
	}
	return versions
}
