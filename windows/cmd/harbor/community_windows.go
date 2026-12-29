package main

import (
	"encoding/json"
	"errors"
	"gameharbor/windows/internal/preflight"
	"gameharbor/windows/internal/social"
	"path/filepath"
	"strings"
	"syscall"
)

func (a *app) socialAction(raw string) (any, error) {
	var q social.Request
	if json.Unmarshal([]byte(raw), &q) != nil {
		return nil, errors.New("Invalid request.")
	}
	if a.community.IP == "" || q.Op == "host" {
		conf, e := preflight.Load(a.home)
		if e == nil && preflight.ValidateNetwork(conf.Network) == nil {
			a.community.IP = conf.Network.Address.String()
		} else if q.Op == "host" {
			return nil, errors.New("Choose a home network first.")
		}
	}
	var rooms []social.Room
	var approve func() error
	if room, ok := a.terrariaRoom(); ok {
		rooms = append(rooms, room)
	}
	if state := a.host.Status(); state.State == "running" && !a.trialActive() {
		room := a.live
		room.Address = state.Address
		rooms = append(rooms, room)
		if q.Op == "invite" && q.Room.Session == room.Session {
			if !a.world.Anyone {
				if q.Minecraft == "" {
					return nil, errors.New("Ask your friend to set their Minecraft Java name first.")
				}
				approve = func() error { return a.host.Approve(a.home, a.world, q.Minecraft) }
			}
		}
	}
	if s := valheimStatus(filepath.Join(a.home, "Valheim")); s.Status == "Running" && s.Session != "" {
		rooms = append(rooms, social.Room{Game: "Valheim", Session: s.Session, Address: s.Join})
	}
	dedicatedMu.Lock()
	for _, g := range []DedicatedGame{Palworld, Zomboid} {
		if s := dedicatedRuns[g]; s != nil && s.cancel != nil && strings.HasPrefix(s.Status, "Running ") {
			name := "Palworld"
			if g == Zomboid {
				name = "Project Zomboid"
			}
			rooms = append(rooms, social.Room{Game: name, Session: s.Session, Address: s.Endpoint})
		}
	}
	dedicatedMu.Unlock()
	v, err := sendCommunityRequest(q, approve, func(req social.Request) (social.Screen, error) { return a.community.Handle(req, rooms) })
	if err == nil && v.Code == "" {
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
