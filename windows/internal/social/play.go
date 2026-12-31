package social

import (
	"encoding/json"
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
)

// A launcher choice belongs to the local device. Never send the instance
// names, configuration, or launch arguments to a community service.
type Installation struct {
	ID, Version, Pack, Loader, LoaderVersion string
	VerifiedRelease                          bool
	Technic                                  string `json:",omitempty"`
}

// Only the locally reviewed archive can define the loader for an automatic
// install. A client-only pack can target a vanilla server with a modded client.
type profileTarget struct{ game, loader, version, digest, technic string }

var loaderFamilies = map[string]string{
	"net.fabricmc.fabric-loader": "fabric",
	"net.minecraftforge":         "forge",
	"net.neoforged":              "neoforge",
	"org.quiltmc.quilt-loader":   "quilt",
}
var componentVersion = regexp.MustCompile("^[A-Za-z0-9][A-Za-z0-9._+~-]{0,47}$")

func validLoader(family, version string) bool {
	switch family {
	case "", "vanilla":
		return version == ""
	case "fabric", "forge", "neoforge", "quilt":
		return componentVersion.MatchString(version)
	}
	return false
}

func profileRequirement(i Invite, job *PackProgress) (profileTarget, error) {
	r := i.Room
	t := profileTarget{game: r.Version, loader: r.Loader, version: r.LoaderVersion}
	custom := i.CustomDigest != ""
	if custom || strings.HasPrefix(r.Session, "GP1.") {
		if job == nil || job.ID != i.ID || job.Custom != custom || (job.State != "review" && job.State != "installed") || !packHashFormat.MatchString(job.receipt) {
			return profileTarget{}, errors.New("Choose Check matching pack first so Game Harbor can verify this release.")
		}
		if custom {
			if !validCustomInvite(i) || job.receipt != i.CustomDigest || job.Loader != r.Loader || job.LoaderVersion != r.LoaderVersion {
				return profileTarget{}, invalidPack
			}
		} else if !sessionPin.MatchString(r.Session) {
			return profileTarget{}, invalidPack
		}
		t.loader, t.version, t.digest = job.Loader, job.LoaderVersion, job.receipt
		if t.version == "" && t.loader == "fabric" {
			t.version = job.Fabric
		}
		if t.loader == "vanilla" || t.version == "" {
			return profileTarget{}, invalidPack
		}
	} else if t.loader == "" && r.Pack == "Vanilla" {
		t.loader = "vanilla"
	}
	t.technic = technicRelease(r)
	if strings.HasPrefix(r.Session, "GT1.") && verifiedTechnic(r) == "" {
		return profileTarget{}, errors.New("The Technic release does not match this invitation. Ask the host for a new one.")
	}
	if t.game == "" || t.loader == "" || !validLoader(t.loader, t.version) {
		return profileTarget{}, errors.New("The invitation is missing loader details. Ask the host which profile to use and copy the join details.")
	}
	return t, nil
}

func (t profileTarget) matches(data []byte) bool {
	var manifest struct {
		Components []struct {
			UID, Version, CachedVersion string
			Disabled                    bool
			CachedRequires              []struct{ UID, Equals string }
		}
	}
	if t.loader == "" || t.game == "" || !validLoader(t.loader, t.version) || json.Unmarshal(data, &manifest) != nil {
		return false
	}
	game, family, version := "", "vanilla", ""
	for _, c := range manifest.Components {
		if c.Disabled || c.CachedVersion != "" && c.CachedVersion != c.Version {
			return false
		}
		switch c.UID {
		case "net.minecraft":
			if game != "" || c.Version != t.game {
				return false
			}
			game = c.Version
		case "net.fabricmc.intermediary":
			if c.Version != t.game || (t.loader != "fabric" && t.loader != "quilt") {
				return false
			}
		case "org.lwjgl3", "org.lwjgl": // libraries, not mod loaders
		default:
			kind, ok := loaderFamilies[c.UID]
			if !ok || family != "vanilla" || c.Version == "" {
				return false
			}
			family, version = kind, c.Version
		}
		for _, d := range c.CachedRequires {
			if d.UID == "net.minecraft" && d.Equals != "" && d.Equals != t.game {
				return false
			}
		}
	}
	return game == t.game && family == t.loader && version == t.version
}

