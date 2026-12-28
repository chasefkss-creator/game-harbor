package minecraft

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
)

type Options struct {
	Mode, Difficulty, Seed                string
	Players, RAM, View, Simulation, Hours int
	PVP, Monsters                         bool
}

func Defaults() Options {
	return Options{Mode: "survival", Difficulty: "easy", Players: 6, RAM: 4, View: 8, Simulation: 6, PVP: true, Monsters: true}
}

var seedPattern = regexp.MustCompile("^[a-zA-Z0-9 .+_-]{0,64}$")

func (o Options) Validate() error {
	if !seedPattern.MatchString(o.Seed) {
		return errors.New("Use up to 64 letters, digits, spaces or . + _ - in the world seed.")
	}
	if !slices.Contains([]string{"survival", "creative", "flat"}, o.Mode) ||
		!slices.Contains([]string{"peaceful", "easy", "normal", "hard"}, o.Difficulty) ||
		!slices.Contains([]int{2, 4, 6, 8, 10, 12}, o.Players) ||
		!slices.Contains([]int{3, 4, 6, 8}, o.RAM) ||
		!slices.Contains([]int{6, 8, 10, 12}, o.View) ||
		!slices.Contains([]int{4, 6, 8, 10}, o.Simulation) ||
		!slices.Contains([]int{0, 1, 2, 4}, o.Hours) {
		return errors.New("Select supported Minecraft settings or reset to defaults.")
	}
	return nil
}

func (o Options) properties() string {
	level, mode := "normal", o.Mode
	if mode == "flat" {
		level, mode = "flat", "creative"
	}
	return fmt.Sprintf("gamemode=%s\nlevel-type=minecraft\\:%s\nlevel-seed=%s\ndifficulty=%s\nmax-players=%d\nview-distance=%d\nsimulation-distance=%d\npvp=%t\nspawn-monsters=%t\nenable-command-block=false\nspawn-protection=0\nenforce-secure-profile=true\n", mode, level, o.Seed, o.Difficulty, o.Players, o.View, o.Simulation, o.PVP, o.Monsters)
}

func (o Options) commands(version string) string {
	// Already generated worlds store difficulty in level.dat.
	commands := "difficulty " + o.Difficulty + "\n"
	var major, minor, patch int
	fmt.Sscanf(version, "%d.%d.%d", &major, &minor, &patch)
	if major == 1 && (minor < 21 || minor == 21 && patch < 9) {
		return commands
	}
	pvp, spawn, blocks := "minecraft:pvp", "minecraft:spawn_monsters", "minecraft:command_blocks_work"
	if major == 1 && minor == 21 && patch < 11 {
		pvp, spawn, blocks = "pvp", "spawnMonsters", "commandBlocksEnabled"
	}
	return commands + fmt.Sprintf("gamerule %s false\ngamerule %s %t\ngamerule %s %t\n", blocks, pvp, o.PVP, spawn, o.Monsters)
}

type Profile struct {
	Name    string
	Pack    Pack
	Options Options
}

func Profiles(root string) ([]Profile, error) {
	var list []Profile
	data, err := os.ReadFile(filepath.Join(root, "minecraft-profiles.json"))
	if os.IsNotExist(err) {
		return nil, nil
	}
	if err != nil || json.Unmarshal(data, &list) != nil {
		return nil, errors.New("Could not read saved Minecraft profiles.")
	}
	for _, p := range list {
		if !validTitle(p.Name) || p.Pack.validate() != nil || p.Options.Validate() != nil {
			return nil, errors.New("Check the saved Minecraft profile file.")
		}
	}
	return list, nil
}

func SaveProfile(root string, p Profile, remove bool) error {
	p.Name = strings.TrimSpace(p.Name)
	if !validTitle(p.Name) {
		return errors.New("Give the profile a name of 1–60 characters without & or backslashes.")
	}
	list, err := Profiles(root)
	if err != nil {
		return err
	}
	i := slices.IndexFunc(list, func(existing Profile) bool { return strings.EqualFold(p.Name, existing.Name) })
	if remove {
		if i < 0 {
			return errors.New("Select a saved profile.")
		}
		list = slices.Delete(list, i, i+1)
	} else {
		if err = p.Options.Validate(); err != nil {
			return err
		}
		if err = p.Pack.validate(); err != nil {
			return err
		}
		if i < 0 {
			list = append(list, p)
		} else {
			list[i] = p
		}
	}
	data, err := json.Marshal(list)
	if err != nil {
		return err
	}
	return writeText(root, "minecraft-profiles.json", string(data))
}

func (w World) Generated(root string) bool {
	_, err := os.Stat(filepath.Join(w.directory(root), "world", "level.dat"))
	return !os.IsNotExist(err)
}

func (w World) Settings(root string) Options {
	if w.Options != nil {
		return *w.Options
	}
	o := Defaults()
	// Read supported values from older Windows worlds without changing their files.
	data, err := os.ReadFile(filepath.Join(w.directory(root), "server.properties"))
	if err != nil {
		return o
	}
	for _, line := range strings.Split(string(data), "\n") {
		key, value, _ := strings.Cut(strings.TrimSpace(line), "=")
		candidate := o
		switch key {
		case "difficulty":
			candidate.Difficulty = value
		case "gamemode":
			candidate.Mode = value
		case "level-seed":
			candidate.Seed = value
		case "max-players":
			fmt.Sscan(value, &candidate.Players)
		case "view-distance":
			fmt.Sscan(value, &candidate.View)
		case "simulation-distance":
			fmt.Sscan(value, &candidate.Simulation)
		case "spawn-monsters":
			candidate.Monsters = value != "false"
		case "pvp":
			candidate.PVP = value != "false"
		}
		if candidate.Validate() == nil {
			o = candidate
		}
	}
	if strings.Contains(string(data), "level-type=minecraft\\:flat") {
		o.Mode = "flat"
	}
	return o
}
