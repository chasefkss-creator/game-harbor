package main

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	_ "embed"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"gameharbor/windows/internal/minecraft"
	"gameharbor/windows/internal/preflight"
	"gameharbor/windows/internal/social"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"time"
)

//go:embed trials.js
var trialsJS string

type trialRequest struct {
	World, Pack, Backup, Name, Players string
	Accepted                           bool
}

type trialPack struct {
	Key, Name, Game, Loader string
	Mods                    int
}

type trialWorld struct{ ID, Name, Game, Pack, Players string }

type trialBackup struct {
	ID, Name, Game, Pack string
	At                   time.Time
}

type trialResult struct {
	ID, Name, Game, Pack string
	At                   time.Time
	ReadySeconds         *float64
	Active               bool
}

type modComparison struct {
	Added, Removed []string
	Kept           int
	From, To       string
}

func trialPackKey(p minecraft.Pack) string {
	raw, _ := json.Marshal(p)
	sum := sha256.Sum256(raw)
	return hex.EncodeToString(sum[:12])
}

// trialPacks includes imported packs, presets, saved profiles and packs in use.
func (a *app) trialPacks(worlds []minecraft.World) ([]minecraft.Pack, error) {
	var result []minecraft.Pack
	seen := map[string]bool{}
	add := func(p minecraft.Pack) {
		key := trialPackKey(p)
		if p.Game != "" && !seen[key] {
			seen[key] = true
			result = append(result, p)
		}
	}
	for _, w := range worlds {
		add(minecraft.Vanilla(w.Pack.Game))
	}
	for _, p := range a.packs {
		add(p)
	}
	profiles, err := minecraft.Profiles(a.home)
	for _, p := range profiles {
		add(p.Pack)
	}
	for _, w := range worlds {
		add(w.Pack)
	}
	return result, err
}

func trialModName(m minecraft.Mod) string {
	if len(m.SHA512) >= 12 && m.URL == "harbor-local:"+m.SHA512 {
		return "Local mod " + m.SHA512[:12]
	}
	name := path.Base(m.URL)
	if decoded, err := url.PathUnescape(name); err == nil {
		return decoded
	}
	return name
}

func compareMods(from, to minecraft.Pack) modComparison {
	result := modComparison{Added: []string{}, Removed: []string{}, From: from.Name, To: to.Name}
	before := map[string]bool{}
	for _, m := range from.Mods {
		before[m.SHA512] = true
	}
	after := map[string]bool{}
	for _, m := range to.Mods {
		after[m.SHA512] = true
		if before[m.SHA512] {
			result.Kept++
		} else {
			result.Added = append(result.Added, trialModName(m))
		}
	}
	for _, m := range from.Mods {
		if !after[m.SHA512] {
			result.Removed = append(result.Removed, trialModName(m))
		}
	}
	return result
}

func (a *app) minecraftIdle() bool {
	state := a.host.Status().State
	return state == "stopped" || state == "failed"
}

// trialActive reports whether the open Minecraft server is a private trial.
func (a *app) trialActive() bool {
	if a.world.ID == "" || a.minecraftIdle() {
		return false
	}
	_, err := os.Lstat(filepath.Join(minecraft.TrialRoot(a.home), "world-"+a.world.ID))
	return err == nil
}

// backupWorld saves a separate copy before a start. New worlds have nothing to
// back up. Call it while the world is stopped, and do not start on an error.
func (a *app) backupWorld(w minecraft.World) error {
	if !w.Generated(a.home) {
		return nil
	}
	_, err := minecraft.BackupWorld(a.home, w)
	return err
}

