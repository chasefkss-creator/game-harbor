package install

import (
	"crypto/rand"
	"golang.org/x/sys/windows/registry"
	"path/filepath"
	"strings"
	"testing"
)

func TestInviteProtocol(t *testing.T) {
	path := `Software\GameHarborTest-` + rand.Text()
	home := filepath.Join(t.TempDir(), "Game Harbor")
	defer unregisterProtocol(path, home)
	for _, digit := range []string{"a", "b"} {
		app := filepath.Join(home, "program", strings.Repeat(digit, 32), appName)
		if err := registerProtocol(path, home, app); err != nil {
			t.Fatal(err)
		}
		root, err := registry.OpenKey(registry.CURRENT_USER, path, registry.READ)
		if err != nil {
			t.Fatal(err)
		}
		if _, _, err = root.GetStringValue("URL Protocol"); err != nil || !ownsProtocol(root, home) {
			t.Fatal("protocol missing", err)
		}
		root.Close()
		cmd, err := registry.OpenKey(registry.CURRENT_USER, path+`\`+commandPath, registry.READ)
		if err != nil {
			t.Fatal(err)
		}
		got, _, err := cmd.GetStringValue("")
		cmd.Close()
		if err != nil || got != `"`+app+`" --review-invite "%1"` {
			t.Fatal(got, err)
		}
	}
	unregisterProtocol(path, home)
	if key, err := registry.OpenKey(registry.CURRENT_USER, path, registry.READ); err == nil {
		key.Close()
		t.Fatal("protocol left behind")
	}
	foreign, _, err := registry.CreateKey(registry.CURRENT_USER, path, registry.READ|registry.WRITE)
	if err != nil {
		t.Fatal(err)
	}
	defer registry.DeleteKey(registry.CURRENT_USER, path)
	defer foreign.Close()
	if err = foreign.SetStringValue("", "another app"); err != nil {
		t.Fatal(err)
	}
	if err = registerProtocol(path, home, "dummy"); err != nil {
		t.Fatal(err)
	}
	unregisterProtocol(path, home)
	if v, _, err := foreign.GetStringValue(""); err != nil || v != "another app" {
		t.Fatal("clobbered other protocol", v, err)
	}
}

func TestInviteProtocolRepair(t *testing.T) {
	home := filepath.Join(t.TempDir(), "Game Harbor")
	app := filepath.Join(home, "program", strings.Repeat("c", 32), appName)
	for _, state := range []string{"empty", "label", "command", "foreign"} {
		t.Run(state, func(t *testing.T) {
			path := `Software\GameHarborTest-` + rand.Text()
			defer func() {
				for _, sub := range []string{commandPath, `shell\open`, `shell`, ""} {
					registry.DeleteKey(registry.CURRENT_USER, filepath.Join(path, sub))
				}
			}()
			root, _, err := registry.CreateKey(registry.CURRENT_USER, path, registry.READ|registry.WRITE)
			if err != nil {
				t.Fatal(err)
			}
			defer root.Close()
			if state != "empty" {
				if err := root.SetStringValue("", protocolLabel); err != nil {
					t.Fatal(err)
				}
			}
			if state == "command" || state == "foreign" {
				cmd, _, err := registry.CreateKey(root, commandPath, registry.READ|registry.WRITE)
				if err != nil {
					t.Fatal(err)
				}
				defer cmd.Close()
				if state == "foreign" {
					if err := cmd.SetStringValue("", `"another app.exe" "%1"`); err != nil {
						t.Fatal(err)
					}
				}
			}
			if err := registerProtocol(path, home, app); err != nil {
				t.Fatal(err)
			}
			if state == "foreign" {
				if ownsProtocol(root, home) {
					t.Fatal("replaced another app's command")
				}
			} else if _, _, err := root.GetStringValue("URL Protocol"); err != nil || !ownsProtocol(root, home) {
				t.Fatal("failed to resume setup", err)
			}
		})
	}
}
