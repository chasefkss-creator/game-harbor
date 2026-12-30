package social

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"gameharbor/windows/internal/packhub"
)

// A GT1 session identifies the host's scanned release. A title alone is
// enough for manual setup, never for a provider lookup on acceptance.
var technicPin = regexp.MustCompile(`^GT1\.[a-zA-Z0-9_-]{16}\.([a-z0-9-]+)\.([0-9.]+)$`)

func TechnicSession(session, release string) string {
	if session == "" || (release != "tekkit-2@1.2.6" && release != "hexxit-ii@1.6.1") {
		return session
	}
	nonce := sha256.Sum256([]byte(session))
	return "GT1." + hex.EncodeToString(nonce[:8]) + "." + strings.Replace(release, "@", ".", 1)
}

func technicRelease(r Room) string {
	if r.Game != "Minecraft" || r.Version != "1.12.2" || r.Loader != "forge" || r.LoaderVersion != "14.23.5.2860" || strings.HasPrefix(r.Session, "GP1.") {
		return ""
	}
	switch strings.Replace(r.Pack, " · ", " ", 1) {
	case "Tekkit 2 1.2.6":
		return "tekkit-2@1.2.6"
	case "Hexxit II 1.6.1":
		return "hexxit-ii@1.6.1"
	}
	return ""
}

func verifiedTechnic(r Room) string {
	pin := technicPin.FindStringSubmatch(r.Session)
	if pin != nil && pin[1]+"@"+pin[2] == technicRelease(r) {
		return pin[1] + "@" + pin[2]
	}
	return ""
}

// TechnicJob invokes the owner's existing Pack Hub, including its normal
// library, free-space and idle checks. No request fields come from the peer.
type TechnicJob func(context.Context, packhub.Request, func(int, int)) (any, error)
type technicPair struct {
	run     TechnicJob
	request packhub.Request
}

func newTechnicPair(release string, run TechnicJob) *technicPair {
	project, version, _ := strings.Cut(release, "@")
	return &technicPair{run, packhub.Request{Source: "technic", Project: project, Version: version, Op: "review", Confirm: true}}
}

// A matching mod digest does not cover local Prism commands or overrides.
// Apply the same launcher settings policy used by published Modrinth invites.
func safeTechnicProfile(dir, id, release string) bool {
	if id == "" || !strings.HasPrefix(id, "Harbor-") || !packIDSuffix.MatchString(strings.TrimPrefix(id, "Harbor-")) {
		return false
	}
	folder := filepath.Join(dir, id)
	if !directStore(folder) {
		return false
	}
	root, err := os.OpenRoot(folder)
	if err != nil {
		return false
	}
	defer root.Close()
	for _, extra := range []string{"patches", "jarmods", ".minecraft"} {
		if _, err := root.Lstat(extra); !os.IsNotExist(err) {
			return false
		}
	}
	cfg := prismSmall(root, "instance.cfg")
	name := prismField(cfg, "name")
	want := []byte("[General]\nConfigVersion=1.3\nInstanceType=OneSix\nname=" + name + "\n")
	target := profileTarget{game: "1.12.2", loader: "forge", version: "14.23.5.2860"}
	return name != "" && string(prismSmall(root, "harbor.technic")) == release && samePackMetadata("instance.cfg", technicSettings(cfg), want) && target.matches(prismSmall(root, "mmc-pack.json"))
}

// VerifiedTechnicProfile applies the same client receipt and launcher checks
// for a host joining their own server and a guest accepting an invitation.
func VerifiedTechnicProfile(ctx context.Context, dir, release, token, id string) string {
	if release != "tekkit-2@1.2.6" && release != "hexxit-ii@1.6.1" {
		return ""
	}
	found := packhub.VerifiedPair(ctx, dir, token, id)
	if !safeTechnicProfile(dir, found, release) {
		return ""
	}
	return found
}

