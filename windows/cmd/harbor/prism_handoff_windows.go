package main

import (
	"errors"
	"path/filepath"
	"regexp"
)

var importArchive = regexp.MustCompile(`(?i)^[a-z0-9_+@()\[\]!-][a-z0-9_+@() .\[\],!~-]{0,155}\.(zip|mrpack|jar)$`)
var handoffSlug = regexp.MustCompile(`^[A-Za-z0-9_-]{1,64}$`)
var curseforgeNumber = regexp.MustCompile(`^[1-9][0-9]{0,8}$`)

// Prism owns inspection, target selection and installation. Never forward a
// browser-provided command, path, URL or launch argument to the executable.
func prismHandoff(op string, q prismRequest) (any, error) {
	if op == "imports" || q.File != "" {
		root, err := openPrismDownloads()
		if err != nil {
			return nil, err
		}
		defer root.Close()
		files, err := findPrismFiles(root, importArchive, 512<<20)
		if err != nil {
			return nil, err
		}
		if op == "imports" {
			return map[string]any{"files": files}, nil
		}
		if !q.Confirm {
			return nil, errInvalid
		}
		for _, row := range files {
			if row.ID == q.File {
				return sendPrism("--import", filepath.Join(root.Name(), row.File))
			}
		}
		return nil, errors.New("File changed. Refresh Downloads and choose it again.")
	}
	if !q.Confirm {
		return nil, errInvalid
	}
	switch {
	case q.Ref != "":
		id, err := resolvePrismLibrary(q.Ref)
		if err != nil {
			return nil, err
		}
		if !validPrismID(id) {
			return nil, errInvalid
		}
		return sendPrism("--show", id)
	case q.Instance != "":
		_, root, instance, err := openPrismInstance(q.Instance)
		if err != nil {
			return nil, err
		}
		defer root.Close()
		defer instance.Close()
		if _, _, err := readPrismToken(instance, "instance.cfg", 1<<20); err != nil {
			return nil, errPrismChanged
		}
		return sendPrism("--show", q.Instance)
	case handoffSlug.MatchString(q.Slug):
		return sendPrism("--import", "modrinth://modpack/"+q.Slug)
	case curseforgeNumber.MatchString(q.Project) && curseforgeNumber.MatchString(q.Release):
		return sendPrism("--import", "curseforge://install?addonId="+q.Project+"&fileId="+q.Release)
	case q.Section == "catalog":
		return sendPrism("--show-window")
	}
	return nil, errors.New("Choose an import file, Modrinth slug or numeric CurseForge IDs.")
}

func sendPrism(args ...string) (any, error) {
	wait, err := prismStart(args...)
	if err != nil {
		return nil, err
	}
	if wait != nil {
		go wait()
	}
	return map[string]bool{"requested": true}, nil
}
