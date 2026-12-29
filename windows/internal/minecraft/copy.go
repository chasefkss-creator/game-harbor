package minecraft

import (
	"crypto/rand"
	"encoding/hex"
	"errors"
	"io"
	"io/fs"
	"os"
	"path/filepath"
)

// Copy a stopped world under a new ID. Only make the new library entry
// visible after every save file has been copied.
func CopyWorld(root string, w World, name string) (World, error) {
	if !validTitle(name) {
		return World{}, errors.New("Give the copy a new name.")
	}
	source := w.directory(root)
	lock, err := os.OpenFile(filepath.Join(source, "harbor.lock"), os.O_CREATE|os.O_RDWR, 0600)
	if err != nil {
		return World{}, err
	}
	defer lock.Close()
	if lockFile(lock) != nil {
		return World{}, errors.New("Stop this world before copying it.")
	}
	if err = serverStopped(source); err != nil {
		return World{}, err
	}
	save := filepath.Join(source, "world")
	if !w.Generated(root) {
		return World{}, errors.New("Start and save this world first.")
	}
	temp, err := os.MkdirTemp(root, ".copy-")
	if err != nil {
		return World{}, err
	}
	defer os.RemoveAll(temp)
	err = filepath.WalkDir(save, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(save, path)
		if err != nil {
			return err
		}
		dest := filepath.Join(temp, "world", rel)
		if d.IsDir() {
			return os.Mkdir(dest, 0700)
		}
		if !d.Type().IsRegular() {
			return errors.New("World copies require ordinary files.")
		}
		if d.Name() == "session.lock" {
			return nil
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
		closeErr := out.Close()
		if err != nil {
			return err
		}
		return closeErr
	})
	if err != nil {
		return World{}, err
	}
	var id [8]byte
	if _, err = rand.Read(id[:]); err != nil {
		return World{}, err
	}
	options := w.Settings(root)
	w.ID = hex.EncodeToString(id[:])
	w.Name = name
	w.Options = &options
	w.Anyone = false
	dest := w.directory(root)
	if err = os.Rename(temp, dest); err != nil {
		return World{}, err
	}
	if err = w.Store(root); err != nil {
		os.RemoveAll(dest)
		return World{}, err
	}
	return w, nil
}
