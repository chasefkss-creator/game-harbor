package minecraft

import (
	"regexp"
	"slices"
	"strconv"
	"strings"
)

// The whole line must match. Chat, /say and /me put something before the name,
// so a player cannot type their way onto this list.
var presenceLine = regexp.MustCompile(`^\[[^\]]+\] \[Server thread/INFO\](?: \[[^\]]+\])?: (?:System chat: )?([A-Za-z0-9_]{1,16})(?: \(formerly known as [A-Za-z0-9_]{1,16}\))? (joined|left) the game\r?$`)

// Follow the account even when team decoration changes the displayed name.
var accountLine = regexp.MustCompile(`^\[[^\]]+\] \[Server thread/INFO\](?: \[[^\]]+\])?: ([A-Za-z0-9_]{1,16})(?:\[[^\]]+\] (logged in with entity id) -?\d+ at .+| lost connection:.*)\r?$`)

// present records one join or leave. Call it with Host.mu held.
func (s *session) present(name string, joined bool) {
	if !joined {
		delete(s.online, strings.ToLower(name))
		return
	}
	s.counted(false)
	if s.online == nil {
		s.online = map[string]string{}
	}
	s.online[strings.ToLower(name)] = name
}

var plainName = regexp.MustCompile(`^[A-Za-z0-9_]{1,16}$`)

// A valid list supersedes individual events. Never infer an empty server from
// an incomplete or mod-formatted list, including for idle shutdown.
func (s *session) listed(count, raw string) {
	names := map[string]string{}
	if strings.TrimSpace(raw) != "" {
		for _, part := range strings.Split(raw, ",") {
			name := strings.TrimSpace(part)
			key := strings.ToLower(name)
			if !plainName.MatchString(name) || names[key] != "" {
				names = nil
				break
			}
			names[key] = name
		}
	}
	s.uncertain = names == nil || strconv.Itoa(len(names)) != count
	if s.uncertain {
		names = nil
	}
	s.online = names
	s.counted(!s.uncertain && len(names) == 0)
}

// OnlinePlayers lists the players the running server reported as joined. It is
// false when no server is ready to say. The names stay in memory on this PC.
func (h *Host) OnlinePlayers() ([]string, bool) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.current == nil || h.current.stopping || h.current.uncertain || h.status.State != "running" {
		return nil, false
	}
	names := make([]string, 0, len(h.current.online))
	for _, name := range h.current.online {
		names = append(names, name)
	}
	slices.Sort(names)
	return names, true
}