func prismLocation() (string, string) {
	base, err := os.UserConfigDir()
	if err != nil {
		return "", ""
	}
	var programs []string
	if runtime.GOOS == "windows" {
		base = filepath.Join(base, "PrismLauncher")
		for _, prefix := range []string{os.Getenv("LOCALAPPDATA"), os.Getenv("ProgramFiles")} {
			if !filepath.IsAbs(prefix) {
				continue
			}
			for _, sub := range []string{"Programs/PrismLauncher", "PrismLauncher", "Prism Launcher", "Programs/Prism Launcher"} {
				programs = append(programs, filepath.Join(prefix, sub, "prismlauncher.exe"))
			}
		}
		if folder := PrismInstallFolder(); folder != "" {
			programs = append(programs, filepath.Join(folder, "prismlauncher.exe"))
		}
	} else {
		base = os.Getenv("XDG_DATA_HOME")
		if base == "" {
			home, e := os.UserHomeDir()
			if e != nil {
				return "", ""
			}
			base = filepath.Join(home, ".local", "share")
		}
		base = filepath.Join(base, "PrismLauncher")
		programs = []string{"/usr/bin/prismlauncher", "/usr/local/bin/prismlauncher"}
	}
	if !filepath.IsAbs(base) {
		return "", ""
	}
	instances := filepath.Join(base, "instances")
	if root, e := os.OpenRoot(base); e == nil {
		defer root.Close()
		value := prismField(prismSmall(root, "prismlauncher.cfg"), "InstanceDir")
		if value != "" {
			value = filepath.FromSlash(strings.ReplaceAll(value, `\\`, `\`))
			if !filepath.IsAbs(value) {
				value = filepath.Join(base, value)
			}
			if runtime.GOOS == "windows" && len(filepath.VolumeName(value)) != 2 {
				return "", ""
			}
			instances = value
		}
	}
	for _, exe := range programs {
		if st, e := os.Stat(exe); e == nil && st.Mode().IsRegular() {
			return exe, instances
		}
	}
	return "", instances
}
func prismSmall(root *os.Root, path string) []byte {
	info, err := root.Lstat(path)
	if err != nil || !info.Mode().IsRegular() || info.Size() > 1<<20 {
		return nil
	}
	f, e := root.Open(path)
	if e != nil {
		return nil
	}
	defer f.Close()
	b, _ := io.ReadAll(io.LimitReader(f, 1<<20))
	return b
}
func prismField(raw []byte, k string) string {
	for _, line := range strings.Split(string(raw), "\n") {
		if name, v, ok := strings.Cut(line, "="); ok && strings.TrimSpace(name) == k {
			return strings.Trim(strings.TrimSpace(v), "\"")
		}
	}
	return ""
}
func matchingProfiles(dir string, target profileTarget) []Installation {
	var result []Installation
	if target.game == "" {
		return nil
	}
	entries, e := os.ReadDir(dir)
	if e != nil {
		return nil
	}
	for _, entry := range entries {
		id := entry.Name()
		if !entry.IsDir() || !valid(id, 180) || strings.HasPrefix(id, "-") || strings.ContainsAny(id, "/\\\r\n") {
			continue
		}
		root, err := os.OpenRoot(filepath.Join(dir, id))
		if err != nil {
			continue
		}
		cfg := prismSmall(root, "instance.cfg")
		pack := prismSmall(root, "mmc-pack.json")

		if target.technic != "" && string(prismSmall(root, "harbor.technic")) != target.technic {
			root.Close()
			continue
		}
		verified := target.digest != "" && string(prismSmall(root, "harbor.sha512")) == target.digest
		root.Close()
		if len(cfg) == 0 || !target.matches(pack) || target.digest != "" && !verified {
			continue
		}
		name := prismField(cfg, "ManagedPackVersionName")
		if target.technic != "" {
			name = prismField(cfg, "name")
		}
		result = append(result, Installation{ID: id, Version: target.game, Pack: name, Loader: target.loader, LoaderVersion: target.version, VerifiedRelease: verified, Technic: target.technic})

	}
	return result
}

// Prism may hand the command to an existing process, or the user may
// cancel sign-in. Even a successful exit proves neither game start nor join.
type PrismLaunch struct {
	ID, Instance, Player string
	Failed               bool
}
type prismRequest struct {
	invite Invite
	status PrismLaunch
	done   chan error
}

func (c *Client) syncLaunch(s *Screen) {
	p := c.launch
	if p == nil {
		return
	}
	if i, _, err := c.localGame(s, p.invite.ID); err != nil || i != p.invite {
		c.launch = nil
		return
	}
	select {
	case err := <-p.done:
		p.status.Failed = err != nil
		p.done = nil
	default:
	}
	status := p.status
	s.PrismLaunch = &status
}

func prismPlayer(value string) (string, error) {
	name := strings.Trim(value, " ")
	if name != "" && !mc.MatchString(name) {
		return "", errors.New("Enter a Minecraft Java name with 3–16 letters, numbers or underscores, or leave it blank for Prism’s default.")
	}
	return name, nil
}

func prismJoinCommand(exe, instance, dest, player string) *exec.Cmd {
	args := []string{"--launch", instance, "--server", dest}
	if player != "" {
		args = append(args, "--profile", player)
	}
	return exec.Command(exe, args...)
}

func (c *Client) playLocal(q Request, s *Screen) error {
	exe, dir := prismLocation()
	return c.playPrism(q, s, exe, dir)
}

func (c *Client) playPrism(q Request, s *Screen, exe, dir string) error {
	invite, dest, err := c.localGame(s, q.ID)
	if err != nil {
		return err
	}
	target, err := profileRequirement(invite, s.PackJob)
	if err != nil {
		return err
	}
	// A custom pack has no public release to select manually. Only syncPack
	// may launch the profile from this device's approved install, on a fresh poll.
	if invite.CustomDigest != "" && (q.Op != "launchPack" || c.pack == nil || s.PackJob != &c.pack.status) {
		return errors.New("Review the custom pack and approve setup before joining.")
	}
	if verifiedTechnic(invite.Room) != "" && (q.Op != "launchPack" || s.PackJob == nil || s.PackJob.ID != invite.ID || s.PackJob.Profile != q.Name) {
		return errors.New("Check the matching pack before joining.")
	}
	if exe == "" {
		if q.Op == "matches" && target.technic != "" {
			s.NeedPrism = true
			return nil
		}
		return errors.New("Install Prism Launcher on this computer first.")
	}
	s.Profiles = matchingProfiles(dir, target)
	if q.Op == "matches" {
		return nil
	}
	for _, p := range s.Profiles {
		if p.ID == q.Name {
			if verifiedTechnic(invite.Room) != "" && !safeTechnicProfile(dir, p.ID, target.technic) {
				return errors.New("The Prism profile changed. Review this pack again.")
			}
			player, err := prismPlayer(q.PrismPlayer)
			if err != nil {
				return err
			}
			if target.digest != "" {
				if c.pack == nil || c.pack.invite != invite {
					return denied
				}
				if q.Op == "play" {
					return c.pack.checkSelection(dir, p.ID, player, s)
				}
				if q.Op != "launchPack" || s.PackJob.Profile != p.ID || s.PackJob.State != "installed" {
					return denied
				}
				if invite.CustomDigest != "" && !c.pack.customProfileReady(dir, p.ID) {
					return errors.New("The custom profile could not be verified. Check the matching pack again.")
				}
			}
			// Only localGame can supply a validated home address or relay listener.
			cmd := prismJoinCommand(exe, p.ID, dest, player)
			cmd.Env = []string{}
			for _, item := range os.Environ() {
				key, _, _ := strings.Cut(item, "=")
				if !strings.EqualFold(key, "GAME_HARBOR_CURSEFORGE_KEY") {
					cmd.Env = append(cmd.Env, item)
				}
			}
			if err := prepareGuestLaunch(cmd, dir, p.ID); err != nil {
				return err
			}
			if err := cmd.Start(); err != nil {
				return errors.New("Unable to open Prism Launcher.")
			}
			done := make(chan error, 1)
			go func() { done <- cmd.Wait() }()
			c.launch = &prismRequest{invite: invite, status: PrismLaunch{ID: invite.ID, Instance: p.ID, Player: player}, done: done}
			c.syncLaunch(s)
			return nil
		}
	}
	return errors.New("The profile no longer matches. Check the pack again or install a fresh profile.")
}
