package customsync

import (
	"cmp"
	"context"
	"encoding/base64"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"fmt"
	"net/http"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"gameharbor.local/pack-helper/packcheck"
)

// A manifest with files that each player must download by hand has a second
// part after a dot. Earlier services and guests reject the dot, so they can
// never install such a pack without its manual files.
const (
	manualLimit  = 50
	manualRecord = recordSize + 4 + 4 + 1 // project, file and slug length
	manualSlug   = 150
	maxManual    = (manualLimit*(manualRecord+manualSlug) + 2) / 3 * 4
)

var (
	manualPage   = regexp.MustCompile(`^https://www\.curseforge\.com/minecraft/mc-mods/([a-zA-Z0-9_-]{1,150})/files/([1-9][0-9]{0,9})$`)
	errPublisher = errors.New("CurseForge’s published details do not match the host’s manual files. Nothing was installed. Ask the host to check their mods.")
)

// ManualDownloads reports whether a manifest needs files from a person.
func ManualDownloads(manifest string) bool {
	mods, _, _ := splitConfigs(manifest)
	return strings.Contains(mods, ".")
}

// ManualOnly reports whether nothing in a manifest comes from Modrinth. Only
// services that announce SyncManualOnly accept that.
func ManualOnly(manifest string) bool { return strings.HasPrefix(manifest, ".") }

const notOnModrinth = "Not found on Modrinth."

type manualFile struct {
	File
	project, file int64
	slug          string
}

func (m manualFile) page() string {
	return fmt.Sprintf("https://www.curseforge.com/minecraft/mc-mods/%s/files/%d", m.slug, m.file)
}

func (m manualFile) review() packcheck.ManualFile {
	// The installed name comes from checked identifiers, never a host filename.
	e := packcheck.Entry{Path: fmt.Sprintf("mods/%s-%d.jar", m.slug, m.file), Size: m.Size, Env: map[string]string{"client": "required"}}
	e.Hashes.SHA1, e.Hashes.SHA512 = m.SHA1, m.SHA512
	return packcheck.ManualFile{Entry: e, Project: m.project, File: m.file, Page: m.page()}
}

// RestoreManual recovers the local host summary from the same validated
// records a guest reviews. It needs no provider access or saved key.
func RestoreManual(game, loader, version, manifest string) ([]packcheck.ManualFile, error) {
	_, files, err := decodeAll(game, loader, version, manifest)
	if err != nil {
		return nil, err
	}
	return manualReview(files), nil
}

func manualReview(files []manualFile) []packcheck.ManualFile {
	var rows []packcheck.ManualFile
	for _, m := range files {
		rows = append(rows, m.review())
	}
	return rows
}

func encodeManual(files []manualFile) string {
	files = slices.Clone(files)
	slices.SortFunc(files, func(a, b manualFile) int { return cmp.Compare(a.file, b.file) })
	var raw []byte
	for _, f := range files {
		h, _ := hex.DecodeString(f.SHA512 + f.SHA1)
		raw = append(raw, h...)
		raw = binary.BigEndian.AppendUint32(raw, uint32(f.Size))
		raw = binary.BigEndian.AppendUint32(raw, uint32(f.project))
		raw = binary.BigEndian.AppendUint32(raw, uint32(f.file))
		raw = append(append(raw, byte(len(f.slug))), f.slug...)
	}
	return base64.RawStdEncoding.EncodeToString(raw)
}

func decodeManual(text string) ([]manualFile, error) {
	raw, err := base64.RawStdEncoding.Strict().DecodeString(text)
	if err != nil || len(text) > maxManual || len(raw) == 0 {
		return nil, invalidManifest
	}
	var files []manualFile
	last := int64(0)
	for len(raw) > 0 {
		if len(raw) < manualRecord || len(files) == manualLimit {
			return nil, invalidManifest
		}
		f := manualFile{
			File:    File{SHA512: hex.EncodeToString(raw[:64]), SHA1: hex.EncodeToString(raw[64:84]), Size: int64(binary.BigEndian.Uint32(raw[84:]))},
			project: int64(binary.BigEndian.Uint32(raw[88:])), file: int64(binary.BigEndian.Uint32(raw[92:])),
		}
		n := int(raw[96])
		raw = raw[manualRecord:]
		if n > len(raw) {
			return nil, invalidManifest
		}
		f.slug, raw = string(raw[:n]), raw[n:]
		f.Name = f.slug
		if f.project <= 0 || f.project >= 1<<31 || f.file <= last || f.file >= 1<<31 || !curseSlug.MatchString(f.slug) || f.Size <= 0 || f.Size > 256<<20 {
			return nil, invalidManifest
		}
		last = f.file
		files = append(files, f)
	}
	if encodeManual(files) != text {
		return nil, invalidManifest
	}
	return files, nil
}

