package main

import (
	"bytes"
	_ "embed"
	"encoding/base64"
	"encoding/binary"
	"errors"
	"hash/crc32"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"unicode"
)

//go:embed prism-library.js
var prismLibraryJS string

var (
	prismSections  = map[string]string{"resources": "resourcepacks", "shaders": "shaderpacks", "worlds": "saves", "screenshots": "screenshots"}
	prismIconKey   = regexp.MustCompile("^[a-zA-Z0-9][a-zA-Z0-9 _+-]{0,99}$")
	errPrismFolder = errors.New("Can’t read this folder. Check for links, permissions or more than 2,048 files.")
	errPrismPNG    = errors.New("Couldn’t preview this PNG. Refresh and choose a screenshot up to 12 MiB.")
)

func prismNumber(value string) int64 {
	if n, err := strconv.ParseUint(value, 10, 48); err == nil && len(value) <= 14 {
		return int64(n)
	}
	return 0
}

// Only still-image chunks reach the WebView. Leave out text and other metadata.
func prismPNG(folder *os.Root, name, token string) (string, error) {
	limit, side := int64(12<<20), uint32(8192)
	if token == "" {
		limit, side = 256<<10, 512
	}
	raw, found, err := readPrismToken(folder, name, limit)
	if err != nil || token != "" && found != token || !bytes.HasPrefix(raw, []byte("\x89PNG\r\n\x1a\n")) {
		return "", errPrismPNG
	}
	image := raw[:8]
	pixels := false
	raw = raw[8:]
	for i := 0; i < 4096 && len(raw) >= 12; i++ {
		end := 8 + int(binary.BigEndian.Uint32(raw))
		if end+4 > len(raw) || crc32.ChecksumIEEE(raw[4:end]) != binary.BigEndian.Uint32(raw[end:]) {
			return "", errPrismPNG
		}
		kind := string(raw[4:8])
		if i == 0 {
			if kind != "IHDR" || end != 21 {
				return "", errPrismPNG
			}
			w, h := binary.BigEndian.Uint32(raw[8:]), binary.BigEndian.Uint32(raw[12:])
			if w == 0 || h == 0 || w > side || h > side || w*h > 16<<20 {
				return "", errPrismPNG
			}
			image = append(image, raw[:end+4]...)
		} else if kind == "PLTE" || kind == "IDAT" || kind == "tRNS" || kind == "IEND" {
			image = append(image, raw[:end+4]...)
			if kind == "IDAT" && end > 8 {
				pixels = true
			}
			if kind == "IEND" && pixels && end == 8 && len(raw) == 12 {
				return base64.StdEncoding.EncodeToString(image), nil
			}
		}
		raw = raw[end+4:]
	}
	return "", errPrismPNG
}

type prismFile struct {
	ID       string `json:"id"`
	Name     string `json:"name"`
	Size     int64  `json:"size"`
	Modified int64  `json:"modified"`
	Enabled  bool   `json:"enabled"`
}

func prismFileInfo(folder *os.Root, section, name string) (prismFile, error) {
	var row prismFile
	file, limit := name, int64(maxPrismJar)
	switch section {
	case "worlds":
		world, err := openPrismChild(folder, name)
		if err != nil {
			return row, err
		}
		defer world.Close()
		folder, file = world, "level.dat"
	case "screenshots":
		limit = 1<<63 - 1
	}
	f, size, token, err := openPrismToken(folder, file, limit)
	if err != nil {
		return row, err
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		return row, err
	}
	hidden := (section == "resources" || section == "shaders") && strings.HasSuffix(strings.ToLower(name), ".disabled")
	return prismFile{token, name, size, info.ModTime().Unix(), !hidden}, nil
}

