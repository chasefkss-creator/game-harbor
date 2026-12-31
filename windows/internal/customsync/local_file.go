package customsync

import (
	"os"
	"path/filepath"
)

// OpenLocalFile opens one bounded regular file directly inside a checked
// local directory. Reject links, Windows reparse points and file replacement.
func OpenLocalFile(root *os.Root, name string, limit int64) (*os.File, int64, error) {
	if !filepath.IsLocal(name) || filepath.Base(name) != name {
		return nil, 0, scanUnsafe
	}
	st, err := root.Lstat(name)
	if err != nil || !st.Mode().IsRegular() || scanReparse(st) || st.Size() > limit || !scanSingle(root, name, st) {
		return nil, 0, scanUnsafe
	}
	f, err := root.OpenFile(name, os.O_RDONLY|scanOpenFlags, 0)
	if err != nil {
		return nil, 0, scanUnsafe
	}
	if opened, e := f.Stat(); e != nil || !scanSame(st, opened) {
		f.Close()
		return nil, 0, scanChanged
	}
	return f, st.Size(), nil
}
