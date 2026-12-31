package customsync

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"path/filepath"
	"slices"
	"strings"
)

// State describes one enabled server mod after an explicit provider check.
type State string

const (
	StateVerified   State = "verified"        // Exact Modrinth file that clients can use.
	StateServerOnly State = "server-only"     // Exact Modrinth file that clients do not need.
	StateManual     State = "manual required" // Identified, but a person must review or download it.
	StateUnknown    State = "unknown"         // No provider identity. Never install automatically.
	StateConflict   State = "conflict"        // Identified, but unusable with this setup.
)

// Outcome is feedback only. It carries no download URL and grants no
// permission to install, export or share a file. Page is for a person to open.
type Outcome struct {
	File      File
	State     State
	Source    string // modrinth, curseforge or empty.
	ProjectID string
	ReleaseID string
	Filename  string // Provider's filename.
	Page      string
	Reason    string
	// A working client profile can supply missing dependencies. The final
	// selection must still resolve each one against the publisher's record.
	MissingDependency bool `json:"-"`
}

// Report has exactly one outcome per enabled JAR, in scan order.
type Report struct {
	Outcomes   []Outcome
	Incomplete bool // The CurseForge check failed for at least one file.
}

// Ready is false if any file needs attention. Prepare still makes its own
// independent checks before creating a pack.
func (r Report) Ready() bool {
	client := false
	for _, o := range r.Outcomes {
		if o.State != StateVerified && o.State != StateServerOnly {
			return false
		}
		client = client || o.State == StateVerified
	}
	return client && !r.Incomplete
}

// Inspect reports on every enabled mod instead of stopping at the first
// problem. It sends all SHA-512 hashes to Modrinth. With a key, it also sends
// the fingerprints of files Modrinth does not know to CurseForge.
func Inspect(ctx context.Context, client *http.Client, dir, game, loader, curseKey string) (Report, error) {
	if !resolveGame.MatchString(game) {
		return Report{}, fmt.Errorf("unsupported Minecraft version %q", game)
	}
	if !slices.Contains([]string{"fabric", "quilt", "forge", "neoforge"}, loader) {
		return Report{}, fmt.Errorf("unsupported mod loader %q", loader)
	}
	if curseKey != "" && !ValidCurseKey(curseKey) {
		return Report{}, errCurseKey
	}
	path, err := filepath.Abs(dir)
	if dir == "" || err != nil || strings.HasPrefix(path, `\\`) {
		return Report{}, scanUnsafe
	}
	stamp, err := snapshot(ctx, path)
	if err != nil {
		return Report{}, err
	}
	files, err := Scan(ctx, path)
	if err != nil {
		return Report{}, err
	}
	if len(files) != len(stamp.list.names) {
		return Report{}, scanChanged
	}

	// Work on a copy so the caller's client keeps its own redirect policy.
	safe := http.Client{}
	if client != nil {
		safe = *client
	}
	safe.Jar = nil
	safe.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }

	report := Report{}
	var misses []int
	report.Outcomes, misses, err = inspectModrinth(ctx, &safe, game, loader, files)
	if err != nil {
		return Report{}, err
	}
	if curseKey != "" && len(misses) > 0 {
		prints, err := curseFingerprints(ctx, stamp, files, misses)
		if err != nil {
			return Report{}, err
		}
		for batch := range slices.Chunk(misses, curseBatch) {
			err := errCurse
			if !report.Incomplete {
				err = curseIdentify(ctx, &safe, curseKey, game, loader, report.Outcomes, batch, prints)
			}
			if ctx.Err() != nil {
				return Report{}, ctx.Err()
			}
			if err != nil {
				// Keep the Modrinth results, but never present an outage as
				// proof that a file is unpublished.
				report.Incomplete = true
				for _, i := range batch {
					report.Outcomes[i].Reason = "Not found on Modrinth. " + err.Error()
				}
			}
		}
	}
	if !stamp.Current() {
		return Report{}, scanChanged
	}
	return report, ctx.Err()
}

func (o *Outcome) conflict(reason string) {
	if o.State != StateConflict {
		o.State, o.Reason = StateConflict, reason
	}
}

