package main

import (
	"archive/zip"
	"context"
	"crypto/sha512"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"gameharbor/windows/internal/minecraft"

	"io"
	"os"
	"regexp"
	"strings"
)

// Only recognize files from saveManualPack. Never accept a path from the page.
var savedPackFolder = regexp.MustCompile(`^Game-Harbor-([a-zA-Z0-9]{8})-[0-9]{1,10}$`)
var savedPackName = regexp.MustCompile(`^([a-zA-Z0-9]{8})-([a-zA-Z0-9]{8})\.mrpack$`)

type savedPack struct{ ID, Project, Version, Name, Game, Loader, Reason string }

func validSavedPack(folder, project, version string) bool {
	match := savedPackFolder.FindStringSubmatch(folder)
	return match != nil && match[1] == project && modrinthID.MatchString(version)
}

// Limit central directory work on unverified files. Only a display hint is read.
// No manifest field from this scan is used when actually importing a server.
type previewReader struct {
	f         *os.File
	remaining int
}

func (r *previewReader) ReadAt(b []byte, off int64) (int, error) {
	if len(b) > r.remaining {
		return 0, io.ErrUnexpectedEOF
	}
	r.remaining -= len(b)
	return r.f.ReadAt(b, off)
}
func (item *savedPack) inspect(f *os.File, size int64) {
	item.Reason = "Could not read this pack. Download it again from Find a modpack."
	archive, err := zip.NewReader(&previewReader{f, 4 << 20}, size)
	if err != nil {
		return
	}
	for _, part := range archive.File {
		if part.Name != "modrinth.index.json" || !part.Mode().IsRegular() || part.UncompressedSize64 > 2<<20 {
			continue
		}
		stream, err := part.Open()
		if err != nil {
			return
		}
		defer stream.Close()
		var m struct {
			Name         string
			Dependencies map[string]string
		}
		if json.NewDecoder(io.LimitReader(stream, 2<<20)).Decode(&m) != nil {
			return
		}
		if name := modText(m.Name, 60); name != "" {
			item.Name = name
		}
		item.Game = modText(m.Dependencies["minecraft"], 24)
		item.Reason = "This release is for manual setup. Choose another release to check for hosting."
		for _, key := range []string{"forge", "neoforge", "fabric-loader", "quilt-loader"} {
			if version := modText(m.Dependencies[key], 24); version != "" {
				family := strings.TrimSuffix(key, "-loader")
				item.Loader = family + " " + version
				if supportedServerPack(item.Game, family, item.Project, item.Version) &&
					(family != "quilt" || version == "0.27.1" && len(m.Dependencies) == 2) {
					item.Reason = ""
				} else {
					item.Reason = fmt.Sprintf("Game Harbor cannot host %s on Minecraft %s with %s. This download is for a launcher only.", item.Name, item.Game, item.Loader)
				}
				break
			}
		}
		if limit := minecraft.PackLimit(item.Project, item.Version); size > limit {
			item.Reason = strings.TrimSpace(item.Reason + fmt.Sprintf(" This file is %.1f MiB. The hosting limit is %d MiB.", float64(size)/(1<<20), limit>>20))
		}
		return
	}
}

func savedModpacks(ctx context.Context) (any, error) {
	dir, err := modDownloads()
	if err != nil {
		return nil, errors.New("Downloads is unavailable.")
	}
	root, err := openPrismDir(dir)
	if err != nil {
		return nil, errors.New("Could not read the Downloads folder on this PC.")
	}
	defer root.Close()
	entries, err := root.Open(".")
	if err != nil {
		return nil, err
	}
	defer entries.Close()
	list := []savedPack{}
	for {
		folders, err := entries.ReadDir(128)
		if err == io.EOF {
			break
		}
		if err != nil {
			return nil, err
		}
		for _, d := range folders {
			if ctx.Err() != nil {
				return nil, ctx.Err()
			}
			match := savedPackFolder.FindStringSubmatch(d.Name())
			if match == nil || !d.IsDir() {
				continue
			}
			folder, err := openPrismChild(root, d.Name())
			if err != nil {
				continue
			}
			handle, err := folder.Open(".")
			if err != nil {
				folder.Close()
				continue
			}
			files, _ := handle.ReadDir(64)
			handle.Close()
			for _, entry := range files {
				parts := savedPackName.FindStringSubmatch(entry.Name())
				if parts == nil || parts[1] != match[1] {
					continue
				}
				f, size, err := openPrism(folder, entry.Name(), maxManualModpack)
				if err != nil {
					continue
				}
				item := savedPack{ID: d.Name(), Project: parts[1], Version: parts[2], Name: entry.Name()}
				item.inspect(f, size)
				if title := minecraft.ReleaseTitle(item.Project, item.Version); title != "" {
					item.Name = title
				}
				f.Close()
				list = append(list, item)
				break
			}
			folder.Close()
			if len(list) >= 100 {
				return map[string]any{"files": list}, nil
			}
		}
	}
	return map[string]any{"files": list}, nil
}

func recoverPack(ctx context.Context, id, project, version string) (any, error) {
	if !validSavedPack(id, project, version) {
		return nil, errors.New("Invalid download selection.")
	}
	dir, err := modDownloads()
	if err != nil {
		return nil, errors.New("Downloads is unavailable.")
	}
	root, err := openPrismDir(dir)
	if err != nil {
		return nil, errors.New("Select a download on this PC.")
	}
	defer root.Close()
	folder, err := openPrismChild(root, id)
	if err != nil {
		return nil, errors.New("Select a saved Game Harbor download.")
	}
	defer folder.Close()
	f, size, err := openPrism(folder, project+"-"+version+".mrpack", minecraft.PackLimit(project, version))
	if err != nil {
		return nil, errors.New("Could not open this file. Check its size and location in Downloads.")
	}
	defer f.Close()
	file, err := resolveModpack(ctx, project, version, "", false)
	if err != nil {
		return nil, err
	}
	// Validate and import the same private snapshot even if Downloads changes.
	tmp, err := os.CreateTemp("", "harbor-*.part")
	if err != nil {
		return nil, errors.New("Could not check the pack. Check your free disk space.")
	}
	defer os.Remove(tmp.Name())
	sum := sha512.New()
	n, copyErr := io.Copy(io.MultiWriter(tmp, sum), io.LimitReader(f, file.Size+1))
	closeErr := tmp.Close()
	if copyErr != nil || closeErr != nil || size != file.Size || n != file.Size || hex.EncodeToString(sum.Sum(nil)) != file.SHA512 {
		return nil, fmt.Errorf("The saved file did not match %s on Modrinth. Download it again using Use this pack.", project)
	}
	return importModpack(tmp.Name(), file, project, version, "")
}
