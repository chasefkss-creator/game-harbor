package social

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"time"

	"gameharbor.local/pack-helper/packcheck"
)

// Local display only. Neither the file list nor any instance identifiers may
// be sent to the community. Match refers to checked files, never executability.
type ModComparison struct {
	Profiles           []Installation
	Selected, Required Installation
	State, Note        string
	Issues             []string
	Files              []ModCheck
	Checked            int
}
type ModCheck struct{ Name, Status, Side string }

type compareTarget struct {
	required              Installation
	receipt               string
	files                 []packcheck.Entry
	localArchive, vanilla bool
	guidance, notice      string
}

func ComparePrism(profileID string) (ModComparison, error) {
	return compareLocal(profileID, compareTarget{guidance: "Choose a pack file or review a server invitation to compare your mods."})
}

// PrepareInviteComparison captures the authenticated local state under the
// client lock. Hashing can then run off the UI thread without blocking polls.
func (c *Client) PrepareInviteComparison(q Request, s *Screen) (func() (ModComparison, error), error) {
	if c.Companion || s == nil {
		return nil, denied
	}
	inv, _, e := c.localGame(s, q.ID)
	if e != nil {
		return nil, e
	}
	r := inv.Room
	t := compareTarget{required: Installation{Version: r.Version, Pack: r.Pack}}
	if strings.HasPrefix(r.Session, "GP1.") {
		t.guidance = "Choose Check matching pack to verify this release before comparing files."
		if p := c.pack; p != nil && p.invite == inv {
			p.mu.Lock()
			defer p.mu.Unlock()
			target, e := profileRequirement(inv, &p.status)
			if e == nil && p.info != nil && p.info.Digest == target.digest && p.info.Loader == target.loader && p.info.LoaderVersion == target.version {
				t.required.Pack = prismLabel(p.info.Title + " " + p.info.Version)
				t.required.Loader, t.required.LoaderVersion = target.loader, target.version
				// ReviewInfo is immutable after review and stays alive for this check.
				t.files = p.info.Files
				t.receipt = target.digest
				t.guidance = ""
			}
		}
	} else if target, err := profileRequirement(inv, nil); err == nil {
		t.required.Loader, t.required.LoaderVersion = target.loader, target.version
		t.vanilla = target.loader == "vanilla" && r.Pack == "Vanilla"
		if !t.vanilla {
			t.guidance = "Ask the host for the exact pack file. This invitation specifies the loader but has no client file list."
		}
	} else {
		t.guidance = "Ask the host for the pack and loader versions. This invitation does not specify them."
	}
	return func() (ModComparison, error) { return compareLocal(q.Name, t) }, nil
}
func (c *Client) CompareInvite(q Request, s *Screen) (ModComparison, error) {
	check, e := c.PrepareInviteComparison(q, s)
	if e != nil {
		return ModComparison{}, e
	}
	return check()
}

func compareLocal(profileID string, t compareTarget) (ModComparison, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	out := ModComparison{State: "choose", Required: t.required, Note: "Choose a Prism profile on this computer."}
	stores := []string{managedPrismHome()}
	if runtime.GOOS == "linux" {
		if home, e := os.UserHomeDir(); e == nil {
			stores = append(stores, filepath.Join(home, ".var/app/org.prismlauncher.PrismLauncher/data/PrismLauncher"))
		}
	}
	var selected *os.Root
	seen := map[string]bool{}
	for n, base := range stores {
		dir := compareStore(base)
		if dir == "" || seen[dir] {
			continue
		}
		seen[dir] = true
		if chosen := out.listPrism(ctx, dir, profileID, n != 0); chosen != nil {
			selected = chosen
			defer chosen.Close()
		}
	}
	sort.Slice(out.Profiles, func(i, j int) bool {
		return strings.ToLower(out.Profiles[i].Pack) < strings.ToLower(out.Profiles[j].Pack)
	})
	if profileID == "" {
		if len(out.Profiles) == 0 {
			out.Note = "No Prism profiles found. Open Prism Launcher and create a profile, then check again."
		}
		if len(out.Profiles) >= 200 {
			out.Note = "Showing the first 200 Prism profiles."
		}
		return out, nil
	}
	if selected == nil {
		return ModComparison{}, errors.New("That Prism profile is unavailable. Refresh the list and choose another profile.")
	}
	out.compareFiles(ctx, selected, t)
	return out, nil
}

