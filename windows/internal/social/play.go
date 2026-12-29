package social

import (
	"encoding/json"
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
)

// A launcher choice belongs to the local device. Never send the instance
// names, configuration, or launch arguments to a community service.
type Installation struct{ ID, Version, Pack string }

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
func matchingProfiles(dir, version string) []Installation {
	var result []Installation
	if version == "" {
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
		root.Close()
		var manifest struct {
			Components []struct{ UID, Version string }
		}
		if len(cfg) == 0 || json.Unmarshal(pack, &manifest) != nil {
			continue
		}
		for _, component := range manifest.Components {
			if component.UID == "net.minecraft" && component.Version == version {
				result = append(result, Installation{id, version, prismField(cfg, "ManagedPackVersionName")})
				break
			}
		}
	}
	return result
}
func (c *Client) playLocal(q Request, s *Screen) error {
	for _, invite := range s.Invites {
		if invite.ID != q.ID || !invite.Accepted || invite.Room.Game != "Minecraft" || !invite.Room.Relay || invite.Recipient == "" || invite.To != s.Me.Name {
			continue
		}
		bridge := c.streams[invite.ID]
		if bridge == nil || bridge.listener == nil {
			return errors.New("Accept the invite on this computer first.")
		}
		exe, dir := prismLocation()
		if exe == "" {
			return errors.New("Install Prism Launcher on this computer first.")
		}
		s.Profiles = matchingProfiles(dir, invite.Room.Version)
		if q.Op == "matches" {
			return nil
		}
		for _, p := range s.Profiles {
			if p.ID == q.Name {
				// Ignore every caller-supplied address. Only use our own relay listener.
				cmd := exec.Command(exe, "--launch", p.ID, "--server", bridge.listener.Addr().String())
				cmd.Env = []string{}
				for _, item := range os.Environ() {
					key, _, _ := strings.Cut(item, "=")
					if !strings.EqualFold(key, "GAME_HARBOR_CURSEFORGE_KEY") {
						cmd.Env = append(cmd.Env, item)
					}
				}
				if err := cmd.Start(); err != nil {
					return errors.New("Unable to open Prism Launcher.")
				}
				go cmd.Wait()
				return nil
			}
		}
		return errors.New("Choose a matching profile installed on this PC.")
	}
	return errors.New("The invitation has closed or belongs to another device.")
}
