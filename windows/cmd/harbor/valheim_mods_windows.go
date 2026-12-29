package main

import (
	"archive/zip"
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"
)

// Match the Linux catalog. No host-supplied URLs, commands or archive paths.
type vhPin struct{ author, name, version, digest string }

var vhLoader = vhPin{"denikson", "BepInExPack_Valheim", "5.4.2360", "6bca77b1016acfe0ffaebb6534c84b12ae8d12e5a96abbf59ec6e4526204fc6f"}
var vhBedtime = vhPin{"AugusDogus", "Bedtime", "1.1.0", "520ab17b6aee690ce80d0c8def4e88c89fef5e0dbdc1767a2cf5416c67d391db"}
var vhRepair = vhPin{"Azumatt", "AzuAreaRepair", "1.1.7", "b083528d5ed45d6bd564ec2ef63a3ba99b951b745ad14c53d90da8a140ebea0f"}
var vhBoxes = vhPin{"Azumatt", "AzuCraftyBoxes", "1.8.19", "5a191f9cf8a10dea8fe8dcc150cfa89a632a0d3c57cd8b3c134c34fda663084d"}

func valheimGuestHint(pack string) string {
	switch pack {
	case "repair", "builder":
		mods := "BepInExPack_Valheim " + vhLoader.version + " with AzuAreaRepair " + vhRepair.version
		if pack == "builder" {
			mods += " and AzuCraftyBoxes " + vhBoxes.version
		}
		return "Use " + mods + " on each PC."
	default:
		return "No player mods required."
	}
}

func vhNeeded(pack string, player bool) ([]vhPin, error) {
	if pack != "repair" && pack != "builder" && (pack != "bedtime" || player) {
		return nil, errors.New("Choose a supported Valheim modpack.")
	}
	pins := []vhPin{vhLoader}
	if !player {
		pins = append(pins, vhBedtime)
	}
	if pack != "bedtime" {
		pins = append(pins, vhRepair)
	}
	if pack == "builder" {
		pins = append(pins, vhBoxes)
	}
	return pins, nil
}

const vhLimit = 4 << 20

var vhCore = regexp.MustCompile("^BepInEx/core/[a-zA-Z0-9_.]+[.]dll$")

func vhReadPackage(pin vhPin, raw []byte, files map[string][]byte) error {
	sum := sha256.Sum256(raw)
	if len(raw) > vhLimit || hex.EncodeToString(sum[:]) != pin.digest {
		return errors.New("Thunderstore package verification failed.")
	}
	archive, err := zip.NewReader(bytes.NewReader(raw), int64(len(raw)))
	if err != nil || len(archive.File) > 128 {
		return errInvalid
	}
	total := 0
	for _, entry := range archive.File {
		path := ""
		switch pin.name {
		case vhLoader.name:
			rel, ok := strings.CutPrefix(entry.Name, "BepInExPack_Valheim/")
			if ok && (rel == "winhttp.dll" || rel == "doorstop_config.ini" || rel == "BepInEx/config/BepInEx.cfg" || vhCore.MatchString(rel)) {
				path = rel
			}
		case vhBedtime.name:
			if entry.Name == "plugins/Bedtime.dll" || entry.Name == "LICENSE.md" {
				path = "BepInEx/plugins/Bedtime/" + filepath.Base(entry.Name)
			}
		case vhRepair.name, vhBoxes.name:
			if entry.Name == pin.name+".dll" {
				path = "BepInEx/plugins/" + entry.Name
			}
		}
		if path == "" {
			continue
		}
		if !entry.Mode().IsRegular() || entry.UncompressedSize64 > vhLimit || files[path] != nil || !filepath.IsLocal(path) {
			return errInvalid
		}
		r, e := entry.Open()
		if e != nil {
			return e
		}
		data, e := io.ReadAll(io.LimitReader(r, vhLimit+1))
		r.Close()
		total += len(data)
		if e != nil || len(data) == 0 || total > vhLimit {
			return errInvalid
		}
		files[path] = data
	}
	required := []string{"BepInEx/plugins/" + pin.name + ".dll"}
	if pin.name == vhLoader.name {
		required = []string{"winhttp.dll", "doorstop_config.ini", "BepInEx/core/BepInEx.dll", "BepInEx/core/BepInEx.Preloader.dll", "BepInEx/config/BepInEx.cfg"}
	}
	if pin.name == vhBedtime.name {
		required = []string{"BepInEx/plugins/Bedtime/Bedtime.dll"}
	}
	for _, path := range required {
		if files[path] == nil {
			return errors.New("Missing files in the Valheim package.")
		}
	}
	return nil
}