func (a *app) trials(operation, payload string) (any, error) {
	var q trialRequest
	if payload != "" && json.Unmarshal([]byte(payload), &q) != nil {
		return nil, errors.New("Invalid Safe Copy request.")
	}
	switch operation {
	case "list":
		return a.trialList(), nil
	case "stop":
		if !a.trialActive() {
			return nil, errors.New("No trial is running.")
		}
		return nil, a.host.Stop()
	case "restore":
		return minecraft.RestoreBackup(a.home, q.Backup, q.Name)
	case "backup", "compare", "start":
	default:
		return nil, errors.New("Unsupported Safe Copy action.")
	}

	worlds, _ := minecraft.Library(a.home)
	var world minecraft.World
	for _, w := range worlds {
		if w.ID == q.World {
			world = w
			break
		}
	}
	if world.ID == "" || !world.Generated(a.home) {
		return nil, errors.New("Choose a saved world.")
	}
	if operation == "backup" {
		return minecraft.BackupWorld(a.home, world)
	}
	pack := world.Pack
	if q.Pack != "" {
		found := false
		packs, _ := a.trialPacks(worlds)
		for _, p := range packs {
			if trialPackKey(p) == q.Pack && p.Game == world.Pack.Game {
				pack, found = p, true
				break
			}
		}
		if !found {
			return nil, errors.New("Choose a pack for the exact Minecraft version of this save.")
		}
	}
	if operation == "compare" {
		return compareMods(world.Pack, pack), nil
	}
	return nil, a.startTrial(world, pack, q)
}

func (a *app) trialList() any {
	var warnings []string
	note := func(err error) {
		if err != nil {
			warnings = append(warnings, err.Error())
		}
	}
	library, err := minecraft.Library(a.home)
	note(err)
	worlds := []trialWorld{}
	for _, w := range library {
		if w.Generated(a.home) {
			players := ""
			for i, name := range w.Players {
				if i > 0 {
					players += ", "
				}
				players += name
			}
			worlds = append(worlds, trialWorld{ID: w.ID, Name: w.Name, Game: w.Pack.Game, Pack: w.Pack.Name, Players: players})
		}
	}
	available, err := a.trialPacks(library)
	note(err)
	packs := []trialPack{}
	for _, p := range available {
		packs = append(packs, trialPack{Key: trialPackKey(p), Name: p.Name, Game: p.Game, Loader: p.Loader, Mods: len(p.Mods)})
	}
	saved, err := minecraft.Backups(a.home)
	note(err)
	backups := []trialBackup{}
	for _, b := range saved {
		backups = append(backups, trialBackup{ID: b.ID, Name: b.World.Name, Game: b.World.Pack.Game, Pack: b.World.Pack.Name, At: b.At})
	}
	history, err := minecraft.Trials(a.home)
	note(err)
	active := a.trialActive()
	trials := []trialResult{}
	for i, t := range history {
		if i == 12 {
			break
		}
		trials = append(trials, trialResult{ID: t.ID, Name: t.Name, Game: t.Pack.Game, Pack: t.Pack.Name, At: t.At, ReadySeconds: t.ReadySeconds, Active: active && t.ID == a.world.ID})
	}
	return map[string]any{"worlds": worlds, "packs": packs, "backups": backups, "trials": trials,
		"busy": !a.minecraftIdle(), "active": active, "status": a.host.Status(), "warnings": warnings}
}

func (a *app) startTrial(world minecraft.World, pack minecraft.Pack, q trialRequest) error {
	if !q.Accepted {
		return errors.New("Review and accept the Minecraft EULA first.")
	}
	players, err := minecraft.Players(q.Players)
	if err != nil {
		return err
	}
	if !a.minecraftIdle() {
		return errors.New("Save and stop the current Minecraft server first.")
	}
	release, ok := minecraft.FindRelease(pack.Game)
	if !ok {
		return errors.New("This Minecraft version isn’t in this build.")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	java, major := preflight.JavaVersion(ctx, release.Java)
	if major < release.Java {
		return fmt.Errorf("Minecraft %s requires Java %d or newer. Install Java with the PATH option and reopen Game Harbor.", release.Version, release.Java)
	}
	if len(pack.Mods) > 0 && a.window.Message("Trust server mods?", fmt.Sprintf("Run %s with Fabric %s and %d mods? Only run trusted code.", pack.Name, pack.Loader, len(pack.Mods)), 0x134) != 6 {
		return errors.New("Trial cancelled.")
	}
	port := 25565
	if conf, err := preflight.Load(a.home); err == nil {
		port = conf.Port
	}
	trial, err := minecraft.CreateTrial(a.home, world, pack)
	if err != nil {
		return err
	}
	trial.Players = players
	if err = trial.Store(minecraft.TrialRoot(a.home)); err != nil {
		return err
	}
	a.world = trial
	a.live = social.Room{Game: "Minecraft", Session: rand.Text(), Version: pack.Game, Pack: pack.Name}
	return a.host.StartTrial(a.home, trial, java, port)
}
