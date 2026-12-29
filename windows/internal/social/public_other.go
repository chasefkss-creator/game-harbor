//go:build !linux

package social

import (
	"errors"
	"os"
)

func lockPublic(string) (*os.File, error) {
	return nil, errors.New("Public hosting requires Linux storage locks.")
}
func syncPublicDir(string) error { return errors.New("Public hosting requires Linux storage locks.") }
