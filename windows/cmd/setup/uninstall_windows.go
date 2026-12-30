package main

import (
	"fmt"
	"gameharbor/windows/internal/desktop"
	"gameharbor/windows/internal/install"
	"strings"
)

const uninstallSection = "WINDOWS    /    UNINSTALL"

// installedPage opens instead of the network page when the app is installed.
func installedPage(w *desktop.Window, home string, update func()) {
	w.Page("WINDOWS    /    SETUP", "Game Harbor is installed", "Update or repair the app, or uninstall it and keep your worlds and settings.")
	w.Label("Update or repair", 36, 210, 635)
	w.Text("Install the version included with this setup file. Your worlds and settings stay in place.", 36, 240, 635, 50)
	w.Label("Uninstall", 36, 320, 635)
	w.Text("Remove the app and its Start menu shortcut. Review the details before anything is removed.", 36, 350, 635, 50)
	w.Button("Uninstall…", 36, 519, 134, false, func() { uninstallPage(w, home, update) })
	w.Button("Cancel", 275, 519, 110, false, w.Close)
	desktop.Focus(w.Button("Update or repair", 404, 519, 268, true, update))
}

func uninstallPage(w *desktop.Window, home string, update func()) {
	w.Page(uninstallSection, "Uninstall Game Harbor", "Save and stop your servers, then close Game Harbor before you continue.")
	w.Label("Removed", 36, 189, 635)
	w.Text("The Game Harbor app, including older installed versions, and its Start menu shortcut.", 36, 217, 635, 50)
	w.Label("Kept on this PC", 36, 280, 635)
	w.Text("Worlds, backups, settings, downloads and sign-ins stay in the folder below. Other games, Microsoft WebView2, and firewall and router rules also stay.", 36, 308, 635, 50)
	w.Note(home, 362, 40)
	confirmed := w.Check("I closed Game Harbor and want to remove the app.", 36, 430, 636)
	back := w.Button("Back", 36, 519, 114, false, func() { installedPage(w, home, update) })
	submit := w.Button("Uninstall", 404, 519, 268, true, func() {
		if !desktop.Checked(confirmed) {
			return
		}
		// Yes/No warning with No as the default.
		if w.Message("Uninstall Game Harbor?", "Remove the Game Harbor app from this Windows account? Your worlds and settings will be kept.", 0x134) != 6 {
			return
		}
		uninstall(w, home, update)
	})
	desktop.Enable(submit, false)
	w.Change(confirmed, func() { desktop.Enable(submit, desktop.Checked(confirmed)) })
	desktop.Focus(back)
}

func uninstall(w *desktop.Window, home string, update func()) {
	type outcome struct {
		removed install.Removal
		err     error
	}
	w.Page(uninstallSection, "Removing Game Harbor", "Checking the installed app files.")
	w.BeforeClose = func() bool { return false }
	done := make(chan outcome, 1)
	go func() {
		removed, err := install.Uninstall(home)
		done <- outcome{removed, err}
	}()
	w.Tick = func() {
		select {
		case result := <-done:
			w.Tick = nil
			w.BeforeClose = nil
			if result.err != nil {
				w.Error(result.err)
				uninstallPage(w, home, update)
				return
			}
			uninstalledPage(w, home, result.removed)
		default:
		}
	}
}

func uninstalledPage(w *desktop.Window, home string, removed install.Removal) {
	title := "Game Harbor was removed"
	if removed.Apps == 0 {
		title = "No verified app was removed"
	}
	w.Page(uninstallSection, title, "Your worlds and settings are still on this PC. Run setup again to reinstall.")
	w.Label("Your Game Harbor data", 36, 189, 635)
	w.Text(home, 36, 217, 635, 50)
	if len(removed.Kept) > 0 {
		w.Label("Also left in place", 36, 280, 635)
		w.Text("Setup could not confirm that these belong to the app, or Windows could not remove them.", 36, 308, 635, 44)
		w.Note(keptList(removed.Kept), 356, 145)
	}
	desktop.Focus(w.Button("Close", 404, 519, 268, true, w.Close))
}

func keptList(paths []string) string {
	const limit = 3
	if len(paths) <= limit {
		return strings.Join(paths, "\n")
	}
	return strings.Join(paths[:limit], "\n") + fmt.Sprintf("\nand %d more", len(paths)-limit)
}
