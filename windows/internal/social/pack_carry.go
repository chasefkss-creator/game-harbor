package social

import (
	"context"
	"crypto/sha1"
	"crypto/sha512"
	"encoding/hex"
	"errors"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"strings"

	"gameharbor.local/pack-helper/packcheck"
	"gameharbor/windows/internal/customsync"
)

// The page may choose groups from one offered profile, never a path or
// individual file. File names and checksums stay inside this install job.
type UpdateSelection struct {
	Profile                    string
	Resources, Shaders, Memory bool
}

type visualPacks struct {
	Count int
	Bytes int64
	files []packcheck.Entry
}

type updateExtras struct {
	Resources, Shaders *visualPacks `json:",omitempty"`
	Memory             *PrismMemory `json:",omitempty"`
	profile, digest    string
}

var carryChanged = errors.New("The selected packs or memory settings changed. Review the earlier setup again.")
var visualZIP = regexp.MustCompile(`(?i)^[a-z0-9_+@()\[\],!~&'’§-][a-z0-9_+@() .\[\],!~&'’§-]{0,155}\.zip$`)

func visualFolder(profile *os.Root, sub string) *os.Root {
	game, e := profile.Lstat("minecraft")
	if e != nil || !game.IsDir() {
		return nil
	}
	name := "minecraft/" + sub
	st, e := profile.Lstat(name)
	if e != nil || !st.IsDir() || !directStore(filepath.Join(profile.Name(), name)) {
		return nil
	}
	folder, e := profile.OpenRoot(name)
	if e != nil {
		return nil
	}
	return folder
}

func profileMemory(profile *os.Root) *PrismMemory {
	f, n, err := customsync.OpenLocalFile(profile, "instance.cfg", 1<<20)
	if err != nil {
		return nil
	}
	defer f.Close()
	raw, err := io.ReadAll(io.LimitReader(f, n+1))
	if err != nil || int64(len(raw)) != n {
		return nil
	}
	cfg := strings.Split(strings.ReplaceAll(string(raw), "\r\n", "\n"), "\n")
	if cfg[0] != "[General]" {
		return nil
	}
	fields := map[string]string{}
	for _, line := range cfg[1:] {
		if strings.HasPrefix(strings.TrimSpace(line), "[") {
			break
		}
		k, v, ok := strings.Cut(line, "=")
		switch k {
		case "OverrideMemory", "MinMemAlloc", "MaxMemAlloc":
			if _, duplicate := fields[k]; !ok || duplicate {
				return nil
			}
			fields[k] = v
		}
	}
	return ReviewMemory(fields)
}

func reviewVisual(ctx context.Context, profile *os.Root, sub string) *visualPacks {
	folder := visualFolder(profile, sub)
	if folder == nil {
		return nil
	}
	defer folder.Close()
	list, e := folder.Open(".")
	if e != nil {
		return nil
	}
	rows, e := list.ReadDir(2049)
	list.Close()
	if len(rows) > 2048 || e != nil && e != io.EOF {
		return nil
	}
	group := &visualPacks{}
	seen := map[string]bool{}
	for _, d := range rows {
		if ctx.Err() != nil {
			return nil
		}
		name := d.Name()
		if !visualZIP.MatchString(name) || !filepath.IsLocal(name) || len(name) > 215 {
			continue
		}
		key := strings.ToLower(name)
		if seen[key] {
			return nil
		}
		seen[key] = true
		f, n, e := customsync.OpenLocalFile(folder, name, 256<<20)
		if e != nil {
			continue
		}
		if n == 0 {
			f.Close()
			continue
		}
		group.Bytes += n
		group.Count++
		if group.Bytes > 1<<30 || group.Count > 512 {
			f.Close()
			return nil
		}
		a, b := sha1.New(), sha512.New()
		// Bound work between cancellation checks even on a large ZIP.
		dst := io.MultiWriter(a, b)
		var read int64
		for read <= n && ctx.Err() == nil {
			count, err := io.CopyN(dst, f, min(n+1-read, 1<<20))
			read += count
			if err != nil {
				if err != io.EOF {
					e = err
				}
				break
			}
		}
		f.Close()
		if e != nil || read != n || ctx.Err() != nil {
			return nil
		}
		entry := packcheck.Entry{Path: name, Size: n}
		entry.Hashes.SHA1, entry.Hashes.SHA512 = hex.EncodeToString(a.Sum(nil)), hex.EncodeToString(b.Sum(nil))
		group.files = append(group.files, entry)
	}
	if group.Count == 0 {
		return nil
	}
	return group
}

