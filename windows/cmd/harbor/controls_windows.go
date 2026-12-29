package main

import (
	"errors"
	"gameharbor/windows/internal/minecraft"
	"strings"
	"time"
)

func (a *app) controls(session, action string) (any, error) {
	if a.minecraftIdle() || a.trialActive() {
		return nil, nil
	}
	if action == "current" {
		return map[string]string{"name": a.world.Name, "id": a.live.Session, "world": a.world.ID}, nil
	}
	if session == "" || session != a.live.Session {
		return nil, errors.New("Reopen the current server controls.")
	}
	switch action {
	case "backup":
		copies, e := minecraft.Backups(a.home)
		if e != nil {
			return nil, e
		}
		var at time.Time
		for _, b := range copies {
			if b.World.ID == a.world.ID && b.At.After(at) {
				at = b.At
			}
		}
		if at.IsZero() {
			return "No Safe Copy backup found. Stop the server to create one.", nil
		}
		return "Last backup: " + at.Local().Format("Jan 2 2006, 3:04 PM"), nil
	case "stop":
		return nil, a.host.Stop()
	case "restart":
		if a.host.Status().State != "running" {
			return nil, errors.New("Wait for startup.")
		}
		w := a.world
		if e := a.host.Stop(); e != nil {
			return nil, e
		}
		a.night.restart = nightHash(w)
		return "Saving before restart…", nil
	}
	return a.host.Control(action)
}
func (a *app) restartWorld(id, sig string) {
	if a.host.Status().State != "stopped" {
		a.night.Notice = "Restart cancelled because the last session failed."
		return
	}
	w, e := a.nightWorld(id)
	if e == nil && nightHash(w) != sig {
		e = errors.New("Settings changed. Start the server manually.")
	}
	if e == nil {
		e = a.backupWorld(w)
	}
	if e == nil {
		e = a.startApproved(w, strings.Join(w.Players, ","), w.Anyone, true)
	}
	if e != nil {
		a.night.Notice = e.Error()
	}
}
