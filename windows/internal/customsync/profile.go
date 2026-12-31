package customsync

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/url"
	"os"
	"slices"
	"strconv"
	"strings"

	"gameharbor.local/pack-helper/packcheck"
)

var (
	profileFolder  = errors.New("Check the mods folder in this Prism profile. Use 1–500 readable JARs without links, duplicates, ZIP files or unfinished downloads.")
	profileChanged = errors.New("The server or Prism profile mods changed during the check. Check them again.")
)

// ProfileMod is one enabled client mod the server does not have. It is for the
// host's own screen only. An empty ID means it cannot be included.
type ProfileMod struct {
	ID     string `json:",omitempty"`
	Name   string
	Side   string `json:",omitempty"`
	Needed bool   `json:",omitempty"` // a shared mod declares it as required
	Note   string `json:",omitempty"`
	Manual bool   `json:",omitempty"` // each player downloads it from CurseForge
}

type profileExtra struct {
	ProfileMod
	match  Match
	manual *manualFile // set instead of match for an exact CurseForge release
	path   string
}

func (e profileExtra) sha512() string {
	if e.manual != nil {
		return e.manual.SHA512
	}
	return e.match.File.SHA512
}

// ProfileReview holds both local inventories until the host picks additions.
// Nothing here is shared, and nothing is included without a selection.
type ProfileReview struct {
	game, loader, version string
	server, profile       *Snapshot
	files                 []File
	matches               []Match
	manual                []manualFile // server files that players download by hand
	extras                []profileExtra
	configs               []ClientConfig
}

// PrepareProfile compares a server with the host's working client. Server mods
// follow the same strict rules as Prepare. Unidentified personal mods are only
// reported. Modrinth receives hashes, never names or other profile files.
func PrepareProfile(ctx context.Context, client *http.Client, serverDir, profileDir, game, fabric string) (*ProfileReview, error) {
	return PrepareProfileFor(ctx, client, serverDir, profileDir, game, "fabric", fabric)
}
func PrepareProfileFor(ctx context.Context, client *http.Client, serverDir, profileDir, game, loader, version string) (*ProfileReview, error) {
	if !packcheck.CustomLoader(game, loader, version) {
		return nil, errors.New("Choose a Minecraft and loader version supported by Pack Helper.")
	}
	r := &ProfileReview{game: game, loader: loader, version: version}
	var err error
	if r.server, err = snapshot(ctx, serverDir); err != nil {
		return nil, err
	}
	if r.files, err = Scan(ctx, serverDir); err != nil {
		return nil, err
	}
	r.server.inventory = inventory(r.files)
	var mine []File
	if r.profile, mine, err = scanProfile(ctx, profileDir); err != nil {
		return nil, err
	}
	if r.matches, err = Resolve(ctx, client, game, loader, r.files); err != nil {
		return nil, err
	}
	return r.compare(ctx, client, r.files, mine, "")
}

// compare lists what the profile adds to the whole server inventory. Without a
// key it never contacts CurseForge.
func (r *ProfileReview) compare(ctx context.Context, client *http.Client, server, mine []File, key string) (*ProfileReview, error) {
	var extra []File
	var paths []string
	for i, f := range mine {
		if !slices.ContainsFunc(server, func(s File) bool { return s.SHA512 == f.SHA512 }) {
			extra = append(extra, f)
			paths = append(paths, r.profile.list.names[i])
		}
	}
	if err := r.identify(ctx, client, extra, paths); err != nil {
		return nil, err
	}
	if key != "" {
		if err := r.identifyManual(ctx, client, mine, key); err != nil {
			return nil, err
		}
	}
	r.markNeeded()
	r.loadConfigs()
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if !r.Current() {
		return nil, profileChanged
	}
	return r, nil
}

// scanProfile returns files in the same order as the snapshot's names.
func scanProfile(ctx context.Context, dir string) (*Snapshot, []File, error) {
	s, err := snapshot(ctx, dir)
	var files []File
	if err == nil {
		files, err = Scan(ctx, dir)
	}
	if ctx.Err() != nil {
		return nil, nil, ctx.Err()
	}
	if err != nil {
		return nil, nil, profileFolder
	}
	if len(files) != len(s.list.names) || !s.Current() {
		return nil, nil, profileChanged
	}
	return s, files, nil
}

