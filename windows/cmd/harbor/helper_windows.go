package main

import (
	"embed"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"sync/atomic"
)

//go:embed helper/*
var helperFS embed.FS
var helperBusy atomic.Bool

func (a *app) openHelper() error {
	if !helperBusy.CompareAndSwap(false, true) {
		return errors.New("Pack Helper is already open. Check your browser.")
	}
	running := false
	defer func() {
		if !running {
			helperBusy.Store(false)
		}
	}()
	data, e := helperFS.ReadFile("helper/PackHelper.exe")
	if e != nil {
		return errors.New("Pack Helper was not included in this build.")
	}
	dir, e := os.MkdirTemp(a.home, "pack-helper-")
	if e != nil {
		return e
	}
	exe := filepath.Join(dir, "PackHelper.exe")
	cleanup := func() { os.Remove(exe); os.Remove(dir) }
	if e = os.WriteFile(exe, data, 0700); e != nil {
		cleanup()
		return e
	}
	cmd := exec.Command(exe)
	cmd.Dir = dir
	if key := a.curseKey(); key != "" {
		cmd.Env = append(os.Environ(), "GAME_HARBOR_CURSEFORGE_KEY="+key)
	}
	if e = cmd.Start(); e != nil {
		cleanup()
		return e
	}
	running = true
	go func() { cmd.Wait(); cleanup(); helperBusy.Store(false) }()
	return nil
}
