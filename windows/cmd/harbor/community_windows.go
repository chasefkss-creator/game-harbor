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
	if room, ok := a.terrariaRoom(); ok {
		rooms = append(rooms, room)
	}
	if state := a.host.Status(); state.State == "running" && !a.trialActive() {
		room := a.live
		room.Address = state.Address
		rooms = append(rooms, room)
		if q.Op == "invite" && q.Room.Session == room.Session {
			if err := a.host.Approve(a.home, a.world, q.Minecraft); err != nil {
				return nil, err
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
	v, err := a.community.Handle(q, rooms)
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