// identify records an outcome for every extra file instead of failing on the
// first private or unpublished one. Service errors still stop the check.
func (r *ProfileReview) identify(ctx context.Context, client *http.Client, files []File, paths []string) error {
	safe := http.Client{}
	if client != nil {
		safe = *client
	}
	safe.Jar = nil
	safe.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }

	var projects []string
	for start := 0; start < len(files); start += resolveBatch {
		batch := files[start:min(start+resolveBatch, len(files))]
		hashes := make([]string, len(batch))
		for i, f := range batch {
			hashes[i] = f.SHA512
		}
		found, err := resolveVersions(ctx, &safe, hashes)
		if err != nil {
			return err
		}
		for i, f := range batch {
			e := profileExtra{ProfileMod: ProfileMod{Name: f.Name}, path: paths[start+i]}
			if v, ok := found[f.SHA512]; !ok {
				e.Note = notOnModrinth
			} else if m, err := v.match(f, f.SHA512, r.game, r.loader); err != nil {
				e.Note = "No matching Modrinth release for this Minecraft and loader setup."
			} else {
				e.match, e.Name = m, m.Filename
				projects = append(projects, m.ProjectID)
			}
			r.extras = append(r.extras, e)
		}
	}

	slices.Sort(projects)
	sides := map[string]string{}
	for batch := range slices.Chunk(slices.Compact(slices.Clone(projects)), resolveBatch) {
		query, err := json.Marshal(batch)
		if err != nil {
			return err
		}
		var got []resolveProject
		if err := resolveJSON(ctx, &safe, http.MethodGet, resolveAPI+"projects?"+url.Values{"ids": {string(query)}}.Encode(), nil, &got); err != nil {
			return err
		}
		for _, p := range got {
			if slices.Contains(batch, p.ID) && p.Type == "mod" && resolvePublic(p.Status, "approved") {
				sides[p.ID] = p.ClientSide
			}
		}
	}

	names, copies := map[string]int{}, map[string]int{}
	for _, m := range r.matches {
		names[strings.ToLower(m.Filename)]++
	}
	for _, e := range r.extras {
		if e.match.ProjectID != "" {
			names[strings.ToLower(e.match.Filename)]++
			copies[e.match.ProjectID]++
		}
	}
	for i := range r.extras {
		e := &r.extras[i]
		id := e.match.ProjectID
		if id == "" {
			continue
		}
		side := sides[id]
		switch {
		case slices.ContainsFunc(r.matches, func(m Match) bool { return m.ProjectID == id }):
			e.Note = "The server has a different version of this mod. Match the versions, then check again."
		case copies[id] > 1:
			e.Note = "This profile has more than one version of this mod."
		case names[strings.ToLower(e.match.Filename)] > 1:
			e.Note = "Another mod uses the same filename."
		case side == "unsupported":
			e.Note = "Modrinth lists this as a server-only mod."
		case side != "required" && side != "optional":
			e.Note = "Modrinth does not confirm that this works on clients."
		default:
			e.match.Side, e.Side = side, side
			// The dashboard limits request sizes, so keep choices short. They
			// are only valid with this review's one-time approval.
			e.ID = strconv.Itoa(i)
		}
	}
	return nil
}

// markNeeded follows publisher dependencies from mods friends already receive.
func (r *ProfileReview) markNeeded() {
	var follow func(Match)
	follow = func(m Match) {
		for _, d := range m.dependencies {
			if d.Kind != "required" || d.Project == "" && d.Version == "" {
				continue
			}
			for i := range r.extras {
				e := &r.extras[i]
				if e.ID != "" && !e.Needed && (d.Project == "" || d.Project == e.match.ProjectID) && (d.Version == "" || d.Version == e.match.VersionID) {
					e.Needed = true
					follow(e.match)
				}
			}
		}
	}
	for _, m := range r.matches {
		if m.Side != "unsupported" {
			follow(m)
		}
	}
}

func (r *ProfileReview) Mods() []ProfileMod {
	out := make([]ProfileMod, len(r.extras))
	for i, e := range r.extras {
		out[i] = e.ProfileMod
	}
	return out
}

func (r *ProfileReview) Current() bool {
	return r != nil && r.ServerCurrent() && r.profile.Current()
}
func (r *ProfileReview) ServerCurrent() bool { return r.server.Current() }

