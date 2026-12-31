package social

import (
	"context"
	"encoding/json"
	"io"
	"io/fs"
	"maps"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"

	"gameharbor.local/pack-helper/packcheck"
)

// Earlier custom installs are remembered only on this device, outside the
// Prism profile so exporting a profile never carries them. They describe files
// for a review and locate bytes to copy. They never approve or launch anything.
const priorInstallFile = "custom-installs.json"
const priorInstallLimit = 12
const priorInstallBytes = 8 << 20
const guestScope = "guest"

var priorInstallMu sync.Mutex // friend and guest setups share the file
var priorSHA1 = regexp.MustCompile("^[0-9a-f]{40}$")
var priorProfile = regexp.MustCompile("^GameHarbor-([0-9a-f]{16})-[A-Z2-7]{26,64}$")

type priorFile struct {
	Path, Project, SHA1, SHA512 string
	Size                        int64
}

type priorInstall struct {
	Scope                                        string
	Profile, Digest, Game, Loader, LoaderVersion string
	At                                           int64
	Files                                        []priorFile
}

type packChange struct{ From, To string }

// packUpdate compares one earlier approved mod list with the reviewed one.
type packUpdate struct {
	Extras           *updateExtras `json:",omitempty"`
	Profile, Runtime string
	RuntimeTo        string `json:",omitempty"` // set when the game or loader changed
	At               int64
	Added, Removed   []string     `json:",omitempty"`
	Updated          []packChange `json:",omitempty"`
	Same             int
	Changed          int `json:",omitempty"` // files edited on this PC since that install
}

// installScope groups installs by the pinned community and both account names,
// without saving any of them. Invitations carry no stable world ID, so a scope
// means "same host" and never "same server". Guest links identify no host.
func installScope(s *Screen, i Invite) string {
	if i.guest {
		return guestScope
	}
	if s.pin == "" || s.Me.Name == "" || i.From == "" {
		return ""
	}
	return hash(strings.Join([]string{"friend", s.pin, s.Me.Name, i.From}, "\x00"))
}

func (f priorFile) entry() *packcheck.Entry {
	e := &packcheck.Entry{Path: f.Path, Size: f.Size}
	e.Hashes.SHA1, e.Hashes.SHA512 = f.SHA1, f.SHA512
	return e
}

func (f priorFile) valid() bool {
	return strings.HasPrefix(f.Path, "mods/") && strings.HasSuffix(strings.ToLower(f.Path), ".jar") && priorSHA1.MatchString(f.SHA1) && fs.ValidPath(f.Path) && filepath.IsLocal(f.Path) && strings.Count(f.Path, "/") == 1 && !strings.ContainsAny(f.Path, "\\:\x00") &&
		packHashFormat.MatchString(f.SHA512) && f.Size > 0 && f.Size <= 256<<20
}

func (p priorInstall) valid() bool {
	m := priorProfile.FindStringSubmatch(p.Profile)
	return m != nil && packHashFormat.MatchString(p.Digest) && m[1] == p.Digest[:16] && len(p.Files) > 0 && len(p.Files) <= 1500 &&
		!slices.ContainsFunc(p.Files, func(f priorFile) bool { return !f.valid() })
}

func runtimeLabel(game, loader, version string) string {
	return "Minecraft " + game + " · " + loader + " " + version
}

// plannedFiles lists exactly the downloads the installer would place.
func plannedFiles(plan packPlan) []priorFile {
	var files []priorFile
	for _, name := range slices.Sorted(maps.Keys(plan)) {
		e := plan[name].remote
		if e == nil {
			continue
		}
		f := priorFile{Path: strings.TrimPrefix(name, "minecraft/"), SHA1: strings.ToLower(e.Hashes.SHA1), SHA512: strings.ToLower(e.Hashes.SHA512), Size: e.Size}
		if len(e.Downloads) == 1 {
			if u, err := url.Parse(e.Downloads[0]); err == nil {
				f.Project, _, _ = strings.Cut(strings.TrimPrefix(u.Path, "/data/"), "/")
			}
		}
		files = append(files, f)
	}
	return files
}

// readPriorInstalls returns oldest first. Anything unexpected is ignored.
func readPriorInstalls(home string) []priorInstall {
	if !filepath.IsAbs(home) {
		return nil
	}
	name := filepath.Join(home, priorInstallFile)
	if st, err := os.Lstat(name); err != nil || !st.Mode().IsRegular() || st.Size() > priorInstallBytes {
		return nil
	}
	raw, err := os.ReadFile(name)
	var list []priorInstall
	if err != nil || json.Unmarshal(raw, &list) != nil {
		return nil
	}
	return slices.DeleteFunc(list, func(p priorInstall) bool { return !p.valid() })
}

// rememberInstall runs only after the installed profile passed verification.
func rememberInstall(home, scope, profile, game string, info *packcheck.ReviewInfo) error {
	plan, err := planClientPack(game, info)
	if err != nil {
		return err
	}
	next := priorInstall{Scope: scope, Profile: profile, Digest: info.Digest, Game: game, Loader: info.Loader, LoaderVersion: info.LoaderVersion, At: time.Now().Unix(), Files: plannedFiles(plan)}
	if !filepath.IsAbs(home) || !next.valid() {
		return invalidPack
	}
	priorInstallMu.Lock()
	defer priorInstallMu.Unlock()
	list := slices.DeleteFunc(readPriorInstalls(home), func(p priorInstall) bool { return p.Profile == profile && p.Scope == scope })
	list = append(list, next)
	return save(filepath.Join(home, priorInstallFile), list[max(0, len(list)-priorInstallLimit):])
}

