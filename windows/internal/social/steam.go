package social

import (
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
)

var steamGames = map[string]string{"Project Zomboid": "108600", "Valheim": "892970", "Terraria": "105600", "Palworld": "1623730"}
var itemNumber = regexp.MustCompile("^[1-9][0-9]{0,18}$")

func validInviteDetails(r Room) bool {
	if r.World != "" && !valid(r.World, 80) || r.Requirements != "" && !valid(r.Requirements, 384) {
		return false
	}
	if r.Workshop == "" {
		return true
	}
	if r.Game != "Project Zomboid" || len(r.Workshop) > 1999 {
		return false
	}
	seen := map[string]bool{}
	for _, id := range strings.Split(r.Workshop, ",") {
		if !itemNumber.MatchString(id) || seen[id] || len(seen) >= 100 {
			return false
		}
		seen[id] = true
	}
	return true
}
func (s *Screen) bridgeProblem(n int, reason string) {
	if s.JoinProblems == nil {
		s.JoinProblems = map[string]string{}
	}
	s.JoinProblems[s.Invites[n].ID] = reason
	s.Invites[n].Room.Address = ""
}
func steamOp(op string) bool { return op == "checkSteam" || op == "openSteamGame" }

// Never send local Steam information to a host. An invite can identify a
// supported game but supplies no paths, URL, command, or launch parameters.
func steamGuest(q Request, s *Screen) error {
	for _, i := range s.Invites {
		if i.ID == "" || i.ID != q.ID || i.To != s.Me.Name || i.From == s.Me.Name {
			continue
		}
		id := steamGames[i.Room.Game]
		if id == "" || !validInviteDetails(i.Room) {
			return denied
		}
		roots, launcher := localSteam()
		found, msg := steamCheck(i.Room, steamLibraries(roots))
		s.SteamStatus = msg
		if q.Op == "checkSteam" {
			return nil
		}
		if !i.Accepted || i.Room.Address == "" || i.Room.Relay && i.Recipient == "" {
			return denied
		}
		if !found || launcher == "" {
			return errors.New("Open Steam, install this game and start it from your library.")
		}
		cmd := exec.Command(launcher, "-applaunch", id)
		if cmd.Start() != nil {
			return errors.New("Could not open Steam. Start the game from your library.")
		}
		go cmd.Wait()
		s.SteamStatus = "Opening " + i.Room.Game + " in Steam. Use the join details below."
		return nil
	}
	return denied
}
func steamText(file string) string {
	f, e := os.Open(file)
	if e != nil {
		return ""
	}
	defer f.Close()
	b, e := io.ReadAll(io.LimitReader(f, 1<<20))
	if e != nil {
		return ""
	}
	return string(b)
}

var libraryPath = regexp.MustCompile(`(?im)^\s*"path"\s*"([^"\r\n]+)"`)

func steamLibraries(roots []string) []string {
	seen := map[string]bool{}
	var out []string
	add := func(root string) {
		root = filepath.Clean(root)
		if !filepath.IsAbs(root) || strings.HasPrefix(root, `\\`) || seen[root] || len(out) >= 40 {
			return
		}
		seen[root] = true
		out = append(out, filepath.Join(root, "steamapps"))
	}
	for _, root := range roots {
		add(root)
		for _, m := range libraryPath.FindAllStringSubmatch(steamText(filepath.Join(root, "steamapps", "libraryfolders.vdf")), 40) {
			add(strings.ReplaceAll(m[1], `\\`, `\`))
		}
	}
	return out
}

var installDir = regexp.MustCompile(`(?im)^\s*"installdir"\s*"([^"/\\:\r\n]+)"`)
var betaName = regexp.MustCompile(`(?im)^\s*"betakey"\s*"([A-Za-z0-9_.-]{1,40})"`)

func steamCheck(room Room, libs []string) (bool, string) {
	id := steamGames[room.Game]
	if id == "" || !validInviteDetails(room) {
		return false, "Ask for a new invitation."
	}
	branch := ""
	found := false
	for _, lib := range libs {
		data := steamText(filepath.Join(lib, "appmanifest_"+id+".acf"))
		dir := installDir.FindStringSubmatch(data)
		if dir == nil || !filepath.IsLocal(dir[1]) || dir[1] == "." {
			continue
		}
		st, e := os.Stat(filepath.Join(lib, "common", dir[1]))
		if e != nil || !st.IsDir() {
			continue
		}
		found = true
		if m := betaName.FindStringSubmatch(data); m != nil {
			branch = " · Steam branch " + m[1]
		}
		break
	}
	if !found {
		return false, "Could not find " + room.Game + " in your Steam libraries. Check that it is installed on this PC."
	}
	msg := room.Game + " found" + branch + ". Confirm the game version with your host."
	if room.Workshop != "" {
		ids := strings.Split(room.Workshop, ",")
		present := 0
		for _, item := range ids {
			for _, lib := range libs {
				dir := filepath.Join(lib, "workshop", "content", id, item)
				st, e := os.Lstat(dir)
				if e == nil && st.IsDir() {
					present++
					break
				}
			}
		}
		msg += fmt.Sprintf(" Found %d of %d Workshop folders. Check updates and dependencies in Steam.", present, len(ids))
	}
	return true, msg
}
