package main

import (
	"crypto/rand"
	"errors"
	"strings"
	"time"
	"unicode"
)

// Only a user who has both a current saved session and the new, single-use
// invitation may attach another plan. Matching display names confer no access.
func (a *app) memberships(profile *nightProfile, visit func(*nightPlan, *nightGuest)) {
	if profile == nil || profile.ID == "" {
		return
	}
	for i := range a.night.Plans {
		p := &a.night.Plans[i]
		for j := range p.Guests {
			member := &p.Guests[j]
			if member.Profile != nil && member.Profile.ID == profile.ID {
				visit(p, member)
			}
		}
	}
}
func (a *app) acceptPlan(p *nightPlan, g *nightGuest, q nightInput) (any, error) {
	// When switching from an unsaved guest, invalidate the previous session
	// in the same save that consumes the new link, independent of the selected plan.
	if q.Previous != "" {
		old := a.guestSession(q.Previous)
		if q.Ticket != "" || old == nil || old.Profile != nil {
			return nil, errAccountSwitch
		}
		old.Session = ""
	}
	if q.Ticket != "" {
		current := a.guestSession(q.Ticket)
		if current == nil || current.Profile == nil || !strings.EqualFold(current.Name, g.Name) {
			return nil, errors.New("This invitation is for a different player. Sign out and open the link again.")
		}
		g.Profile = current.Profile
		a.endLinks(g.Profile)
	}
	g.Invite = ""
	g.Until = time.Now().Add(accessLife).Unix()
	key, e := a.rotateGuest(g)
	return map[string]string{"token": key, "plan": p.ID}, e
}
func (a *app) worldChoices(g *nightGuest) []map[string]any {
	items := []map[string]any{}
	a.memberships(g.Profile, func(p *nightPlan, m *nightGuest) {
		if m.Session == g.Session && m.Until > time.Now().Unix() && m.Invite == "" {
			items = append(items, map[string]any{"id": p.ID, "title": p.Title, "label": m.Label, "favorite": m.Favorite, "when": p.When})
		}
	})
	return items
}
func (a *app) renamePlan(g *nightGuest, q nightInput) (any, error) {
	label := strings.TrimSpace(q.Text)
	if g.Profile == nil || len([]rune(label)) > 48 || strings.IndexFunc(label, func(r rune) bool { return !unicode.IsPrint(r) }) >= 0 {
		return nil, errors.New("Save a profile and use up to 48 printable characters.")
	}
	g.Label, g.Favorite = label, q.Accept
	return accountOK(), a.saveAccounts()
}
func (a *app) reserveAgain(profile *nightProfile) *nightProfile {
	if profile == nil {
		return nil
	}
	// A replacement invitation must never unlock any of the old holder's other worlds.
	count := 0
	a.memberships(profile, func(_ *nightPlan, _ *nightGuest) { count++ })
	if count > 1 {
		return &nightProfile{ID: rand.Text()}
	}
	return profile.invitedBack()
}
