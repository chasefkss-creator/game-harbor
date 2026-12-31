package main

import (
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"gameharbor/windows/internal/preflight"
	"gameharbor/windows/internal/social"
	"path/filepath"
	"regexp"
	"strings"
	"syscall"
)

var communityCallID = regexp.MustCompile(`^[0-9]{1,9}$`)

// communityCall answers later. A community that cannot be reached would
// otherwise hold the window until the connection times out.
func (a *app) communityCall(r request, eval func(string)) error {
	if !communityCallID.MatchString(r.ID) {
		return errors.New("Invalid request.")
	}
	go func() {
		var v any
		var err error
		if r.Action == "profileCheck" {
			v, err = social.InspectLocalProfile([]byte(r.Players))
		} else {
			v, err = a.socialAction(r.Players)
			if screen, ok := v.(social.Screen); ok && err == nil {
				v, err = screen.FinishProfileCheck()
			}
		}
		ok := err == nil
		if err != nil {
			v = err.Error()
		}
		reply, err := json.Marshal(v)
		if err != nil {
			ok, reply = false, []byte(`"Unable to read the community reply."`)
		}
		eval(fmt.Sprintf("communityReply(%s,%t,%s)", r.ID, ok, reply))
	}()
	return nil
}

func (a *app) socialAction(raw string) (any, error) {
	var q social.Request
	if json.Unmarshal([]byte(raw), &q) != nil {
		return nil, errors.New("Invalid request.")
	}
	if social.GuestPackOp(q.Op) {
		return a.community.DesktopGuest(q)
	}
	if q.Op == "testConnection" || q.Op == "gameStatus" {
		// It changes no account state, so chat and invitations need not wait for it.
		return a.community.Handle(q, nil)
	}
	rooms, approve, err := a.communityRooms(q)
	if err != nil {
		return nil, err
	}
	a.communityMu.Lock()
	defer a.communityMu.Unlock()
	if a.community.IP == "" || q.Op == "host" {
		conf, e := preflight.Load(a.home)
		if e == nil && preflight.ValidateNetwork(conf.Network) == nil {
			a.community.IP = conf.Network.Address.String()
		} else if q.Op == "host" {
			return nil, errors.New("Choose a home network first.")
		}
	}
	v, err := sendCommunityRequest(q, approve, func(req social.Request) (social.Screen, error) { return a.community.Handle(req, rooms) })
	if err == nil && v.Code == "" && q.Op != "startDirect" && q.Op != "confirmDirect" && q.Op != "cancelDirect" && q.Op != "clearPlayer" && q.Op != "statusDirect" && q.Op != "versionsDirect" {
		if v.Alerts > a.alerts && a.window != nil {
			user := syscall.NewLazyDLL("user32.dll")
			foreground, _, _ := user.NewProc("GetForegroundWindow").Call()
			if foreground != a.window.Handle {
				user.NewProc("FlashWindow").Call(a.window.Handle, 1)
			}
		}
		a.alerts = v.Alerts
	}
	return v, err
}

