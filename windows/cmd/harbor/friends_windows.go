package main

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"syscall"
	"unicode"
	"unicode/utf8"

	"gameharbor/windows/internal/minecraft"
)

// Profiles are local address book entries. Each world owns its approved list.
type friendProfile struct {
	Name   string
	Player string
}

func (p friendProfile) validate() error {
	if p.Name == "" || utf8.RuneCountInString(p.Name) > 40 || strings.IndexFunc(p.Name, func(r rune) bool { return !unicode.IsPrint(r) }) >= 0 {
		return errors.New("Choose a display name of 1 to 40 characters.")
	}
	names, err := minecraft.Players(p.Player)
	if err != nil || len(names) != 1 || names[0] != p.Player {
		return errors.New("Enter one Minecraft Java name using 3 to 16 letters, numbers or underscores.")
	}
	return nil
}

func handleFriends(home string, action string, payload string) (any, error) {
	var change struct {
		Previous *friendProfile
		Profile  friendProfile
	}
	if action != "list" && action != "save" && action != "remove" {
		return nil, errors.New("Unknown friend action.")
	}
	if action != "list" {
		if err := json.Unmarshal([]byte(payload), &change); err != nil {
			return nil, errors.New("Choose a friend profile.")
		}
		// An exclusive handle serializes updates across dashboard windows.
		lockPath, err := syscall.UTF16PtrFromString(filepath.Join(home, "friends.lock"))
		if err != nil {
			return nil, err
		}
		lock, err := syscall.CreateFile(lockPath, syscall.GENERIC_WRITE, 0, nil, syscall.OPEN_ALWAYS, syscall.FILE_ATTRIBUTE_NORMAL, 0)
		if err != nil {
			return nil, errors.New("Could not lock friend profiles for editing. Try again.")
		}
		defer syscall.CloseHandle(lock)
	}

	path := filepath.Join(home, "friends.json")
	profiles := []friendProfile{}
	data, err := os.ReadFile(path)
	if err == nil {
		if json.Unmarshal(data, &profiles) != nil || profiles == nil {
			return nil, errors.New("Could not read saved friend profiles. Check friends.json.")
		}
	} else if !os.IsNotExist(err) {
		return nil, err
	}
	if action == "list" {
		return profiles, nil
	}

	if change.Previous != nil || action == "remove" {
		found := false
		for i, entry := range profiles {
			if change.Previous != nil && entry == *change.Previous {
				profiles = append(profiles[:i], profiles[i+1:]...)
				found = true
				break
			}
		}
		if !found {
			return nil, errors.New("This profile changed in another window. Reopen Friend profiles.")
		}
	}
	if action == "save" {
		p := change.Profile
		p.Name = strings.TrimSpace(p.Name)
		p.Player = strings.TrimSpace(p.Player)
		if err := p.validate(); err != nil {
			return nil, err
		}
		for _, entry := range profiles {
			if strings.EqualFold(entry.Player, p.Player) {
				return nil, errors.New("That Minecraft name is already saved. Choose Edit to change its profile.")
			}
		}
		profiles = append(profiles, p)
		sort.SliceStable(profiles, func(i, j int) bool {
			return strings.ToLower(profiles[i].Name) < strings.ToLower(profiles[j].Name)
		})
	}

	temp, err := os.CreateTemp(home, ".friends-*.tmp")
	if err != nil {
		return nil, err
	}
	defer os.Remove(temp.Name())
	err = json.NewEncoder(temp).Encode(profiles)
	if err == nil {
		err = temp.Sync()
	}
	closeErr := temp.Close()
	if err != nil {
		return nil, err
	}
	if closeErr != nil {
		return nil, closeErr
	}
	if err := os.Rename(temp.Name(), path); err != nil {
		return nil, err
	}
	return profiles, nil
}
