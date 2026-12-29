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
}

// Only the locally reviewed archive can define the loader for an automatic
// install. A client-only pack can target a vanilla server with a modded client.
type profileTarget struct{ game, loader, version, digest string }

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
	if strings.HasPrefix(r.Session, "GP1.") {
		if !sessionPin.MatchString(r.Session) || job == nil || job.ID != i.ID || (job.State != "review" && job.State != "installed") || !packHashFormat.MatchString(job.receipt) {
			return profileTarget{}, errors.New("Choose Check matching pack first so Game Harbor can verify this release.")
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

		verified := target.digest != "" && string(prismSmall(root, "harbor.sha512")) == target.digest
		root.Close()
		if len(cfg) == 0 || !target.matches(pack) || target.digest != "" && !verified {
			continue
		}
		result = append(result, Installation{ID: id, Version: target.game, Pack: prismField(cfg, "ManagedPackVersionName"), Loader: target.loader, LoaderVersion: target.version, VerifiedRelease: verified})

	}
	return result
}
func (c *Client) playLocal(q Request, s *Screen) error {
	invite, dest, err := c.localGame(s, q.ID)
	if err != nil {
		return err
	}
	exe, dir := prismLocation()
	if exe == "" {
		return errors.New("Install Prism Launcher on this computer first.")
	}
	target, err := profileRequirement(invite, s.PackJob)
	if err != nil {
		return err
	}
	s.Profiles = matchingProfiles(dir, target)
	if q.Op == "matches" {
		return nil
	}
	for _, p := range s.Profiles {
		if p.ID == q.Name {
			// Ignore every caller-supplied address. Only use our own relay listener.
			cmd := exec.Command(exe, "--launch", p.ID, "--server", dest)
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
			go cmd.Wait()
			return nil
		}
	}
	return errors.New("The profile no longer matches. Check the pack again or install a fresh profile.")
}