func inspectModrinth(ctx context.Context, client *http.Client, game, loader string, files []File) ([]Outcome, []int, error) {
	outcomes := make([]Outcome, len(files))
	matches := make([]*Match, len(files))
	var misses []int
	var projects []string
	for start := 0; start < len(files); start += resolveBatch {
		end := min(start+resolveBatch, len(files))
		var hashes []string
		for _, f := range files[start:end] {
			hashes = append(hashes, f.SHA512)
		}
		found, err := resolveVersions(ctx, client, hashes)
		if err != nil {
			return nil, nil, err
		}
		for i := start; i < end; i++ {
			o := &outcomes[i]
			*o = Outcome{File: files[i], State: StateUnknown, Reason: "Not found on Modrinth."}
			version, ok := found[files[i].SHA512]
			if !ok {
				misses = append(misses, i)
				continue
			}
			o.Source = "modrinth"
			m, err := version.match(files[i], files[i].SHA512, game, loader)
			if err != nil {
				o.conflict(err.Error())
				continue
			}
			matches[i] = &m
			projects = append(projects, m.ProjectID)
			o.ProjectID, o.ReleaseID, o.Filename = m.ProjectID, m.VersionID, m.Filename
			o.Page = "https://modrinth.com/mod/" + m.ProjectID + "/version/" + m.VersionID
		}
	}

	slices.Sort(projects)
	sides := map[string]string{}
	for batch := range slices.Chunk(slices.Compact(projects), resolveBatch) {
		if err := inspectSides(ctx, client, batch, sides); err != nil {
			return nil, nil, err
		}
	}
	projectFiles, names := map[string]int{}, map[string]int{}
	for _, m := range matches {
		if m != nil {
			projectFiles[m.ProjectID]++
			names[strings.ToLower(m.Filename)]++
		}
	}
	for i, m := range matches {
		if m == nil {
			continue
		}
		o := &outcomes[i]
		m.Side = sides[m.ProjectID]
		switch m.Side {
		case "required", "optional":
			o.State, o.Reason = StateVerified, "Exact Modrinth release. Client support: "+m.Side+"."
		case "unsupported":
			o.State, o.Reason = StateServerOnly, "Modrinth lists this as server-only."
		case "unknown":
			o.State, o.Reason = StateManual, "Modrinth does not say whether players need this mod. Check its project page."
		default:
			o.conflict("Its Modrinth project is not an available mod.")
		}
		if projectFiles[m.ProjectID] > 1 {
			o.conflict("More than one enabled file belongs to this Modrinth project.")
		}
		if names[strings.ToLower(m.Filename)] > 1 {
			o.conflict("Another enabled mod has the same Modrinth filename.")
		}
	}
	inspectDependencies(outcomes, matches)
	return outcomes, misses, nil
}

// Unlike resolveSides, one unavailable project does not hide the others.
// A missing map entry means the project cannot be used.
func inspectSides(ctx context.Context, client *http.Client, ids []string, sides map[string]string) error {
	query, err := json.Marshal(ids)
	if err != nil {
		return err
	}
	var projects []resolveProject
	link := resolveAPI + "projects?" + url.Values{"ids": {string(query)}}.Encode()
	if err := resolveJSON(ctx, client, http.MethodGet, link, nil, &projects); err != nil {
		return err
	}
	seen := map[string]bool{}
	for _, p := range projects {
		if !slices.Contains(ids, p.ID) || seen[p.ID] {
			return errors.New("Modrinth returned an unexpected project list")
		}
		seen[p.ID] = true
		if p.Type == "mod" && resolvePublic(p.Status, "approved") {
			sides[p.ID] = p.ClientSide
		}
	}
	return nil
}

func inspectDependencies(outcomes []Outcome, matches []*Match) {
	for i, m := range matches {
		if m == nil || m.Side == "unsupported" {
			continue
		}
		missing := false
		for _, d := range m.dependencies {
			if d.Kind == "embedded" || d.Kind == "optional" {
				continue
			}
			if (d.Kind != "required" && d.Kind != "incompatible") || d.Project == "" && d.Version == "" {
				outcomes[i].conflict("Its Modrinth release has a dependency that cannot be checked.")
				continue
			}
			present := slices.ContainsFunc(matches, func(other *Match) bool {
				return other != nil && other.Side != "unsupported" &&
					(d.Project == "" || other.ProjectID == d.Project) && (d.Version == "" || other.VersionID == d.Version)
			})
			if d.Kind == "required" && !present {
				// A client addition cannot replace an existing server version.
				if d.Project != "" && !resolveID.MatchString(d.Project) || d.Version != "" && !resolveID.MatchString(d.Version) ||
					slices.ContainsFunc(matches, func(other *Match) bool {
						return other != nil && (other.ProjectID == d.Project || other.VersionID == d.Version)
					}) {
					outcomes[i].conflict("A required dependency does not match this server version.")
				} else {
					missing = true
				}
			} else if d.Kind == "incompatible" && present {
				outcomes[i].conflict("Its publisher marks another enabled mod as incompatible.")
			}
		}
		if missing {
			outcomes[i].MissingDependency = outcomes[i].State == StateVerified
			outcomes[i].conflict("A required dependency is missing or was not matched on Modrinth.")
		}
	}
}