func (p *localPack) reviewTechnic(parent context.Context) {
	ctx, cancel := context.WithTimeout(parent, 15*time.Minute)
	defer cancel()
	q := p.pair.request
	result, err := p.pair.run(ctx, q, nil)
	data, _ := result.(map[string]any)
	r, ok := data["review"].(packhub.Review)
	if err == nil && (!ok || len(r.Token) != 64 || r.Game != "1.12.2" || r.Loader != "forge" || r.LoaderVersion != "14.23.5.2860" || r.Files <= 0 || len(r.Manual) != 0 || len(r.Optional) != 0) {
		err = errors.New("The published client no longer matches this invitation. Ask the host to check the pack.")
	}
	var previous string
	if err == nil {
		_, dir := prismLocation()
		previous = VerifiedTechnicProfile(ctx, dir, verifiedTechnic(p.invite.Room), r.Token, "")
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	if parent.Err() != nil {
		return
	}
	if ctx.Err() != nil {
		err = errors.New("The pack check timed out. Try again.")
	}
	if err != nil {
		p.status.State, p.status.Note = "failed", err.Error()
		return
	}
	title := strings.TrimSuffix(strings.Replace(p.invite.Room.Pack, " · ", " ", 1), " "+q.Version)
	p.pair.request.Token = r.Token
	p.pair.request.Target = title + " " + q.Version
	p.status = PackProgress{ID: p.invite.ID, State: "review", Title: title, Version: q.Version, Loader: r.Loader, LoaderVersion: r.LoaderVersion, Bytes: r.Size, Total: r.Files, Paths: r.Paths, Note: strings.Join(r.Warnings, " "), Previous: previous, Approval: rand.Text()}
}

func (p *localPack) installTechnic(parent context.Context, dir string) {
	ctx, cancel := context.WithTimeout(parent, 15*time.Minute)
	defer cancel()
	q := p.pair.request
	id := p.status.Previous
	var err error
	if id == "" {
		q.Op = "install"
		var result any
		result, err = p.pair.run(ctx, q, func(done, total int) {
			p.mu.Lock()
			p.status.Done, p.status.Total = done, total
			p.mu.Unlock()
		})
		data, _ := result.(map[string]string)
		id = data["instance"]
	}
	if err == nil && (id == "" || VerifiedTechnicProfile(ctx, dir, verifiedTechnic(p.invite.Room), q.Token, id) != id) {
		err = errors.New("The Prism profile changed or could not be verified. Check the pack again before joining.")
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	if parent.Err() != nil {
		return
	}
	if err != nil {
		p.status.State, p.status.Note = "failed", err.Error()
		return
	}
	p.status.Profile = id
	p.status.State = "ready"
	p.finished = time.Now()
}

// Prism writes UI column widths and a copy of the global wrapper after
// first play. Never accept an instance-specific launch command.
var runtimeFact = regexp.MustCompile(`^[a-zA-Z0-9 +._()-]{1,96}$`)
var columnSetting = regexp.MustCompile(`^(mods|resourcepacks|shaderpacks|texturepacks)_Page\\ColumnSizes="[a-zA-Z0-9{} ,:\\"._-]+"$`)

func technicSettings(cfg []byte) []byte {
	lines := strings.Split(strings.ReplaceAll(string(cfg), "\r\n", "\n"), "\n")
	seen := map[string]bool{}
	ui := false
	inherited := false
	wrapper := ""
	var kept []string
	for _, line := range lines {
		if line == "" {
			continue
		}
		if line == "[UI]" && !ui {
			ui = true
			continue
		}
		key, value, _ := strings.Cut(line, "=")
		if seen[key] {
			return nil
		}
		seen[key] = true
		if ui {
			if !columnSetting.MatchString(line) {
				return nil
			}
			continue
		}
		switch key {
		case "JavaArchitecture", "JavaRealArchitecture", "JavaSignature", "JavaVendor", "JavaVersion":
			if !runtimeFact.MatchString(value) {
				return nil
			}
			continue
		case "OverrideCommands":
			if line != "OverrideCommands=false" {
				return nil
			}
			inherited = true
		case "WrapperCommand", "PreLaunchCommand", "PostExitCommand":
			if !strings.Contains(line, "=") {
				return nil
			}
			if value != "" {
				if key != "WrapperCommand" {
					return nil
				}
				wrapper = value
			}
		default:
			kept = append(kept, line)
		}
	}
	if wrapper != "" {
		if !inherited || !filepath.IsAbs(wrapper) || strings.ContainsAny(wrapper, "\r\n\x00") {
			return nil
		}
		home, e := os.OpenRoot(managedPrismHome())
		if e != nil {
			return nil
		}
		defer home.Close()
		if prismField(prismSmall(home, "prismlauncher.cfg"), "WrapperCommand") != wrapper {
			return nil
		}
	}
	return []byte(strings.Join(kept, "\n") + "\n")
}
