package install

import (
	"path/filepath"
	"strings"

	"golang.org/x/sys/windows/registry"
)

const protocolPath = `Software\Classes\gameharbor`
const commandPath = `shell\open\command`
const protocolLabel = "URL:Game Harbor invitation"

func inviteCommand(app string) string {
	return `"` + app + `" --review-invite "%1"`
}

// Never replace an unrelated handler. The per-user installation path changes
// on each update, so check the previous command against our version layout.
func ownsProtocol(root registry.Key, home string) bool {
	label, _, err := root.GetStringValue("")
	if err != nil || label != protocolLabel {
		return false
	}
	key, err := registry.OpenKey(root, commandPath, registry.QUERY_VALUE)
	if err != nil {
		return false
	}
	defer key.Close()
	command, _, err := key.GetStringValue("")
	if err != nil || !strings.HasPrefix(command, `"`) {
		return false
	}
	app, _, _ := strings.Cut(command[1:], `"`)
	version := filepath.Base(filepath.Dir(app))
	return versionName(version) && command == inviteCommand(filepath.Join(home, "program", version, appName))
}

// A failed first setup can leave the newly created key empty, or just
// the label and part of shell\open\command. Resume only those exact states.
// A populated command is handled exclusively by ownsProtocol above.
func incompleteProtocol(root registry.Key) bool {
	info, err := root.Stat()
	if err != nil {
		return false
	}
	if info.ValueCount == 0 {
		return info.SubKeyCount == 0
	}
	label, _, err := root.GetStringValue("")
	if err != nil || label != protocolLabel || info.ValueCount != 1 {
		return false
	}
	for _, sub := range []string{`shell`, `shell\open`, commandPath} {
		if info.SubKeyCount == 0 {
			return true
		}
		if info.SubKeyCount != 1 {
			return false
		}
		k, err := registry.OpenKey(root, sub, registry.READ)
		if err != nil {
			return false
		}
		info, err = k.Stat()
		k.Close()
		if err != nil || info.ValueCount != 0 {
			return false
		}
	}
	return info.SubKeyCount == 0
}

func registerProtocol(path, home, app string) error {
	root, exists, err := registry.CreateKey(registry.CURRENT_USER, path, registry.READ|registry.WRITE)
	if err != nil {
		return err
	}
	defer root.Close()
	if exists && !ownsProtocol(root, home) && !incompleteProtocol(root) {
		return nil // Leave the other handler and the paste fallback intact.
	}
	if err := root.SetStringValue("", protocolLabel); err != nil {
		return err
	}
	cmd, _, err := registry.CreateKey(root, commandPath, registry.WRITE)
	if err != nil {
		return err
	}
	defer cmd.Close()
	if err := cmd.SetStringValue("", inviteCommand(app)); err != nil {
		return err
	}
	return root.SetStringValue("URL Protocol", "")
}

func unregisterProtocol(path, home string) {
	root, err := registry.OpenKey(registry.CURRENT_USER, path, registry.READ|registry.WRITE)
	if err != nil {
		return
	}
	defer root.Close()
	if !ownsProtocol(root, home) {
		return
	}
	// Remove only our values. DeleteKey refuses to remove keys with children.
	for _, sub := range []string{commandPath, `shell\open`, `shell`, ""} {
		k, err := registry.OpenKey(root, sub, registry.READ|registry.WRITE)
		if err != nil {
			return
		}
		if sub == commandPath || sub == "" {
			k.DeleteValue("")
		}
		if sub == "" {
			k.DeleteValue("URL Protocol")
		}
		info, err := k.Stat()
		k.Close()
		if err == nil && info.SubKeyCount == 0 && info.ValueCount == 0 {
			registry.DeleteKey(registry.CURRENT_USER, filepath.Join(path, sub))
		}
	}
}
