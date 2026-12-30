package packhub

import (
	"context"
	"errors"
	"os"
	"strings"
	"sync"
	"unicode"
)

type Request struct {
	Op, Source, Query, Project, Version, Token, Target string
	Options                                            string
	SkipIntro, Reuse                                   bool
	Confirm                                            bool
}
type Host struct {
	Free      func(string) (uint64, error)
	Instances string
	Check     func() error
	Progress  func(int, int)
}

var task sync.Mutex

var errNoPrism = errors.New("Prism Launcher isn’t set up on this PC yet. Install it, open it once and finish its first-time setup. Then close it and install this pack again.")

// Do is only accessible from the local owner dashboard. The browser supplies IDs
// and choices, never paths, credentials, commands or download URLs.
func (c Client) Do(ctx context.Context, q Request, h Host) (any, error) {
	if !task.TryLock() {
		return nil, errors.New("Wait for the current modpack request to finish.")
	}
	defer task.Unlock()
	var provider Provider
	switch q.Source {
	case "modrinth":
		provider = Modrinth(c)
	case "curseforge":
		provider = CurseForge(c)
	case "ftb":
		provider = FTB(c)
	case "atlauncher":
		provider = ATLauncher(c)
	case "technic":
		provider = Technic(c)
	case "local":
		provider = Local(c)
	default:
		return nil, errors.New("Select a modpack source.")
	}
	for _, s := range []string{q.Project, q.Version, q.Query, q.Target} {
		if len(s) > 400 || strings.IndexFunc(s, func(r rune) bool { return !unicode.IsPrint(r) }) >= 0 {
			return nil, errors.New("Use a shorter pack search or name.")
		}
	}
	if !q.Confirm {
		return nil, errors.New("Confirm your pack selection first.")
	}
	v, err := c.handle(ctx, provider, q, h)
	if err != nil {
		var pe *os.PathError
		if errors.As(err, &pe) {
			return nil, errors.New("Check local folder permissions and free space, then retry.")
		}
		if c.Key != "" && strings.Contains(err.Error(), c.Key) {
			return nil, errors.New("Check your CurseForge access.")
		}
	}
	return v, err
}
func (c Client) handle(ctx context.Context, provider Provider, q Request, h Host) (any, error) {
	if q.Op == "search" {
		rows, err := provider.Search(ctx, strings.TrimSpace(q.Query))
		if err != nil {
			return nil, err
		}
		return map[string]any{"packs": rows[:min(len(rows), 100)]}, nil
	}
	if q.Project == "" {
		return nil, errors.New("Choose a pack.")
	}
	if q.Op == "versions" {
		rows, err := provider.Versions(ctx, q.Project)
		if err != nil {
			return nil, err
		}
		return map[string]any{"versions": rows[:min(len(rows), 200)]}, nil
	}
	if q.Version == "" || (q.Op != "review" && q.Op != "install") {
		return nil, errors.New("Choose a pack release.")
	}
	if q.Op == "install" {
		if len(q.Token) != 64 || h.Check == nil || h.Instances == "" {
			return nil, errors.New("Review this release first.")
		}
		// A new PC has no Prism folder yet. Say so before downloading again.
		if _, err := os.Stat(h.Instances); errors.Is(err, os.ErrNotExist) {
			return nil, errNoPrism
		}
		if err := h.Check(); err != nil {
			return nil, err
		}
	}
	p, err := provider.Resolve(ctx, q.Project, q.Version)
	if err != nil {
		return nil, err
	}
	if q.Source == "atlauncher" {
		kept := p.Files[:0]
		for _, file := range p.Files {
			if file.Optional && file.Data == nil && (checksum(file.Hash) == nil || file.Manual == "" && !permitted(file.URL, fileHosts...)) {
				p.Warnings = append(p.Warnings, "Skipped optional file without a supported download or checksum: "+file.Path)
				continue
			}
			kept = append(kept, file)
		}
		p.Files = kept
	}
	r, err := assess(q.Source, q.Project, q.Version, p)
	if err != nil {
		return nil, err
	}
	if q.Op == "review" {
		return map[string]any{"review": r}, nil
	}
	if len(q.Options) > 0 && (len(q.Options) != len(r.Optional) || strings.Trim(q.Options, "01") != "") {
		return nil, errors.New("Review optional files again.")
	}
	groups := map[string]string{}
	choices := map[string]byte{}
	for i := 0; i < len(q.Options); i++ {
		id, group := r.Choices[i], r.Groups[i]
		if id == "" {
			continue
		}
		if prev, ok := choices[id]; ok && prev != q.Options[i] {
			return nil, errors.New("Select the whole optional mod.")
		}
		choices[id] = q.Options[i]
		if group != "" && q.Options[i] == '1' {
			if last, ok := groups[group]; ok && last != id {
				return nil, errors.New("Choose only one alternative per group.")
			}
			groups[group] = id
		}
	}
	if q.Token != r.Token {
		return nil, errors.New("This release changed. Review the files again before installing.")
	}
	if q.Reuse {
		if !pairedRelease(q, p) || len(r.Optional) > 0 || len(r.Manual) > 0 {
			return nil, errors.New("Review the matching client release before hosting.")
		}
		if id := reusableClient(ctx, h.Instances, r.Token); id != "" {
			if err := h.Check(); err != nil {
				return nil, err
			}
			return map[string]string{"instance": id}, nil
		}
	}
	if h.Free != nil {
		free, e := h.Free(h.Instances)
		if e != nil || free < uint64(r.Size)+(1<<30) {
			return nil, errors.New("Check free space. Allow the reviewed pack size plus 1 GiB for installation.")
		}
	}
	id, err := c.install(ctx, p, q, h.Instances, h.Check, h.Progress)
	if err != nil {
		return nil, err
	}
	return map[string]string{"instance": id}, nil
}
