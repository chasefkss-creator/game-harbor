package minecraft

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"reflect"
)

// This preset runs a vanilla server. The client release is still pinned.
const optimizedCode = "GH1.1KVo5zza.TB8JallB.26.3.0.20.1.d239f59b18c2a5957dd09a0988dc9aba53260fd4f062374dfb686fb85d38849073a7075ebb1deb721a3208b8a388b3e06e1adc4613cc58ef77f845662407c069"

func (p Pack) ClientCode() string {
	if p.SyncCode == "" && p.Game == "26.3" && p.Name == "Fabulously Optimized 15.0.0 (client)" && p.Loader == "" && len(p.Mods) == 0 {
		return optimizedCode
	}
	return p.SyncCode
}

const packShelf = "minecraft-packs.json"
const shelfMax = 32 << 20

// Only the validated manifest is needed to recreate server files. No world,
// player list, executable or third-party download is stored in this index.
func DownloadedPacks(home string) ([]Pack, error) {
	path := filepath.Join(home, packShelf)
	info, err := os.Lstat(path)
	if os.IsNotExist(err) {
		return nil, nil
	}
	invalid := errors.New("Game Harbor could not read minecraft-packs.json. Your saved worlds are still available.")
	if err != nil || !info.Mode().IsRegular() || info.Size() > shelfMax {
		return nil, invalid
	}
	data, err := os.ReadFile(path)
	var list []Pack
	if err != nil || json.Unmarshal(data, &list) != nil {
		return nil, invalid
	}
	for _, p := range list {
		if p.validate() != nil {
			return nil, invalid
		}
	}
	return list, nil
}

func SaveDownloadedPack(home string, p Pack) error {
	if err := p.validate(); err != nil {
		return err
	}
	list, err := DownloadedPacks(home)
	if err != nil {
		return err
	}
	for _, old := range list {
		if reflect.DeepEqual(old, p) {
			return nil
		}
	}
	data, err := json.Marshal(append(list, p))
	if err != nil || len(data) > shelfMax {
		return errors.New("Your pack library is full. No pack was added.")
	}
	if err := writeText(home, packShelf, string(data)); err != nil {
		return errors.New("Could not save this pack. Check free disk space and try again.")
	}
	return nil
}
