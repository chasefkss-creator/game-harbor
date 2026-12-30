package main

import (
	"context"
	"errors"
	"io"
	"io/fs"
	"os"
)

const (
	maxSettingsItems = 8192
	maxSettingsBytes = 256 << 20
	maxSettingsFile  = 32 << 20
)

type prismSettings struct {
	ctx            context.Context
	items, skipped int
	total          int64
}

// copyPrismSettings carries options.txt and config/ into an unpublished copy.
// Links, junctions and anything over the limits stay behind and are counted.
func copyPrismSettings(ctx context.Context, root *os.Root, temp string, instance *os.Root) (int, error) {
	source, _, err := openPrismGame(instance)
	if err != nil || source == nil {
		return 0, err
	}
	defer source.Close()
	stage, err := openPrismChild(root, temp)
	if err != nil {
		return 0, err
	}
	defer stage.Close()
	target, err := openPrismChild(stage, "minecraft")
	if err != nil {
		return 0, err
	}
	defer target.Close()
	c := &prismSettings{ctx: ctx}
	for name, folder := range map[string]bool{"options.txt": false, "config": true} {
		info, err := source.Lstat(name)
		switch {
		case errors.Is(err, fs.ErrNotExist):
			err = nil
		case err != nil:
			return 0, err
		case folder && info.IsDir():
			err = c.folder(source, target, name, 0)
		case !folder && info.Mode().IsRegular():
			err = c.file(source, target, name)
		default:
			c.skipped++
			err = nil
		}
		if err != nil {
			return 0, err
		}
	}
	return c.skipped, nil
}

// file leaves links, special files and oversized files behind. Any other
// failure stops the copy.
func (c *prismSettings) file(source, target *os.Root, name string) error {
	info, err := source.Lstat(name)
	if err != nil {
		return err
	}
	if !info.Mode().IsRegular() || info.Size() > maxSettingsFile {
		c.skipped++
		return nil
	}
	f, size, _, err := openPrismToken(source, name, maxSettingsFile)
	if errors.Is(err, errPrismLink) {
		c.skipped++
		return nil
	}
	if err != nil {
		return err
	}
	defer f.Close()
	if c.total+size > maxSettingsBytes {
		c.skipped++
		return nil
	}
	c.total += size
	return writePrism(c.ctx, target, name, f, size)
}

func (c *prismSettings) folder(parent, target *os.Root, name string, depth int) error {
	source, err := openPrismChild(parent, name)
	if err != nil {
		return err
	}
	defer source.Close()
	if err = target.Mkdir(name, 0700); err != nil {
		return err
	}
	out, err := openPrismChild(target, name)
	if err != nil {
		return err
	}
	defer out.Close()
	listing, err := source.Open(".")
	if err != nil {
		return err
	}
	defer listing.Close()
	// Read in batches so a huge folder is never listed in full.
	for {
		entries, readError := listing.ReadDir(256)
		for _, entry := range entries {
			if c.ctx.Err() != nil {
				return errors.New("This took too long and was cancelled.")
			}
			c.items++
			if c.items > maxSettingsItems {
				c.skipped++
				return nil
			}
			info, err := source.Lstat(entry.Name())
			if err != nil {
				return err
			}
			switch {
			case info.IsDir() && depth < 8:
				err = c.folder(source, out, entry.Name(), depth+1)
			case info.Mode().IsRegular():
				err = c.file(source, out, entry.Name())
			default:
				c.skipped++
			}
			if err != nil {
				return err
			}
		}
		if readError == io.EOF {
			return nil
		}
		if readError != nil {
			return readError
		}
	}
}

// Review only the visible ZIPs in Prism's library. Keep names and tokens on
// the host, with the single-use plan, and return counts and sizes to the page.
type prismPackSelection map[string][]prismFile

func reviewPrismPacks(id string) (prismPackSelection, map[string]any, error) {
	_, root, instance, err := openPrismInstance(id)
	if err != nil {
		return nil, nil, err
	}
	defer root.Close()
	defer instance.Close()
	packs, summary := prismPackSelection{}, map[string]any{}
	for _, section := range []string{"resources", "shaders"} {
		folder, rows, skipped, err := prismFiles(instance, section)
		if err != nil {
			summary[section] = map[string]bool{"unavailable": true}
			continue
		}
		if folder == nil {
			continue
		}
		folder.Close()
		var size int64
		files := []prismFile{}
		for _, row := range rows {
			if !row.Enabled || row.Size == 0 {
				skipped++
				continue
			}
			files = append(files, row)
			size += row.Size
		}
		if len(files) > 512 || size > 1<<30 {
			summary[section] = map[string]bool{"unavailable": true}
			continue
		}
		summary[section] = map[string]any{"count": len(files), "size": size, "skipped": skipped}
		if len(files) > 0 {
			packs[section] = files
		}
	}
	return packs, summary, nil
}

func copyPrismPacks(ctx context.Context, instance, stage *os.Root, packs prismPackSelection) error {
	game, _, err := openPrismGame(instance)
	if err != nil || game == nil {
		return errPrismChanged
	}
	defer game.Close()
	target, err := openPrismChild(stage, "minecraft")
	if err != nil {
		return err
	}
	defer target.Close()
	var total int64
	for _, files := range packs {
		for _, row := range files {
			total += row.Size
		}
	}
	if free, err := prismFree(target.Name()); err != nil || free < uint64(total)+prismReserve {
		return errors.New("Free more space or leave the packs in the original.")
	}
	for section, files := range packs {
		dir := prismSections[section]
		src, err := openPrismChild(game, dir)
		if err != nil {
			return err
		}
		defer src.Close()
		if err := target.Mkdir(dir, 0700); err != nil {
			return err
		}
		dst, err := openPrismChild(target, dir)
		if err != nil {
			return err
		}
		defer dst.Close()
		for _, row := range files {
			f, size, token, err := openPrismToken(src, row.Name, maxPrismJar)
			if err != nil {
				return errPrismChanged
			}
			if token != row.ID || size != row.Size {
				err = errPrismChanged
			} else if err = writePrism(ctx, dst, row.Name, f, size); err == nil {
				if token, err = prismToken(f, row.Name); err == nil && token != row.ID {
					err = errPrismChanged
				}
			}
			f.Close()
			if err != nil {
				return err
			}
		}
	}
	return nil
}
