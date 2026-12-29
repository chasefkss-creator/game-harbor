package social

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path"
	"strings"

	"gameharbor.local/pack-helper/packcheck"
)

func loaderDisplay(p Installation) string {
	label := map[string]string{"forge": "Forge", "neoforge": "NeoForge", "fabric": "Fabric", "vanilla": "Vanilla", "quilt": "Quilt"}[p.Loader]
	return strings.TrimSpace(label + " " + p.LoaderVersion)
}
func (out *ModComparison) compareFiles(ctx context.Context, root *os.Root, t compareTarget) {
	need, have := out.Required, out.Selected
	mismatch, unknown := false, false
	if have.Version == "" {
		out.Issues = append(out.Issues, "Prism’s component list is incomplete or ambiguous. Check the version settings in Prism.")
		unknown = true
	} else {
		if need.Version != "" && need.Version != have.Version {
			out.Issues = append(out.Issues, fmt.Sprintf("Your profile uses Minecraft %s. Choose Minecraft %s.", have.Version, need.Version))
			mismatch = true
		}
		if need.Loader != "" && (need.Loader != have.Loader || need.LoaderVersion != have.LoaderVersion) {
			out.Issues = append(out.Issues, "Your profile uses "+loaderDisplay(have)+". Choose "+loaderDisplay(need)+".")
			mismatch = true
		}
	}
	if t.receipt != "" {
		receipt := string(prismSmall(root, "harbor.sha512"))
		out.Selected.VerifiedRelease = receipt == t.receipt && !t.localArchive
		if packHashFormat.MatchString(receipt) && receipt != t.receipt {
			out.Issues = append(out.Issues, "The original pack receipt belongs to a different release.")
			mismatch = true
		} else if receipt != t.receipt && !t.localArchive {
			out.Issues = append(out.Issues, "This profile has no matching Game Harbor release receipt. Choose Install & join for a separate checked profile.")
			unknown = true
		}
	}
	if t.guidance != "" {
		unknown = true
		out.Issues = append(out.Issues, t.guidance)
	}
	if (len(t.files) > 0 || t.receipt != "") && !checkIndexPaths(t.files) {
		out.State = "unknown"
		out.Note = "The pack contains files that cannot be checked safely."
		return
	}
	base, e := gameFolder(root)
	if e != nil {
		unknown = true
		out.Issues = append(out.Issues, e.Error())
	} else {
		if base != nil {
			defer base.Close()
		}
		seen := map[string]bool{}
		for i := range t.files {
			item := &t.files[i]
			if item.Env["client"] == "unsupported" {
				continue
			}
			seen[item.Path] = true
			side := "required"
			if item.Env["client"] == "optional" {
				side = "optional"
			} else if item.Env["server"] == "unsupported" {
				side = "client-only"
			}
			status, checked := compareOne(ctx, base, item)
			if status == "missing" && side == "optional" {
				status = "optional"
			}
			out.Files = append(out.Files, ModCheck{Name: path.Base(item.Path), Side: side, Status: status})
			if checked {
				out.Checked++
			}
			if status == "unknown" || status == "changed" && side == "optional" {
				unknown = true
			}
			if side != "optional" && (status == "changed" || status == "missing") {
				mismatch = true
			}
		}
		if !out.extraMods(base, seen) {
			unknown = true
		}
	}
	switch {
	case mismatch:
		out.State = "mismatch"
		out.Note = "The selected profile differs from the pack. Choose another profile or set up a fresh copy."
	case unknown:
		out.State = "unknown"
		out.Note = "Some details could not be confirmed. Check the items below."
	default:
		out.State = "match"
		out.Note = "The Minecraft version, loader and required listed files match. Settings and overrides were not checked."
		if t.vanilla {
			out.Note = "Minecraft and the Vanilla profile match. No extra active mods were found."
		}
	}
	if t.notice != "" {
		out.Note += " " + t.notice
	}
	if t.localArchive {
		out.Note += " Compared with your local file only. The publisher was not verified."
	}
	if ctx.Err() != nil {
		out.Issues = append(out.Issues, "The scan timed out. Close busy programs and check again.")
	}
}

func gameFolder(instance *os.Root) (*os.Root, error) {
	invalid := errors.New("Check the Minecraft folder in Prism. Linked, unreadable or duplicate folders cannot be compared.")
	folder := ""
	for _, name := range []string{"minecraft", ".minecraft"} {
		st, e := instance.Lstat(name)
		if os.IsNotExist(e) {
			continue
		}
		if e != nil || !st.IsDir() || folder != "" {
			return nil, invalid
		}
		folder = name
	}
	if folder == "" {
		return nil, nil
	}
	base, e := instance.OpenRoot(folder)
	if e != nil {
		return nil, invalid
	}
	return base, nil
}

func compareOne(ctx context.Context, root *os.Root, item *packcheck.Entry) (string, bool) {
	if ctx.Err() != nil {
		return "unknown", false
	}
	if root == nil {
		return "missing", false
	}
	st, e := root.Lstat(path.Dir(item.Path))
	if os.IsNotExist(e) {
		return "missing", false
	}
	if e != nil || !st.IsDir() {
		return "unknown", false
	}
	st, e = root.Lstat(item.Path)
	if os.IsNotExist(e) {
		return "missing", false
	}
	if e != nil || !st.Mode().IsRegular() {
		return "unknown", false
	}
	if st.Size() != item.Size {
		return "changed", false
	}
	f, e := root.Open(item.Path)
	if e != nil {
		return "unknown", false
	}
	defer f.Close()
	opened, e := f.Stat()
	if e != nil || !os.SameFile(st, opened) {
		return "unknown", false
	}
	err := verifyPackStream(ctx, item, f, io.Discard)
	after, e := root.Lstat(item.Path)
	if ctx.Err() != nil || e != nil || !os.SameFile(st, after) || st.Size() != after.Size() || st.ModTime() != after.ModTime() {
		return "unknown", false
	}
	if err != nil {
		return "changed", true
	}
	return "match", true
}

func (out *ModComparison) extraMods(base *os.Root, seen map[string]bool) bool {
	if base == nil {
		return true
	}
	st, e := base.Lstat("mods")
	if os.IsNotExist(e) {
		return true
	}
	if e != nil || !st.IsDir() {
		out.Issues = append(out.Issues, "The mods folder is linked or unreadable.")
		return false
	}
	dir, e := base.Open("mods")
	if e != nil {
		out.Issues = append(out.Issues, "Cannot read the mods folder.")
		return false
	}
	defer dir.Close()
	items, e := dir.ReadDir(2001)
	if e != nil && e != io.EOF || len(items) > 2000 {
		out.Issues = append(out.Issues, "Too many files or an unreadable mods folder. Check this profile in Prism.")
		return false
	}
	clean := true
	for _, f := range items {
		name := f.Name()
		// Prism's download metadata is not a mod. Never exempt a link.
		if name == ".index" && f.IsDir() && f.Type()&os.ModeSymlink == 0 {
			continue
		}
		if seen["mods/"+name] || (!strings.HasSuffix(strings.ToLower(name), ".jar") && !f.IsDir() && f.Type()&os.ModeSymlink == 0) {
			continue
		}
		if !valid(name, 220) {
			name = "Unrecognized file"
		}
		out.Files = append(out.Files, ModCheck{Name: name, Side: "unknown", Status: "unknown"})
		clean = false
	}
	if !clean && len(seen) > 0 {
		out.Issues = append(out.Issues, "Extra mods or folders are present. Check them with the host before joining.")
	}
	return clean
}