func compareStore(base string) string {
	if !directStore(base) {
		return ""
	}
	root, e := os.OpenRoot(base)
	if e != nil {
		return ""
	}
	defer root.Close()
	custom := prismField(prismSmall(root, "prismlauncher.cfg"), "InstanceDir")
	if custom == "" {
		custom = "instances"
	}
	if runtime.GOOS == "windows" {
		custom = strings.ReplaceAll(custom, "\\\\", "\\")
		if strings.HasPrefix(custom, "\\") {
			return ""
		}
	}
	if !filepath.IsAbs(custom) {
		custom = filepath.Join(base, custom)
	}
	dir := filepath.Clean(custom)
	if !directStore(dir) {
		return ""
	}
	return dir
}
func directStore(dir string) bool {
	if !filepath.IsAbs(dir) || runtime.GOOS == "windows" && len(filepath.VolumeName(dir)) != 2 {
		return false
	}
	resolved, e := filepath.EvalSymlinks(dir)
	return e == nil && (resolved == filepath.Clean(dir) || runtime.GOOS == "windows" && strings.EqualFold(resolved, filepath.Clean(dir)))
}

// Directory entries are selected by opaque stable keys. A client cannot
// supply a path to read. A symlinked instance never becomes a candidate.
func (out *ModComparison) listPrism(ctx context.Context, dir, id string, flatpak bool) *os.Root {
	root, e := os.OpenRoot(dir)
	if e != nil {
		return nil
	}
	defer root.Close()
	f, e := root.Open(".")
	if e != nil {
		return nil
	}
	defer f.Close()
	entries, e := f.ReadDir(2048)
	if e != nil && e != io.EOF {
		return nil
	}
	var selected *os.Root
	for _, entry := range entries {
		if len(out.Profiles) >= 200 || ctx.Err() != nil {
			break
		}
		name := entry.Name()
		if !entry.IsDir() || entry.Type()&os.ModeSymlink != 0 || !valid(name, 180) || !filepath.IsLocal(name) || strings.ContainsAny(name, "/\\") || strings.HasPrefix(name, ".") {
			continue
		}
		instance, e := root.OpenRoot(name)
		if e != nil {
			continue
		}
		cfg := prismSmall(instance, "instance.cfg")
		if len(cfg) == 0 {
			instance.Close()
			continue
		}
		p := describeProfile(prismSmall(instance, "mmc-pack.json"))
		key := sha256.Sum256([]byte(filepath.Join(dir, name)))
		p.ID = fmt.Sprintf("prism-%x", key[:16])
		p.Pack = prismLabel(prismField(cfg, "name"))
		if p.Pack == "" {
			p.Pack = name
		}
		if flatpak {
			p.Pack += " (Flatpak)"
		}
		out.Profiles = append(out.Profiles, p)
		if p.ID == id {
			selected = instance
			out.Selected = p
		} else {
			instance.Close()
		}
	}
	return selected
}

func describeProfile(raw []byte) Installation {
	var mmc struct {
		Components []struct{ UID, Version string }
	}
	var p Installation
	if json.Unmarshal(raw, &mmc) != nil {
		return p
	}
	target := profileTarget{loader: "vanilla"}
	for _, c := range mmc.Components {
		if c.UID == "net.minecraft" {
			target.game = c.Version
		}
		if kind, ok := loaderFamilies[c.UID]; ok {
			target.loader, target.version = kind, c.Version
		}
	}
	if !componentVersion.MatchString(target.game) || !target.matches(raw) {
		return p
	}
	p.Version, p.Loader, p.LoaderVersion = target.game, target.loader, target.version
	return p
}
