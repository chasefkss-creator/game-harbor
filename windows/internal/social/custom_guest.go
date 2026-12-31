package social

import (
	"context"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"time"
)

var customPrismFolderError = errors.New("Choose a local Prism instances folder without symbolic links or junctions, then check the pack again.")

// Prism can be installed before its first instance exists. Check the nearest
// existing directory, including its ancestors, without creating anything.
func customPrismFolder(dir string) bool {
	if !filepath.IsAbs(dir) {
		return false
	}
	for {
		st, err := os.Lstat(dir)
		if !os.IsNotExist(err) {
			return err == nil && st.IsDir() && directStore(dir)
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			return false
		}
		dir = parent
	}
}

// Record metadata before hashing. A change during verification or while
// waiting for the community response must invalidate this launch.
type customProfileStamp map[string]os.FileInfo

func (p *localPack) verifyCustomProfile(ctx context.Context, dir, id string) (customProfileStamp, error) {
	if p.info == nil || p.info.Digest != p.invite.CustomDigest || !directStore(filepath.Join(dir, id)) {
		return nil, invalidPack
	}
	plan, err := planClientPack(p.invite.Room.Version, p.info)
	if err != nil {
		return nil, err
	}
	root, err := os.OpenRoot(filepath.Join(dir, id))
	if err != nil {
		return nil, invalidPack
	}
	defer root.Close()
	stamp := customProfileStamp{}
	err = fs.WalkDir(root.FS(), ".", func(name string, d fs.DirEntry, err error) error {
		if err != nil || ctx.Err() != nil || d.Type()&os.ModeSymlink != 0 {
			return invalidPack
		}
		st, err := root.Lstat(name)
		if err != nil || !st.IsDir() && !st.Mode().IsRegular() {
			return invalidPack
		}
		stamp[name] = st
		// Don't put personal saves, logs and screenshots on the poll path.
		if d.IsDir() && (name == "minecraft/saves" || name == "minecraft/logs" || name == "minecraft/screenshots") {
			return fs.SkipDir
		}
		return nil
	})
	if err != nil || !checkPack(ctx, root, plan, false) || ctx.Err() != nil {
		return nil, errors.New("The custom profile changed or could not be verified before launch.")
	}
	return stamp, nil
}

// Polls check only file identities and metadata. Directories are included
// to catch added files. All payload and generated cache checks run in the
// cancellable install worker before the fresh-poll window starts.
func (p *localPack) customProfileReady(dir, id string) bool {
	folder := filepath.Join(dir, id)
	if len(p.stamp) == 0 || !directStore(folder) {
		return false
	}
	root, err := os.OpenRoot(folder)
	if err != nil {
		return false
	}
	defer root.Close()
	for name, before := range p.stamp {
		st, err := root.Lstat(name)
		if err != nil || !os.SameFile(st, before) || st.Mode() != before.Mode() || st.Size() != before.Size() || !st.ModTime().Equal(before.ModTime()) {
			return false
		}
	}
	return p.invite.Until > time.Now().Unix() && time.Since(p.finished) < 30*time.Second
}