func vhDownload(pack string, player bool) (map[string][]byte, error) {
	pins, e := vhNeeded(pack, player)
	if e != nil {
		return nil, e
	}
	session, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()
	client := http.Client{Timeout: 35 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	files := map[string][]byte{}
	for _, pin := range pins {
		url := "https://ccdn.thunderstore.io/live/repository/packages/" + pin.author + "-" + pin.name + "-" + pin.version + ".zip"
		req, e := http.NewRequestWithContext(session, "GET", url, nil)
		if e != nil {
			return nil, e
		}
		response, e := client.Do(req)
		if e != nil {
			return nil, errors.New("Could not reach Thunderstore. Check your connection and retry.")
		}
		raw, e := io.ReadAll(io.LimitReader(response.Body, vhLimit+1))
		response.Body.Close()
		if response.StatusCode != 200 || e != nil {
			return nil, errors.New("Thunderstore could not return " + pin.name + ". Try again later.")
		}
		if e = vhReadPackage(pin, raw, files); e != nil {
			return nil, e
		}
	}
	return files, nil
}

// A worker and its live child both hold the exclusive session lock. A
// directory prefix alone never proves ownership, including for older builds.
const vhStageMarker = ".game-harbor-engine"

var vhStageName = regexp.MustCompile("^[.]valheim-run-[0-9]+$")

func vhCleanStages(root string, lock *os.File) {
	if lock == nil || lock.Name() != filepath.Join(root, "session.lock") || !directPath(root) {
		return
	}
	if _, err := lock.Stat(); err != nil {
		return
	}
	// The caller acquired this exact world's exclusive worker lock. Restrict
	// deletion to pairs of fresh random markers in and beside our staging dir.
	entries, err := os.ReadDir(root)
	if err != nil {
		return
	}
	for _, entry := range entries {
		if !entry.IsDir() || !vhStageName.MatchString(entry.Name()) {
			continue
		}
		path := filepath.Join(root, entry.Name())
		inside, outside := filepath.Join(path, vhStageMarker), path+".owner"
		if !directPath(path) || !directPath(inside) || !directPath(outside) || !regularFile(inside) || !regularFile(outside) {
			continue
		}
		key, e := os.ReadFile(inside)
		match, m := os.ReadFile(outside)
		if e != nil || m != nil || len(key) != 26 || !bytes.Equal(key, match) {
			continue
		}
		vhRemoveOwnedStage(path)
	}
}

// Leave both ownership markers until all game files have gone. Antivirus
// or a child still closing a DLL can prevent deletion on the first try.
func vhRemoveOwnedStage(path string) {
	root, err := os.OpenRoot(path)
	if err != nil {
		return
	}
	entries, err := os.ReadDir(path)
	if err == nil {
		for _, item := range entries {
			if strings.EqualFold(item.Name(), vhStageMarker) {
				continue
			}
			if err = root.RemoveAll(item.Name()); err != nil {
				break
			}
		}
	}
	if err == nil {
		err = root.Remove(vhStageMarker)
	}
	root.Close()
	if err == nil && os.Remove(path) == nil {
		os.Remove(path + ".owner")
	}
}

// Only the private copy sees the mod loader. Discard it when the server exits.
func valheimStage(root, steam, pack string) (string, error) {
	files, e := vhDownload(pack, false)
	if e != nil {
		return "", e
	}
	return vhStageFiles(root, steam, files)
}

func vhStageFiles(root, steam string, files map[string][]byte) (string, error) {
	if !directPath(root) || !directPath(steam) || !regularFile(filepath.Join(steam, "valheim_server.exe")) {
		return "", errInvalid
	}
	tmp, e := os.MkdirTemp(root, ".valheim-run-")
	if e != nil {
		return "", e
	}
	success, marked := false, false
	defer func() {
		if !success {
			if marked {
				vhRemoveOwnedStage(tmp)
			} else {
				os.RemoveAll(tmp)
			}
		}
	}()
	key := []byte(rand.Text())
	if e = os.WriteFile(filepath.Join(tmp, vhStageMarker), key, 0600); e != nil {
		return "", e
	}
	owner, e := os.OpenFile(tmp+".owner", os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if e != nil {
		return "", e
	}
	defer func() {
		if !marked {
			os.Remove(tmp + ".owner")
		}
	}()
	_, e = owner.Write(key)
	closeErr := owner.Close()
	if e != nil || closeErr != nil {
		return "", errors.New("Could not mark a private Valheim engine copy.")
	}
	marked = true
	if e = copyServerFiles(context.Background(), steam, tmp, true); e != nil {
		return "", errors.New("Use a clean Valheim Dedicated Server installation and check free space.")
	}
	for name, data := range files {
		if !filepath.IsLocal(name) {
			return "", errInvalid
		}
		path := filepath.Join(tmp, name)
		if e = os.MkdirAll(filepath.Dir(path), 0700); e != nil {
			return "", e
		}
		f, e := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
		if e != nil {
			return "", e
		}
		_, e = f.Write(data)
		closeErr := f.Close()
		if e != nil || closeErr != nil {
			return "", errors.New("Could not save Valheim mods to the private server copy.")
		}
	}
	success = true
	return tmp, nil
}

func exportValheimClient(root, pack string) (string, error) {
	files, err := vhDownload(pack, true)
	if err != nil {
		return "", err
	}
	out, err := os.CreateTemp(root, "Valheim-"+pack+"-*.zip")
	if err != nil {
		return "", err
	}
	ok := false
	defer func() {
		out.Close()
		if !ok {
			os.Remove(out.Name())
		}
	}()
	archive := zip.NewWriter(out)
	for name, data := range files {
		w, e := archive.Create(name)
		if e != nil {
			return "", e
		}
		if _, e = w.Write(data); e != nil {
			return "", e
		}
	}
	if archive.Close() != nil || out.Close() != nil {
		return "", errors.New("Could not save the player ZIP. Check disk space.")
	}
	ok = true
	return out.Name(), nil
}
