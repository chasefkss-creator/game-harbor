//go:build !linux && !windows

package social

import "errors"

func localListeners() ([]localListener, error) {
	return nil, errors.New("Finding servers is not available on this system.")
}
