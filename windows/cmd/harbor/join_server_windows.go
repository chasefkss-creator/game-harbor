package main

import (
	"context"
	"errors"
	"net/netip"
	"strings"
	"time"

	"gameharbor/windows/internal/minecraft"
	"gameharbor/windows/internal/packhub"
	"gameharbor/windows/internal/social"
)

type localServerTarget struct {
	session, world, release, address string
}

var errJoinChanged = errors.New("The running server changed or its mods could not be verified. Check your server and try again.")

// Called under gate. The dashboard supplies only the session it displayed.
// Never take an address, profile ID or release from a join request.
func (a *app) localJoinTarget(s minecraft.Status) (localServerTarget, bool) {
	if s.State != "running" || s.Version != "1.12.2" || a.live.Session == "" || a.world.ID == "" || a.trialActive() || !a.world.Pack.BundledServer() {
		return localServerTarget{}, false
	}
	endpoint, e := netip.ParseAddrPort(s.Address)
	if e != nil || !endpoint.Addr().Is4() || !endpoint.Addr().IsPrivate() || endpoint.Port() == 0 {
		return localServerTarget{}, false
	}
	release := a.world.VerifiedTechnicRelease(a.home)
	if release == "" {
		return localServerTarget{}, false
	}
	return localServerTarget{a.live.Session, a.world.ID, release, endpoint.String()}, true
}

func (a *app) joinMyServer(session string, s minecraft.Status) (any, error) {
	target, ok := a.localJoinTarget(s)
	if !ok || target.session != session {
		return nil, errJoinChanged
	}
	if a.joiningServer {
		return nil, errors.New("Minecraft is already being prepared.")
	}
	a.joiningServer = true
	job, err := startModJob(15*time.Minute, func(ctx context.Context) (any, error) {
		defer func() { a.gate.Lock(); a.joiningServer = false; a.gate.Unlock() }()
		token, _ := a.pairedClients.Load(target.release)
		digest, _ := token.(string)
		if digest == "" {
			// A saved server can outlive the dashboard process. Obtain a fresh
			// publisher review, never trust the token inside the instance itself.
			project, version, _ := strings.Cut(target.release, "@")
			reply, err := a.runPackHub(ctx, packhub.Request{Source: "technic", Project: project, Version: version, Op: "review", Confirm: true}, nil)
			if err != nil {
				return nil, err
			}
			data, _ := reply.(map[string]any)
			r, ok := data["review"].(packhub.Review)
			if !ok || len(r.Token) != 64 || r.Game != "1.12.2" || r.Loader != "forge" || r.LoaderVersion != "14.23.5.2860" || len(r.Optional) != 0 || len(r.Manual) != 0 {
				return nil, errJoinChanged
			}
			digest = r.Token
			a.pairedClients.Store(target.release, digest)
		}
		if !prismMu.TryLock() {
			return nil, errors.New("Finish the current Minecraft profile operation, then try joining again.")
		}
		defer prismMu.Unlock()
		dir, err := prismInstances()
		if err != nil {
			return nil, prismFailure(err)
		}
		id := social.VerifiedTechnicProfile(ctx, dir, target.release, digest, "")
		if id == "" {
			return nil, errors.New("No unchanged player profile was found. In Game Harbor, select Prism instances and install a fresh copy of this Technic release.")
		}
		if err := prismProcessBusy(dir, true); err != nil {
			return nil, err
		}
		a.gate.Lock()
		defer a.gate.Unlock()
		current, _ := a.localJoinTarget(a.host.Status())
		if err := launchLocalProfile(ctx, target, current, dir, id); err != nil {
			return nil, err
		}
		return map[string]bool{"requested": true}, nil
	})
	if err != nil {
		a.joiningServer = false
	}
	return job, err
}

func launchLocalProfile(ctx context.Context, expected, current localServerTarget, dir, id string) error {
	if expected.session == "" || current != expected || ctx.Err() != nil {
		return errJoinChanged
	}
	if now, e := prismInstances(); e != nil || now != dir {
		return errPrismChanged
	}
	wait, err := prismStart("--launch", id, "--server", current.address)
	if err != nil {
		return err
	}
	if wait != nil {
		go wait()
	}
	return nil
}