// priorSources maps a SHA-512 to places that once held those bytes, newest
// first. Every use must hash the file again against the new pack's entry.
func priorSources(list []priorInstall) map[string][]string {
	sources := map[string][]string{}
	for _, p := range slices.Backward(list) {
		for _, f := range p.Files {
			sources[f.SHA512] = append(sources[f.SHA512], p.Profile+"/minecraft/"+f.Path)
		}
	}
	return sources
}

// localChanges counts edited, missing and extra mods in an earlier profile.
func (p priorInstall) localChanges(ctx context.Context, instances *os.Root) (int, bool) {
	if st, err := instances.Lstat(p.Profile); err != nil || !st.IsDir() {
		return 0, false
	}
	dir, err := instances.OpenRoot(p.Profile)
	if err != nil {
		return 0, false
	}
	defer dir.Close()
	if string(prismSmall(dir, "harbor.sha512")) != p.Digest {
		return 0, false
	}
	changed := 0
	known := map[string]bool{}
	for _, f := range p.Files {
		known[f.Path] = true
		if !copyPackLocal(ctx, dir, "minecraft/"+f.Path, f.entry(), io.Discard) {
			changed++
		}
	}
	entries, _ := fs.ReadDir(dir.FS(), "minecraft/mods")
	for _, d := range entries {
		name := strings.TrimSuffix(strings.ToLower(d.Name()), ".disabled")
		if strings.HasSuffix(name, ".jar") && !known["mods/"+d.Name()] {
			changed++
		}
	}
	return changed, ctx.Err() == nil
}

// comparePrior pairs a changed file by path, then by its Modrinth project.
// Several unmatched files from one project stay separate instead of guessing.
func comparePrior(before, after []priorFile) (u packUpdate) {
	old, next := map[string]priorFile{}, map[string]priorFile{}
	for _, f := range before {
		old[f.Path] = f
	}
	for _, f := range after {
		next[f.Path] = f
	}
	var gone, fresh []priorFile
	goneIn, freshIn := map[string]int{}, map[string]int{}
	for _, f := range before {
		if _, ok := next[f.Path]; !ok {
			gone = append(gone, f)
			goneIn[f.Project]++
		}
	}
	for _, f := range after {
		if prev, ok := old[f.Path]; !ok {
			fresh = append(fresh, f)
			freshIn[f.Project]++
		} else if prev.SHA512 == f.SHA512 {
			u.Same++
		} else {
			u.Updated = append(u.Updated, packChange{f.Path, f.Path})
		}
	}
	paired := func(f priorFile) bool { return f.Project != "" && goneIn[f.Project] == 1 && freshIn[f.Project] == 1 }
	for _, f := range fresh {
		if !paired(f) {
			u.Added = append(u.Added, f.Path)
			continue
		}
		n := slices.IndexFunc(gone, func(g priorFile) bool { return g.Project == f.Project })
		u.Updated = append(u.Updated, packChange{gone[n].Path, f.Path})
	}
	for _, f := range gone {
		if !paired(f) {
			u.Removed = append(u.Removed, f.Path)
		}
	}
	return u
}

// reviewUpdates is read-only. It offers up to three earlier setups for the user
// to choose from, and never decides that one of them is the same server.
func reviewUpdates(ctx context.Context, home, instances, scope, game string, info *packcheck.ReviewInfo, status *PackProgress) {
	list := readPriorInstalls(home)
	plan, err := planClientPack(game, info)
	if err != nil || len(list) == 0 || !filepath.IsAbs(instances) {
		return
	}
	root, err := os.OpenRoot(instances)
	if err != nil {
		return
	}
	defer root.Close()
	ctx, cancel := context.WithTimeout(ctx, 90*time.Second)
	defer cancel()
	files := plannedFiles(plan)
	sources := priorSources(list)
	for _, f := range files {
		if slices.ContainsFunc(sources[f.SHA512], func(name string) bool { return copyPackLocal(ctx, root, name, f.entry(), io.Discard) }) {
			status.Reuse++
			status.ReuseBytes += f.Size
		}
	}
	current := runtimeLabel(game, info.Loader, info.LoaderVersion)
	for _, p := range slices.Backward(list) {
		if scope == "" || p.Scope != scope || p.Digest == info.Digest || len(status.Updates) == 3 {
			continue
		}
		changed, ok := p.localChanges(ctx, root)
		if !ok {
			continue
		}
		u := comparePrior(p.Files, files)
		u.Extras = p.reviewExtras(ctx, root)
		u.Profile, u.At, u.Changed = p.Profile, p.At, changed
		u.Runtime = runtimeLabel(p.Game, p.Loader, p.LoaderVersion)
		if u.Runtime != current {
			u.RuntimeTo = current
		}
		status.Updates = append(status.Updates, u)
	}
}
