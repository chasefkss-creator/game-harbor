//go:build !linux

package social

import "os/exec"

func prepareGuestLaunch(*exec.Cmd, string, string) error { return nil }
