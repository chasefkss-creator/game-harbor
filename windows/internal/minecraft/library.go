package minecraft

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"unicode"
)

// Each record pins its version and pack for the life of its world.
// The legacy preview world keeps its original directory.
type World struct {
	ID, Name string
	Pack     Pack
	Players  []string
	Anyone   bool
	Options  *Options
}
type Pack struct {
	ClientRelease      string `json:",omitempty"`
	SyncCode           string `json:",omitempty"`
	Name, Game, Loader string
	LoaderFamily       string `json:",omitempty"`
	Mods               []Mod
	ServerDefaults     bool `json:",omitempty"`
}
type Mod struct {
	URL, SHA512 string
	Size        int64
}

var idPattern = regexp.MustCompile("^[a-f0-9]{16}$")

const oldID = "preview"

func FindRelease(version string) (Release, bool) {
	if version == "1.16.5" {
		return Release{Version: version, Java: 8}, true
	}
	for _, r := range Releases {
		if r.Version == version {
			return r, true
		}
	}
	return Release{}, false
}

func (w World) Directory(root string) string { return w.directory(root) }
func (w World) directory(root string) string {
	if w.ID == oldID {
		return filepath.Join(root, "minecraft-"+Version)
	}
	return filepath.Join(root, "world-"+w.ID)
}

// ValidWorldTitle lets backup imports validate a name before copying world data.
func ValidWorldTitle(name string) bool { return validTitle(name) }

func validTitle(name string) bool {
	return len([]rune(name)) <= 60 && strings.TrimSpace(name) != "" && strings.IndexFunc(name, func(r rune) bool { return !unicode.IsPrint(r) || strings.ContainsRune("\\&", r) }) == -1
}

func (w World) validate() error {
	if !validTitle(w.Name) {
		return errors.New("Give this server a name of 1–60 characters without & or backslashes.")
	}
	if w.ID == oldID {
		if w.Pack.Game != Version || w.Pack.Loader != "" {
			return errors.New("The original world requires Minecraft " + Version + ".")
		}
	} else if !idPattern.MatchString(w.ID) {
		return errors.New("Invalid world identifier.")
	}
	if w.Options != nil {
		if err := w.Options.Validate(); err != nil {
			return err
		}
	}
	return w.Pack.validate()
}

func Players(raw string) ([]string, error) {
	result := []string{}
	seen := map[string]bool{}
	for _, n := range strings.Split(raw, ",") {
		n = strings.TrimSpace(n)
		if n == "" {
			continue
		}
		if !playerName.MatchString(n) {
			return nil, errors.New("Use exact Minecraft Java names of 3–16 letters, numbers or underscores, separated by commas.")
		}
		if !seen[strings.ToLower(n)] {
			result = append(result, n)
			seen[strings.ToLower(n)] = true
		}
	}
	if len(result) == 0 || len(result) > 12 {
		return nil, errors.New("Enter 1 to 12 Minecraft Java names.")
	}
	return result, nil
}

func Create(root, name string, p Pack) (World, error) {
	return CreateConfigured(root, name, p, Defaults())
}
func CreateConfigured(root, name string, p Pack, o Options) (World, error) {
	var id [8]byte
	if _, err := rand.Read(id[:]); err != nil {
		return World{}, err
	}
	w := World{Name: strings.TrimSpace(name), ID: hex.EncodeToString(id[:]), Pack: p, Options: &o}
	if err := w.validate(); err != nil {
		return World{}, err
	}
	if err := os.Mkdir(w.directory(root), 0700); err != nil {
		return World{}, err
	}
	if err := w.Store(root); err != nil {
		return World{}, err
	}
	return w, nil
}

func (w World) Store(root string) error {
	if err := w.validate(); err != nil {
		return err
	}
	data, err := json.Marshal(w)
	if err != nil {
		return err
	}
	return writeText(w.directory(root), "harbor-world.json", string(data))
}

func Library(root string) ([]World, error) {
	dirs, err := os.ReadDir(root)
	if err != nil {
		return nil, err
	}
	var result []World
	var skipped int
	for _, d := range dirs {
		if !d.IsDir() || d.Type()&os.ModeSymlink != 0 {
			continue
		}
		id := strings.TrimPrefix(d.Name(), "world-")
		if d.Name() == "minecraft-"+Version {
			id = oldID
		} else if id == d.Name() || !idPattern.MatchString(id) {
			continue
		}
		path := filepath.Join(root, d.Name(), "harbor-world.json")
		info, e := os.Lstat(path)
		if id == oldID && os.IsNotExist(e) {
			result = append(result, World{ID: id, Name: "My preview world", Pack: Vanilla(Version)})
			continue
		}
		if e != nil || !info.Mode().IsRegular() || info.Size() > 1<<20 {
			skipped++
			continue
		}
		data, e := os.ReadFile(path)
		var w World
		if e != nil || json.Unmarshal(data, &w) != nil || w.ID != id || w.validate() != nil {
			skipped++
			continue
		}
		result = append(result, w)
	}
	sort.Slice(result, func(i, j int) bool { return result[i].Name < result[j].Name })
	if skipped != 0 {
		return result, fmt.Errorf("Could not read %d saved server record(s). Their files are still on this PC.", skipped)
	}
	return result, nil
}