// communityRooms reads local state only. It must never wait for the network.
func (a *app) communityRooms(q social.Request) ([]social.Room, func() error, error) {
	a.gate.Lock()
	defer a.gate.Unlock()
	a.finished()
	var rooms []social.Room
	var approve func() error
	if room, ok := a.terrariaRoom(); ok {
		rooms = append(rooms, room)
	}
	if state := a.host.Status(); state.State == "running" && !a.trialActive() {
		room := a.inviteRoom()
		room.Address = state.Address
		if dir := a.customMods(room); dir != "" {
			room.SetCustomMods(dir)
		}
		rooms = append(rooms, room)
		if q.Op == "invite" && q.Room.Session == room.Session {
			if !a.world.Anyone {
				if q.Minecraft == "" {
					return nil, nil, errors.New("Ask your friend to set their Minecraft Java name first.")
				}
				world := a.world
				approve = func() error { return a.host.Approve(a.home, world, q.Minecraft) }
			}
		}
	}
	if s := valheimStatus(filepath.Join(a.home, "Valheim")); s.Status == "Running" && s.Session != "" && strings.TrimSpace(s.Join) != "" {
		pack := map[string]string{"": "Vanilla", "bedtime": "Bedtime", "repair": "Repair", "builder": "Builder"}[s.ModPack]
		rooms = append(rooms, social.Room{Game: "Valheim", World: s.Name, Pack: pack, Requirements: valheimGuestHint(s.ModPack), Session: s.Session, Address: s.Join})
	}
	dedicatedMu.Lock()
	for _, g := range []DedicatedGame{Palworld, Zomboid} {
		if s := dedicatedRuns[g]; s != nil && s.cancel != nil && s.Session != "" && strings.TrimSpace(s.Endpoint) != "" && strings.HasPrefix(s.Status, "Running ") {
			name := "Palworld"
			if g == Zomboid {
				name = "Project Zomboid"
			}
			r := social.Room{Game: name, World: s.Name, Session: s.Session, Address: s.Endpoint, Pack: "Vanilla"}
			if g == Zomboid {
				r.Version = "Build 42"
				seen := map[string]bool{}
				var ids []string
				for _, mod := range s.Mods {
					if workshopID.MatchString(mod.Workshop) && !seen[mod.Workshop] {
						ids = append(ids, mod.Workshop)
						seen[mod.Workshop] = true
					}
				}
				if len(ids) > 0 {
					r.Pack = "Steam Workshop"
					r.Workshop = strings.Join(ids, ",")
				}
			}
			rooms = append(rooms, r)
		}
	}
	dedicatedMu.Unlock()
	return rooms, approve, nil
}

// The community validates friendship, the current Java name and duplicate
// invitations before a private world's allowlist changes.
func sendCommunityRequest(q social.Request, approve func() error, send func(social.Request) (social.Screen, error)) (social.Screen, error) {
	screen, err := send(q)
	if err != nil || approve == nil {
		return screen, err
	}
	for _, i := range screen.Invites {
		if i.Source == "" || i.ID == "" || i.From != screen.Me.Name || !strings.EqualFold(i.To, strings.TrimSpace(q.Target)) || i.Room.Game != "Minecraft" || i.Room.Session != q.Room.Session {
			continue
		}
		if err = approve(); err != nil {
			if _, closeErr := send(social.Request{Op: "close", ID: i.ID}); closeErr != nil {
				return screen, errors.New("Minecraft could not approve this player. Close the invitation in Friends & chat.")
			}
		}
		return screen, err
	}
	return screen, errors.New("The community did not confirm your invitation. Check Friends & chat.")
}

// customMods returns the running world's own mods folder when guests need a
// custom pack. SetCustomMods still checks the exact loader. Call with gate held and a room from inviteRoom, which
// drops the release pin when the mods on disk no longer match. It reads no files.
func (a *app) customMods(room social.Room) string {
	p := a.world.Pack
	if a.world.ID == "" || p.Family() == "vanilla" || p.Loader == "" || len(p.Mods) == 0 ||
		room.Game != "Minecraft" || room.Loader != p.Family() || room.Version != p.Game || room.LoaderVersion != p.Loader ||
		room.Session == "" || strings.HasPrefix(room.Session, "GP1.") || strings.HasPrefix(room.Session, "GT1.") {
		return ""
	}
	dir, err := filepath.Abs(filepath.Join(a.world.Directory(a.home), "mods"))
	if err != nil {
		return ""
	}
	return dir
}

// Call with gate held. Keep the controls' session separate from the invitation.
// A changed server no longer advertises a previously checked client release.
func (a *app) inviteRoom() social.Room {
	room := a.live
	if a.world.Pack.BundledServer() {
		if release := a.world.VerifiedTechnicRelease(a.home); release != "" {
			room.Session = social.TechnicSession(room.Session, release)
		} else {
			room.Pack = "Modified or unverified pack - check mods with host"
		}
	} else if strings.HasPrefix(room.Session, "GP1.") && !a.world.VerifiedPackMods(a.home) {
		room.Session = fmt.Sprintf("%x", sha256.Sum256([]byte(room.Session)))[:24]
		room.Pack = "Modified or unverified pack - check mods with host"
	}
	return room
}
