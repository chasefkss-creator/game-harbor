package minecraft

import (
	"errors"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
)

var errPackLink = errors.New("Pack settings must be ordinary files in the world folder.")

// copyPackSettings copies what the owner and the mods may have changed in a
// bundled pack: its settings, scripts and other data. Mod programs are left out,
// because every start installs those from the pinned download. It copies nothing
// and reports false for other packs, and before a pack's first setup finished.
func copyPackSettings(p Pack, from, to string) (bool, error) {
	r := p.technic()
	if r == nil {
		return false, nil
	}
	marker := filepath.Join(from, technicMarker)
	info, err := os.Lstat(marker)
	if os.IsNotExist(err) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	if !info.Mode().IsRegular() || info.Size() > 1024 {
		return false, errPackLink
	}
	raw, err := os.ReadFile(marker)
	if err != nil {
		return false, err
	}
	if strings.TrimSpace(string(raw)) != r.archive.digest {
		return false, nil // Another pack's files. The next start refuses these.
	}
	for _, folder := range append([]string{"config", "scripts", "mods"}, r.folders...) {
		if err = copyPackFolder(filepath.Join(from, folder), filepath.Join(to, folder), folder == "mods"); err != nil {
			return false, err
		}
	}
	// With this marker, the next start keeps these settings instead of the defaults.
	return true, writeText(to, technicMarker, r.archive.digest+"\n")
}

func copyPackFolder(from, to string, mods bool) error {
	return filepath.WalkDir(from, func(path string, d fs.DirEntry, err error) error {
		if path == from && os.IsNotExist(err) {
			return os.MkdirAll(filepath.Dir(to), 0700) // The owner removed this folder.
		}
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(from, path)
		if err != nil {
			return err
		}
		dest := filepath.Join(to, rel)
		if d.IsDir() {
			if mods && strings.EqualFold(d.Name(), "memory_repo") {
				return fs.SkipDir // Forge extracts this again.
			}
			return os.MkdirAll(dest, 0700)
		}
		if mods && technicCode(d.Name()) {
			return nil
		}
		if !d.Type().IsRegular() {
			return errPackLink
		}
		in, err := os.Open(path)
		if err != nil {
			return err
		}
		defer in.Close()
		out, err := os.OpenFile(dest, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
		if err != nil {
			return err
		}
		_, err = io.Copy(out, in)
		if err == nil {
			err = out.Sync()
		}
		return errors.Join(err, out.Close())
	})
}