// PrepareManualFor is the host's explicit fallback after a failed check. Every
// enabled mod must be an exact Modrinth release or an exact CurseForge release.
// An unknown file is still refused, whatever its hash.
func PrepareManualFor(ctx context.Context, client *http.Client, dir, game, loader, version, key string) (Export, error) {
	c, err := checkManual(ctx, client, dir, game, loader, version, key, false)
	if err != nil {
		return Export{}, err
	}
	out, err := assembleWith(game, loader, version, c.known, c.matches, c.manual)
	if err != nil {
		return Export{}, err
	}
	out.Archive = nil // the archive alone would be missing the manual files
	out.Snapshot = c.stamp
	return out, nil
}

// PrepareManualProfileFor checks both inventories with the host's consent.
// The working client may be the only source of manual downloads.
func PrepareManualProfileFor(ctx context.Context, client *http.Client, serverDir, profileDir, game, loader, version, key string) (*ProfileReview, error) {
	profile, mine, err := scanProfile(ctx, profileDir)
	if err != nil {
		return nil, err
	}
	c, err := checkManual(ctx, client, serverDir, game, loader, version, key, true)
	if err != nil {
		return nil, err
	}
	r := &ProfileReview{game: game, loader: loader, version: version, server: c.stamp, profile: profile, files: c.known, matches: c.matches, manual: c.manual}
	return r.compare(ctx, client, c.all, mine, key)
}

// manualCheck is one consistent server inventory with an exact provider
// release for every file.
type manualCheck struct {
	stamp      *Snapshot
	all, known []File // known files have a Modrinth release
	matches    []Match
	manual     []manualFile
}

func checkManual(ctx context.Context, client *http.Client, dir, game, loader, version, key string, withProfile bool) (*manualCheck, error) {
	if !packcheck.CustomLoader(game, loader, version) {
		return nil, errors.New("Choose a Minecraft and mod loader version supported by Pack Helper.")
	}
	if !ValidCurseKey(key) {
		return nil, errCurseKey
	}
	stamp, err := snapshot(ctx, dir)
	if err != nil {
		return nil, err
	}
	report, err := Inspect(ctx, client, dir, game, loader, key)
	if err != nil {
		return nil, err
	}
	c := &manualCheck{stamp: stamp}
	for _, o := range report.Outcomes {
		c.all = append(c.all, o.File)
		switch {
		// Only a working profile may supply an absent client dependency.
		// assembleWith validates the selected set before creating an approval.
		case o.State == StateVerified || o.State == StateServerOnly || withProfile && o.MissingDependency:
			c.known = append(c.known, o.File)
		case o.State == StateManual && o.Source == "curseforge":
			m, err := o.manualFile()
			if err != nil {
				return nil, err
			}
			if slices.ContainsFunc(c.manual, func(other manualFile) bool { return other.project == m.project }) {
				return nil, errors.New("Two enabled mods belong to the same CurseForge project. Remove one, then check again.")
			}
			c.manual = append(c.manual, m)
		default:
			return nil, fmt.Errorf("%s can’t be shared. %s", o.File.Name, o.Reason)
		}
	}
	if report.Incomplete {
		return nil, errCurse
	}
	if !withProfile && len(c.manual) == 0 {
		return nil, errors.New("No manual downloads are needed. Check the server mods again.")
	}
	if c.matches, err = Resolve(ctx, client, game, loader, c.known); err != nil {
		return nil, err
	}
	again, err := Scan(ctx, dir)
	if err != nil {
		return nil, err
	}
	if !slices.Equal(c.all, again) || !stamp.Current() {
		return nil, errors.New("Server mods changed during the check. Scan again.")
	}
	stamp.inventory = inventory(c.all)
	return c, nil
}

// manualFile reads the identifiers of an exact CurseForge release.
func (o Outcome) manualFile() (manualFile, error) {
	page := manualPage.FindStringSubmatch(o.Page)
	project, err := strconv.ParseInt(o.ProjectID, 10, 64)
	if page == nil || err != nil {
		return manualFile{}, errCurse
	}
	release, _ := strconv.ParseInt(page[2], 10, 64)
	return manualFile{File: o.File, project: project, file: release, slug: page[1]}, nil
}

