package social

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"sync"
	"time"
)

const (
	statDays      = 90
	statDisplaced = "displaced" // a waiting host gave its place to a joining guest
	statDuplicate = "duplicate" // that side of the invite is already connected
)

// publicDay holds totals only: never names, addresses, invites or games.
type publicDay struct {
	PeakActive, PeakWaiting int
	Completed               int64            // pairs that connected both sides
	Refused                 map[string]int64 `json:",omitempty"`
	Bytes                   int64            // game data delivered
}

// publicStats counts in memory. Only run and save touch the disk, without
// holding the lock, so a slow or full disk never delays a game.
type publicStats struct {
	mu    sync.Mutex
	file  string
	days  map[string]*publicDay
	dirty bool
}

// openStats never fails. These numbers are not worth refusing to start for.
func openStats(root string, now time.Time) *publicStats {
	s := &publicStats{file: filepath.Join(root, "public-stats.json")}
	if b, e := os.ReadFile(s.file); e == nil && json.Unmarshal(b, &s.days) != nil {
		s.days = nil
	}
	for name, d := range s.days {
		if _, e := time.Parse(time.DateOnly, name); e != nil || d == nil || d.PeakActive < 0 || d.PeakWaiting < 0 || d.Completed < 0 || d.Bytes < 0 {
			s.days = nil
			break
		}
	}
	if s.days == nil {
		s.days = map[string]*publicDay{}
	}
	s.trim(now)
	return s
}

func (s *publicStats) trim(now time.Time) {
	oldest := now.UTC().AddDate(0, 0, 1-statDays).Format(time.DateOnly)
	for name := range s.days {
		if name < oldest {
			delete(s.days, name)
		}
	}
}

func (s *publicStats) today(now time.Time) *publicDay {
	name := now.UTC().Format(time.DateOnly)
	d := s.days[name]
	if d == nil {
		d = &publicDay{}
		s.days[name] = d
		s.trim(now)
	}
	return d
}

// note and the methods below do nothing for private communities.
func (s *publicStats) note(now time.Time, change func(*publicDay)) {
	if s == nil {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	change(s.today(now))
	s.dirty = true
}

func (s *publicStats) refuse(reason string) {
	s.note(time.Now(), func(d *publicDay) {
		if d.Refused == nil {
			d.Refused = map[string]int64{}
		}
		d.Refused[reason]++
	})
}

func (s *publicStats) peak(now time.Time, active, waiting int) {
	if s == nil || active == 0 && waiting == 0 {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	d := s.today(now)
	if active > d.PeakActive || waiting > d.PeakWaiting {
		d.PeakActive = max(d.PeakActive, active)
		d.PeakWaiting = max(d.PeakWaiting, waiting)
		s.dirty = true
	}
}

func (s *publicStats) save() {
	if s == nil {
		return
	}
	s.mu.Lock()
	if !s.dirty {
		s.mu.Unlock()
		return
	}
	b, e := json.Marshal(s.days)
	s.dirty = false
	s.mu.Unlock()
	if e == nil {
		e = save(s.file, json.RawMessage(b))
	}
	if e != nil {
		// Try again in a minute.
		s.mu.Lock()
		s.dirty = true
		s.mu.Unlock()
	}
}

func (s *publicStats) run(ctx context.Context, r *Relay) {
	tick := time.NewTicker(time.Minute)
	defer tick.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case now := <-tick.C:
			r.sample(now)
			s.save()
		}
	}
}