// Enumerate from a pinned parent even for previews and edits. A page ID is
// never interpreted as a filename.
func prismFiles(instance *os.Root, section string) (*os.Root, []prismFile, int, error) {
	rows := []prismFile{}
	if prismSections[section] == "" {
		return nil, nil, 0, errPrismFolder
	}
	game, _, err := openPrismGame(instance)
	if err != nil || game == nil {
		return nil, rows, 0, err
	}
	defer game.Close()
	folder, err := openPrismChild(game, prismSections[section])
	if errors.Is(err, fs.ErrNotExist) {
		return nil, rows, 0, nil
	}
	if err != nil {
		return nil, nil, 0, errPrismFolder
	}
	dir, err := folder.Open(".")
	if err != nil {
		folder.Close()
		return nil, nil, 0, errPrismFolder
	}
	defer dir.Close()
	entries, err := dir.ReadDir(maxPrismFiles + 1)
	if err != nil && !errors.Is(err, io.EOF) || len(entries) > maxPrismFiles {
		folder.Close()
		return nil, nil, 0, errPrismFolder
	}
	skipped := 0
	for _, entry := range entries {
		name := entry.Name()
		lower := strings.ToLower(name)
		if strings.HasPrefix(name, ".") || strings.ContainsFunc(name, func(r rune) bool { return !unicode.IsPrint(r) }) {
			continue
		}
		switch section {
		case "worlds":
			if entry.Type().IsRegular() {
				continue
			}
		case "screenshots":
			if !strings.HasSuffix(lower, ".png") {
				continue
			}
		default:
			if !strings.HasSuffix(lower, ".zip") && !strings.HasSuffix(lower, ".zip.disabled") {
				continue
			}
		}
		if row, err := prismFileInfo(folder, section, name); err == nil {
			rows = append(rows, row)
		} else if !errors.Is(err, fs.ErrNotExist) {
			skipped++
		}
	}
	return folder, rows, skipped, nil
}

func browsePrism(op string, q prismRequest) (any, error) {
	_, root, instance, err := openPrismInstance(q.Instance)
	if err != nil {
		return nil, err
	}
	defer root.Close()
	defer instance.Close()
	raw, _, err := readPrismToken(instance, "instance.cfg", 1<<20)
	if err != nil {
		return nil, err
	}
	values, _, err := prismConfig(raw, nil)
	if err != nil {
		return nil, err
	}
	if op == "icon" {
		key, icon := values["iconKey"], ""
		if safePrismFile(key, prismIconKey) {
			if icons, err := openPrismDir(filepath.Join(os.Getenv("APPDATA"), "PrismLauncher", "icons")); err == nil {
				defer icons.Close()
				icon, _ = prismPNG(icons, key+".png", "")
			}
		}
		return map[string]string{"png": icon}, nil
	}
	if op == "picture" {
		q.Section = "screenshots"
	}
	folder, rows, skipped, err := prismFiles(instance, q.Section)
	if err != nil {
		return nil, err
	}
	if folder != nil {
		defer folder.Close()
	}
	if op == "files" {
		return map[string]any{"files": rows, "skipped": skipped}, nil
	}
	for _, row := range rows {
		if row.ID == q.File {
			image, err := prismPNG(folder, row.Name, row.ID)
			return map[string]string{"png": image}, err
		}
	}
	return nil, errPrismPNG
}

func togglePrismPack(home, dir string, instance *os.Root, q prismRequest) (string, error) {
	if q.Section != "resources" && q.Section != "shaders" {
		return "", errors.New("Choose a resource pack or shader.")
	}
	folder, rows, _, err := prismFiles(instance, q.Section)
	if err != nil {
		return "", err
	}
	if folder != nil {
		defer folder.Close()
	}
	for _, row := range rows {
		if row.ID == q.File && row.Enabled != *q.Enabled {
			target := row.Name + ".disabled"
			if *q.Enabled {
				target = row.Name[:len(row.Name)-len(".disabled")]
			}
			return commitPrism(home, dir, q.Instance, folder, row.Name, row.ID, target, nil)
		}
	}
	return "", errors.New("This pack changed. Refresh and try again.")
}
