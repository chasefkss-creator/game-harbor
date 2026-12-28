package preflight

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/netip"
	"os"
	"path/filepath"
)

type Settings struct {
	Format  int     `json:"format"`
	Network Network `json:"network"`
	Port    int     `json:"port"`
	Forward bool    `json:"forward"`
}

func Home() (string, error) {
	base := os.Getenv("LOCALAPPDATA")
	if !filepath.IsAbs(base) {
		return "", errors.New("Windows could not locate your local app data folder.")
	}
	return filepath.Join(base, "Game Harbor Host"), nil
}

func Load(dir string) (Settings, error) {
	var s Settings
	raw, err := os.ReadFile(filepath.Join(dir, "settings.json"))
	if err != nil {
		return s, err
	}
	if json.Unmarshal(raw, &s) != nil || s.Format != 2 || !ValidPort(s.Port) {
		return Settings{}, errors.New("Choose a network and game port for this version of Game Harbor.")
	}
	return s, nil
}

func ValidPort(p int) bool {
	return p >= 1024 && p <= 65535 && p != 8798 && p != 8799 && p != 8808 && p != 8818
}
func (s Settings) Rule() string {
	return fmt.Sprintf("TCP    ·    PC   %s    ·    Internal and external port   %d", s.Network.Address, s.Port)
}
func (s Settings) Save(dir string, trusted bool) error {
	return s.save(dir, trusted, ValidateNetwork, CheckPort)
}
func (s Settings) save(dir string, trusted bool, validate func(Network) error, check func(netip.Addr, int) error) error {
	if !trusted {
		return errors.New("Confirm that you trust this home connection first.")
	}
	if !ValidPort(s.Port) {
		return errors.New("Choose a game port from 1024 to 65535. Leave Game Harbor management ports private.")
	}
	if validate(s.Network) != nil {
		return errors.New("Your network changed. Refresh and choose a home connection.")
	}
	if err := check(s.Network.Address, s.Port); err != nil {
		return ErrBusy
	}

	s.Format = 2
	if err := os.MkdirAll(dir, 0700); err != nil {
		return err
	}
	file, err := os.CreateTemp(dir, ".network-*")
	if err != nil {
		return err
	}
	defer os.Remove(file.Name())
	err = json.NewEncoder(file).Encode(s)
	if err == nil {
		err = file.Sync()
	}
	closeErr := file.Close()
	if err != nil {
		return err
	}
	if closeErr != nil {
		return closeErr
	}
	return os.Rename(file.Name(), filepath.Join(dir, "settings.json"))
}

var ErrBusy = errors.New("That game port is busy. Stop the old server or select another port.")

func Suggest(n Network) int {
	for p := 25565; p < 25575; p++ {
		if CheckPort(n.Address, p) == nil {
			return p
		}
	}
	return 0
}