// Select builds the pack from the server's client mods and only the additions
// the host chose. Missing dependencies and conflicts fail as they do in Prepare.
func (r *ProfileReview) Select(ids []string) (Export, *ProfileStamp, error) {
	return r.SelectWithConfigs(ids, nil)
}
func (r *ProfileReview) SelectWithConfigs(ids, names []string) (Export, *ProfileStamp, error) {
	files, matches, manual := slices.Clone(r.files), slices.Clone(r.matches), slices.Clone(r.manual)
	picked := map[string]string{}
	for _, id := range ids {
		i := slices.IndexFunc(r.extras, func(e profileExtra) bool { return id != "" && e.ID == id })
		if i < 0 || picked[r.extras[i].sha512()] != "" {
			return Export{}, nil, errors.New("Choose only mods listed in this review.")
		}
		e := r.extras[i]
		picked[e.sha512()] = e.path
		if e.manual != nil {
			manual = append(manual, *e.manual)
			continue
		}
		files, matches = append(files, e.match.File), append(matches, e.match)
	}
	if !r.Current() {
		return Export{}, nil, profileChanged
	}
	out, err := assembleWith(r.game, r.loader, r.version, files, matches, manual)
	if err != nil {
		return Export{}, nil, err
	}
	if len(manual) > 0 {
		out.Archive = nil // the archive alone would be missing the manual files
	}
	out.Snapshot = r.server
	suffix, err := r.selectConfigs(names, matches)
	if err != nil {
		return Export{}, nil, err
	}
	out.Manifest += suffix
	// Approved switches are immutable manifest values. Only selected mod files need watching.
	if len(picked) == 0 {
		return out, nil, nil
	}
	stamp := &ProfileStamp{dir: r.profile.dir, info: r.profile.info, files: map[string]os.FileInfo{}}
	approved, err := manifestFiles(r.game, r.loader, r.version, out.Manifest)
	if err != nil {
		return Export{}, nil, err
	}
	for i, f := range approved {
		if path := picked[f.SHA512]; path != "" {
			stamp.added = append(stamp.added, i)
			stamp.files[path] = r.profile.list.entries[path]
		}
	}
	return out, stamp, nil
}

// manifestFiles lists the Modrinth files first, then the manual ones. Saved
// additions refer to these positions, which never move for an earlier receipt.
func manifestFiles(game, loader, version, manifest string) ([]File, error) {
	files, manual, err := decodeAll(game, loader, version, manifest)
	for _, m := range manual {
		files = append(files, m.File)
	}
	return files, err
}

// ProfileStamp watches only the chosen additions, so changing an unrelated
// personal mod does not close an invitation.
type ProfileStamp struct {
	dir   string
	info  os.FileInfo
	files map[string]os.FileInfo
	added []int
}

// Added returns the additions' positions in the approved manifest.
func (s *ProfileStamp) Added() []int {
	if s == nil {
		return nil
	}
	return s.added
}

// Current is true for a nil stamp, which means no additions were chosen.
func (s *ProfileStamp) Current() bool {
	if s == nil {
		return true
	}
	info := scanDirectory(s.dir)
	if info == nil || !os.SameFile(s.info, info) {
		return false
	}
	root, err := os.OpenRoot(s.dir)
	if err != nil {
		return false
	}
	defer root.Close()
	for path, st := range s.files {
		if now, err := root.Lstat(path); err != nil || !scanSame(st, now) {
			return false
		}
	}
	return true
}

// RestoreProfile rechecks the approved additions' bytes after a restart. It
// contacts no provider.
func RestoreProfile(ctx context.Context, dir, game, fabric, manifest string, added []int) (*ProfileStamp, error) {
	return RestoreProfileFor(ctx, dir, game, "fabric", fabric, manifest, added)
}
func RestoreProfileFor(ctx context.Context, dir, game, loader, version, manifest string, added []int) (*ProfileStamp, error) {
	approved, err := manifestFiles(game, loader, version, manifest)
	if err != nil {
		return nil, err
	}
	s, files, err := scanProfile(ctx, dir)
	if err != nil {
		return nil, err
	}
	stamp := &ProfileStamp{dir: dir, info: s.info, files: map[string]os.FileInfo{}, added: added}
	for _, n := range added {
		if n < 0 || n >= len(approved) {
			return nil, invalidManifest
		}
		i := slices.IndexFunc(files, func(f File) bool { return f.SHA512 == approved[n].SHA512 })
		if i < 0 {
			return nil, profileChanged
		}
		path := s.list.names[i]
		stamp.files[path] = s.list.entries[path]
	}
	return stamp, nil
}
