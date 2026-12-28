package main

import (
	"io"
	"os"
	"path/filepath"
	"syscall"
)

// The optional app-wide secret is private to this Linux user. Open without
// following symbolic links or blocking on a named pipe.
func localCurseKey() string {
	home, err := os.UserHomeDir()
	if err != nil || !filepath.IsAbs(home) {
		return ""
	}
	path := filepath.Join(home, ".config", "game-harbor", "curseforge.key")
	f, err := os.OpenFile(path, os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0)
	if err != nil {
		if !os.IsNotExist(err) {
			return ignoredKey()
		}
		return ""
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil || !st.Mode().IsRegular() || st.Mode().Perm() != 0600 || st.Sys().(*syscall.Stat_t).Uid != uint32(os.Geteuid()) {
		return ignoredKey()
	}
	b, err := io.ReadAll(io.LimitReader(f, 515))
	if err != nil || len(b) == 0 {
		return ignoredKey()
	}
	return string(b)
}
