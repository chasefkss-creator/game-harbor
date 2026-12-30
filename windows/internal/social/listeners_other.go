//go:build android || (!linux && !windows)

package social

func localListeners() ([]localListener, error) { return nil, denied }
