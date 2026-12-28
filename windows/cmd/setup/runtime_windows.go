package main

import (
	"errors"
	"gameharbor/windows/internal/desktop"
	"github.com/jchv/go-webview2/webviewloader"
	"os"
	"os/exec"
	"path/filepath"
)

func runtimeReady() bool {
	version, err := webviewloader.GetInstalledVersion()
	return err == nil && version != ""
}

func installRuntime() error {
	dir, err := os.MkdirTemp("", "GameHarbor-WebView-*")
	if err != nil {
		return err
	}
	defer os.Remove(dir)
	path := filepath.Join(dir, "MicrosoftEdgeWebview2Setup.exe")
	defer os.Remove(path)
	data, err := bundle.ReadFile("payload/MicrosoftEdgeWebview2Setup.exe")
	if err != nil {
		return err
	}
	if err = os.WriteFile(path, data, 0700); err != nil {
		return err
	}
	err = exec.Command(path, "/silent", "/install").Run()
	if !runtimeReady() {
		return errors.New("Microsoft WebView2 could not be installed. Check your internet connection and retry setup.")
	}
	return nil
}

func ensureRuntime(w *desktop.Window, finish func()) {
	if runtimeReady() {
		finish()
		return
	}
	w.Page("WINDOWS    /    SETUP", "Installing Microsoft WebView2", "Game Harbor needs this display component. Keep this PC online while Microsoft installs it.")
	w.BeforeClose = func() bool { return false }
	result := make(chan error, 1)
	go func() { result <- installRuntime() }()
	w.Tick = func() {
		select {
		case err := <-result:
			w.Tick = nil
			w.BeforeClose = nil
			if err != nil {
				w.Error(err)
				w.Button("Retry", 462, 519, 204, true, func() { ensureRuntime(w, finish) })
				w.Button("Close", 36, 519, 114, false, w.Close)
				return
			}
			finish()
		default:
		}
	}
}
