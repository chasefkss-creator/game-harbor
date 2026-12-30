package social

import "strings"

// What the host's own Minecraft server says about an invited friend. The page
// owns the wording. An invite without an entry is one nobody can vouch for.
const (
	joinedYes     = "joined"
	joinedNo      = "absent"
	joinedUnnamed = "unnamed" // the friend's profile has no Java name to look for
)

// syncJoined compares this PC's accepted invites with the players its running
// server reported. A relay connection is never enough. The answer goes to the
// local page only, without the names of anyone else who is playing.
func (c *Client) syncJoined(s *Screen) {
	if c.Companion || c.MinecraftPlayers == nil {
		return
	}
	type observation struct {
		names []string
		known bool
	}
	roster := make(map[Room]observation)
	for _, i := range s.Invites {
		if !i.Accepted || i.Source == "" || i.From != s.Me.Name || i.Room.Game != "Minecraft" {
			continue
		}
		for _, r := range s.Rooms {
			if r.Game != i.Room.Game || r.Session != i.Room.Session || r.Address == "" {
				continue
			}
			seen, ok := roster[r]
			if !ok {
				seen.names, seen.known = c.MinecraftPlayers(r)
				roster[r] = seen
			}
			if seen.known {
				if s.Joined == nil {
					s.Joined = map[string]string{}
				}
				s.Joined[i.ID] = joinState(s.Friends, s.Me.Minecraft, i.To, seen.names)
			}
			break
		}
	}
}

func joinState(friends []Person, host, to string, players []string) string {
	for _, f := range friends {
		if f.Name != to || f.Minecraft == "" {
			continue
		}
		if strings.EqualFold(host, f.Minecraft) {
			return "ambiguous"
		}
		for _, other := range friends {
			if other.Name != to && strings.EqualFold(other.Minecraft, f.Minecraft) {
				return "ambiguous"
			}
		}
		for _, name := range players {
			if strings.EqualFold(name, f.Minecraft) {
				return joinedYes
			}
		}
		return joinedNo
	}
	return joinedUnnamed
}