// withManual adds the manual part and checks the result as a guest would.
func (out Export) withManual(game, loader, version string, files []manualFile) (Export, error) {
	if len(files) > manualLimit {
		return Export{}, fmt.Errorf("Limit the pack to %d manual downloads.", manualLimit)
	}
	files = slices.Clone(files)
	slices.SortFunc(files, func(a, b manualFile) int { return cmp.Compare(a.file, b.file) })
	out.Manual = manualReview(files)
	for _, m := range out.Manual {
		if slices.ContainsFunc(out.entries, func(e packcheck.Entry) bool { return strings.EqualFold(e.Path, m.Entry.Path) }) {
			return Export{}, fmt.Errorf("Two mods would both be saved as %s. Remove one, then check again.", strings.TrimPrefix(m.Entry.Path, "mods/"))
		}
	}
	out.Manifest += "." + encodeManual(files)
	if _, _, err := decodeAll(game, loader, version, out.Manifest); err != nil {
		return Export{}, err
	}
	out.Code = "" // a GH2 file cannot carry the manual part
	return out, nil
}

// identifyManual looks up only the profile mods that Modrinth does not know.
// An exact release becomes an optional addition. Any other file stays private.
func (r *ProfileReview) identifyManual(ctx context.Context, client *http.Client, mine []File, key string) error {
	outcomes := make([]Outcome, len(mine))
	extras := map[int]*profileExtra{}
	var misses []int
	for n := range r.extras {
		e := &r.extras[n]
		if e.match.ProjectID != "" || e.Note != notOnModrinth {
			continue
		}
		i := slices.Index(r.profile.list.names, e.path)
		if i < 0 {
			return profileChanged
		}
		outcomes[i] = Outcome{File: mine[i], State: StateUnknown}
		extras[i], misses = e, append(misses, i)
	}
	if len(misses) == 0 {
		return nil
	}
	prints, err := curseFingerprints(ctx, r.profile, mine, misses)
	if ctx.Err() != nil {
		return ctx.Err()
	} else if err != nil {
		return profileChanged
	}
	safe := http.Client{}
	if client != nil {
		safe = *client
	}
	safe.Jar = nil
	safe.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	for batch := range slices.Chunk(misses, curseBatch) {
		if err := curseIdentify(ctx, &safe, key, r.game, r.loader, outcomes, batch, prints); err != nil {
			return err
		}
	}
	projects := map[int64]int{}
	for _, i := range misses {
		e := extras[i]
		e.Note = strings.TrimSuffix(outcomes[i].Reason, " Ask the host where it came from.")
		if outcomes[i].State != StateManual {
			continue
		}
		m, err := outcomes[i].manualFile()
		if err != nil {
			return err
		}
		e.manual = &m
		projects[m.project]++
	}
	for n := range r.extras {
		e := &r.extras[n]
		if e.manual == nil {
			continue
		}
		e.Name, e.Note = strings.TrimPrefix(e.manual.review().Entry.Path, "mods/"), ""
		switch {
		case slices.ContainsFunc(r.manual, func(m manualFile) bool { return m.project == e.manual.project }):
			e.Note = "The server has a different version of this mod. Match the versions, then check again."
		case projects[e.manual.project] > 1:
			e.Note = "This profile has more than one version of this mod."
		default:
			e.ID, e.Manual = strconv.Itoa(n), true
		}
	}
	return nil
}

// VerifyManual compares the approved files with CurseForge's own records. The
// player runs it with their key. It never asks for or follows a download URL.
func VerifyManual(ctx context.Context, client *http.Client, key, game, loader string, manual []packcheck.ManualFile) error {
	if !ValidCurseKey(key) {
		return errCurseKey
	}
	safe := http.Client{}
	if client != nil {
		safe = *client
	}
	safe.Jar = nil
	safe.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	var files, projects []int64
	for _, m := range manual {
		files, projects = append(files, m.File), append(projects, m.Project)
	}
	var releases struct{ Data []curseRelease }
	if err := cursePost(ctx, &safe, key, "mods/files", map[string]any{"fileIds": files}, &releases); err != nil {
		return err
	}
	var mods struct{ Data []curseProject }
	if err := cursePost(ctx, &safe, key, "mods", map[string]any{"modIds": projects}, &mods); err != nil {
		return err
	}
	for _, m := range manual {
		local := File{SHA1: m.Entry.Hashes.SHA1, SHA512: m.Entry.Hashes.SHA512, Size: m.Entry.Size}
		r := slices.IndexFunc(releases.Data, func(r curseRelease) bool { return r.ID == m.File })
		p := slices.IndexFunc(mods.Data, func(p curseProject) bool { return p.ID == m.Project })
		if r < 0 || p < 0 {
			return errPublisher
		}
		release, project := releases.Data[r], mods.Data[p]
		if release.ModID != m.Project || !release.usable(local) || !slices.Contains(release.GameVersions, game) || !release.supports(loader) ||
			project.GameID != 432 || project.ClassID != 6 || project.Status != 4 || !project.IsAvailable ||
			(manualFile{slug: project.Slug, file: m.File}).page() != m.Page {
			return errPublisher
		}
	}
	return nil
}