func (p priorInstall) reviewExtras(ctx context.Context, instances *os.Root) *updateExtras {
	if !directStore(filepath.Join(instances.Name(), p.Profile)) {
		return nil
	}
	profile, err := instances.OpenRoot(p.Profile)
	if err != nil {
		return nil
	}
	defer profile.Close()
	x := &updateExtras{profile: p.Profile, digest: p.Digest, Memory: profileMemory(profile), Resources: reviewVisual(ctx, profile, "resourcepacks"), Shaders: reviewVisual(ctx, profile, "shaderpacks")}
	if x.Memory == nil && x.Resources == nil && x.Shaders == nil {
		return nil
	}
	return x
}

func chooseExtras(updates []packUpdate, want *UpdateSelection) (*updateExtras, error) {
	if want == nil {
		return nil, nil
	}
	for _, u := range updates {
		if u.Profile != want.Profile || u.Extras == nil {
			continue
		}
		x := *u.Extras
		if want.Resources && x.Resources == nil || want.Shaders && x.Shaders == nil || want.Memory && x.Memory == nil || !(want.Resources || want.Shaders || want.Memory) {
			break
		}
		if !want.Resources {
			x.Resources = nil
		}
		if !want.Shaders {
			x.Shaders = nil
		}
		if !want.Memory {
			x.Memory = nil
		}
		return &x, nil
	}
	return nil, carryChanged
}

func (x *updateExtras) stage(ctx context.Context, instances, stage *os.Root, plan packPlan) error {
	if !directStore(filepath.Join(instances.Name(), x.profile)) {
		return carryChanged
	}
	profile, err := instances.OpenRoot(x.profile)
	if err != nil {
		return carryChanged
	}
	defer profile.Close()
	if string(prismSmall(profile, "harbor.sha512")) != x.digest {
		return carryChanged
	}
	if x.Memory != nil {
		if now := profileMemory(profile); now == nil || *now != *x.Memory {
			return carryChanged
		}
		plan["instance.cfg"] = packFile{data: append(plan["instance.cfg"].data, x.Memory.Settings()...)}
	}
	for sub, group := range map[string]*visualPacks{"resourcepacks": x.Resources, "shaderpacks": x.Shaders} {
		if group == nil {
			continue
		}
		src := visualFolder(profile, sub)
		if src == nil {
			return carryChanged
		}
		defer src.Close()
		if retryFreeBytes(stage.Name()) < uint64(group.Bytes)+(64<<20) {
			return errors.New("Free more disk space or leave visual packs in the earlier profile.")
		}
		if err := stage.Mkdir("minecraft/"+sub, 0700); err != nil {
			return err
		}
		for _, e := range group.files {
			if err := ctx.Err(); err != nil {
				return err
			}
			f, n, err := customsync.OpenLocalFile(src, e.Path, 256<<20)
			if err != nil {
				return carryChanged
			}
			out, err := stage.OpenFile("minecraft/"+sub+"/"+e.Path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
			if err != nil {
				f.Close()
				return err
			}
			err = verifyPackStream(ctx, &e, f, out)
			f.Close()
			if closeErr := out.Close(); closeErr != nil {
				return closeErr
			}
			if retryDiskFull(err) {
				return err
			}
			if n != e.Size || err != nil {
				return carryChanged
			}
		}
	}
	return nil
}
