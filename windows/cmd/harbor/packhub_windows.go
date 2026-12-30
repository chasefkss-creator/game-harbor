package main

import (
	"context"
	"errors"
	"time"

	"gameharbor/windows/internal/packhub"
)

func (a *app) packHub(q packhub.Request) (any, error) {
	return startModJobProgress(15*time.Minute, func(ctx context.Context, progress func(int, int)) (any, error) {
		return a.runPackHub(ctx, q, progress)
	})
}

func (a *app) runPackHub(ctx context.Context, q packhub.Request, progress func(int, int)) (any, error) {
	downloads, err := prismDownloads()
	if err != nil {
		return nil, errors.New("Could not locate Downloads.")
	}
	c := packhub.Client{Downloads: downloads, HTTP: modHTTP}
	if q.Source == "curseforge" || q.Source == "local" || q.Source == "ftb" {
		c.Key = a.curseKey()
	}
	h := packhub.Host{Progress: progress}
	if q.Op == "install" {
		prismMu.Lock()
		defer prismMu.Unlock()
		dir, err := prismInstances()
		if err != nil {
			return nil, prismFailure(err)
		}
		h.Instances = dir
		h.Free = prismFree
		h.Check = func() error {
			now, e := prismInstances()
			if e != nil || now != dir {
				return errPrismChanged
			}
			return prismBusy(dir)
		}
	}
	result, err := c.Do(ctx, q, h)
	if err != nil {
		return nil, prismFailure(err)
	}
	if q.Source == "technic" && q.Op == "install" {
		release := q.Project + "@" + q.Version
		if release == "tekkit-2@1.2.6" || release == "hexxit-ii@1.6.1" {
			a.pairedClients.Store(release, q.Token)
		}
	}
	return result, nil
}
