package customsync

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"slices"
	"sort"
	"strings"

	"gameharbor.local/pack-helper/packcheck"
)

// Export contains no host filenames, local paths, settings or mod binaries.
type Export struct {
	Archive                        []byte
	Manifest                       string
	Snapshot                       *Snapshot
	entries                        []packcheck.Entry
	Code                           string
	Required, Optional, ServerOnly int
	Manual                         []packcheck.ManualFile // from an explicit manual check only
}

// Prepare is PrepareFor with the original Fabric arguments.
func Prepare(ctx context.Context, client *http.Client, dir, game, fabric string) (Export, error) {
	return PrepareFor(ctx, client, dir, game, "fabric", fabric)
}

// PrepareFor is for explicit host requests only. Modrinth receives file hashes.
// The second scan prevents publishing a mixture of two server configurations.
func PrepareFor(ctx context.Context, client *http.Client, dir, game, loader, version string) (Export, error) {
	if !packcheck.CustomLoader(game, loader, version) {
		return Export{}, errors.New("Choose a Minecraft and mod loader version supported by Pack Helper.")
	}
	files, err := Scan(ctx, dir)
	if err != nil {
		return Export{}, err
	}
	matches, err := Resolve(ctx, client, game, loader, files)
	if err != nil {
		return Export{}, err
	}
	stamp, err := snapshot(ctx, dir)
	if err != nil {
		return Export{}, err
	}
	again, err := Scan(ctx, dir)
	if err != nil {
		return Export{}, err
	}
	if !slices.Equal(files, again) {
		return Export{}, errors.New("Server mods changed during the check. Scan again.")
	}
	if err := ctx.Err(); err != nil {
		return Export{}, err
	}
	out, err := assemble(game, loader, version, files, matches)
	if err != nil {
		return Export{}, err
	}
	stamp.inventory = inventory(files)
	out.Snapshot = stamp
	return out, nil
}

func assemble(game, loader, version string, files []File, matches []Match) (Export, error) {
	return assembleWith(game, loader, version, files, matches, nil)
}

// assembleWith also accepts files that each player downloads by hand. They can
// make up the whole pack.
func assembleWith(game, loader, version string, files []File, matches []Match, manual []manualFile) (Export, error) {
	var result Export
	var entries []packcheck.Entry
	pending := make(map[string]File)
	projects := make(map[string]bool)
	invalid := errors.New("Could not verify every server mod. Review the pack manually.")
	for _, f := range files {
		pending[f.SHA512] = f
	}
	if len(pending) != len(files) || len(matches) != len(files) {
		return Export{}, invalid
	}
	for _, m := range matches {
		f, ok := pending[m.File.SHA512]
		if !ok || f != m.File || m.ProjectID == "" || projects[m.ProjectID] {
			return Export{}, invalid
		}
		delete(pending, f.SHA512)
		projects[m.ProjectID] = true
		switch m.Side {
		case "unsupported":
			result.ServerOnly++
			continue
		case "required":
			result.Required++
		case "optional":
			result.Optional++
		default:
			return Export{}, fmt.Errorf("Client requirements unknown for %s. Review the pack manually.", f.Name)
		}
		u, err := url.Parse(m.URL)
		if err != nil || u.Path != "/data/"+m.ProjectID+"/versions/"+m.VersionID+"/"+m.Filename {
			return Export{}, invalid
		}
		entry := packcheck.Entry{Path: "mods/" + m.Filename, Size: f.Size, Downloads: []string{m.URL}, Env: map[string]string{"client": "required", "server": "required"}}
		entry.Hashes.SHA512 = f.SHA512
		entry.Hashes.SHA1 = f.SHA1
		entries = append(entries, entry)
	}
	// A server inventory can be missing client dependencies. Never guess a
	// release or silently include an extra download based on the latest version.
	for _, m := range matches {
		if m.Side == "unsupported" {
			continue
		}
		for _, d := range m.dependencies {
			switch d.Kind {
			case "embedded", "optional":
				continue
			case "required", "incompatible":
			default:
				return Export{}, invalid
			}
			if d.Project == "" && d.Version == "" {
				return Export{}, invalid
			}
			present := slices.ContainsFunc(matches, func(other Match) bool {
				return other.Side != "unsupported" && (d.Project == "" || other.ProjectID == d.Project) && (d.Version == "" || other.VersionID == d.Version)
			})
			if d.Kind == "required" && !present {
				return Export{}, fmt.Errorf("%s needs a client dependency that is missing or has a different version. Review the pack manually.", m.Filename)
			}
			if d.Kind == "incompatible" && present {
				return Export{}, fmt.Errorf("%s conflicts with another client mod. Review the pack manually.", m.Filename)
			}
		}
	}
	if len(entries) == 0 && len(manual) == 0 {
		return Export{}, errors.New("No client mods found. Check the server setup before inviting players.")
	}
	sort.Slice(entries, func(i, j int) bool { return strings.ToLower(entries[i].Path) < strings.ToLower(entries[j].Path) })
	var err error
	if len(entries) == 0 {
		result.Archive, err = packcheck.ManualArchiveFor(game, loader, version)
	} else {
		result.Archive, result.Code, err = packcheck.CustomArchiveFor(game, loader, version, entries)
	}
	if err != nil {
		return Export{}, err
	}
	result.Manifest = encode(entries)
	result.entries = entries
	if len(manual) > 0 {
		return result.withManual(game, loader, version, manual)
	}
	return result, nil
}
