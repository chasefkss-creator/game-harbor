package social

import (
	"errors"
	"net/netip"
	"os"
	"slices"
	"strconv"
	"strings"
)

// maxMappings bounds one share. Satisfactory needs three.
const maxMappings = 4

// GuestMapping is one port of a shared server. The service learns the host's
// port numbers only to keep their relation: equal numbers stay equal and
// neighbours stay neighbours. It never learns or chooses an address.
// Its position in the list is the ID that travels with guest traffic.
type GuestMapping struct {
	Proto  string // "tcp" or "udp"
	Port   int    // on the host's PC
	Public int    `json:",omitempty"` // on the relay, set in the answer
}

// checkMappings accepts a bounded list without duplicates, in the one order
// both sides use: by port, TCP first.
func checkMappings(maps []GuestMapping) error {
	bad := errors.New("Choose between one and four different game ports.")
	if len(maps) == 0 || len(maps) > maxMappings {
		return bad
	}
	for n, m := range maps {
		if m.Proto != "tcp" && m.Proto != "udp" || m.Port < 1024 || m.Port > 65535 || n > 0 && compareMappings(maps[n-1], m) >= 0 {
			return bad
		}
	}
	return nil
}
func compareMappings(a, b GuestMapping) int {
	if a.Port != b.Port {
		return a.Port - b.Port
	}
	return strings.Compare(a.Proto, b.Proto)
}

// legacyShape names the built-in game with the same ports, for a service that
// predates mappings. Only the wire name is borrowed.
func legacyShape(maps []GuestMapping) string {
	switch {
	case len(maps) == 1 && maps[0].Proto == "tcp":
		return "Terraria"
	case len(maps) == 1:
		return "Palworld"
	case len(maps) == 2 && maps[0].Proto == "udp" && maps[1].Proto == "udp" && maps[1].Port == maps[0].Port+1:
		return "Project Zomboid"
	}
	return ""
}

// Ports that carry administration, databases, remote desktops or consoles.
// Refused for both protocols unless listed in riskyTCP.
var riskyPorts = map[int]string{
	1433: "a database", 1434: "a database", 1521: "a database", 3050: "a database", 3306: "a database", 5432: "a database", 5433: "a database",
	5984: "a database", 6379: "a database", 7474: "a database", 7687: "a database", 8086: "a database", 9042: "a database",
	9200: "a database", 9300: "a database", 11211: "a database", 27017: "a database", 27018: "a database", 27019: "a database", 28015: "a database", 33060: "a database",
	2049: "file sharing", 3260: "file sharing", 5357: "file sharing", 22000: "file sharing",
	1900: "device discovery", 5353: "device discovery", 5355: "device discovery",
	3389: "remote desktop", 5900: "remote desktop", 5901: "remote desktop", 5902: "remote desktop", 5903: "remote desktop", 5800: "remote desktop",
	5938: "remote desktop", 6568: "remote desktop", 7070: "remote desktop", 21118: "remote desktop", 47984: "remote desktop", 47989: "remote desktop", 47990: "remote desktop", 48010: "remote desktop",
	2222: "remote administration", 2375: "remote administration", 2376: "remote administration", 2377: "remote administration", 2379: "remote administration", 2380: "remote administration",
	5037: "remote administration", 5555: "remote administration", 5985: "remote administration", 5986: "remote administration", 6443: "remote administration",
	8200: "remote administration", 8500: "remote administration", 9090: "remote administration", 10000: "remote administration", 10250: "remote administration", 19999: "remote administration",
	3128: "a proxy", 1080: "a proxy", 11434: "a local AI service",
	8212: "a game’s admin controls", 25575: "a game’s admin controls",
}

// The same UDP numbers belong to games. Source and Factorio consoles use TCP
// 27015, and 7 Days to Die has web and telnet consoles on 8080 and 8081.
var riskyTCP = map[int]string{
	27015: "a game’s admin controls", 27016: "a game’s admin controls",
	8080: "a web control page", 8081: "a web control page", 8443: "a web control page", 8006: "a web control page",
}

// Lowercase names without .exe. A port number alone does not reveal these.
var riskyPrograms = map[string]bool{
	"system": true, "svchost": true, "lsass": true, "services": true, "wininit": true, "spoolsv": true,
	"sshd": true, "smbd": true, "nmbd": true, "systemd": true, "systemd-resolved": true, "avahi-daemon": true, "cupsd": true,
	"mysqld": true, "mariadbd": true, "postgres": true, "redis-server": true, "valkey-server": true, "mongod": true, "memcached": true,
	"dockerd": true, "containerd": true, "podman": true, "kubelet": true, "cockpit-ws": true, "ollama": true, "jupyter": true, "jupyter-lab": true, "jupyter-notebook": true,
	"x11vnc": true, "xvnc": true, "vncserver": true, "winvnc": true, "tvnserver": true, "xrdp": true, "teamviewer": true, "teamviewerd": true, "teamviewer_service": true,
	"anydesk": true, "rustdesk": true, "sunshine": true, "krfb": true, "krdpserver": true, "gnome-remote-desktop-daemon": true,
	"steam": true, "steamwebhelper": true, "chrome": true, "chromium": true, "firefox": true, "msedge": true, "msedgewebview2": true, "brave": true,
}

func programName(process string) string {
	return strings.TrimSuffix(strings.ToLower(process), ".exe")
}

// refuseTarget says why a listener must never be shared. The page shows the
// reason, but this check decides.
func refuseTarget(l localListener, managed func(localListener) bool) string {
	if l.Port < 1024 {
		return "Ports below 1024 belong to system services."
	}
	program := programName(l.Process)
	if l.PID != 0 && (l.PID == os.Getpid() || l.PID == os.Getppid()) || strings.HasPrefix(program, "gameharbor") || strings.HasPrefix(program, "game-harbor") || strings.HasPrefix(program, "game harbor") ||
		l.Proto == "tcp" && (l.Port >= 8798 && l.Port <= 8818 || l.Port >= 18879 && l.Port <= 18890) {
		return "This port belongs to Game Harbor."
	}
	if use := riskyPorts[l.Port]; use != "" {
		return "This port is commonly " + use + "."
	}
	if use := riskyTCP[l.Port]; use != "" && l.Proto == "tcp" {
		return "This port is commonly " + use + "."
	}
	if l.Port >= 5904 && l.Port <= 5909 || l.Port >= 6000 && l.Port <= 6010 {
		return "This port is commonly remote desktop."
	}
	if riskyPrograms[program] {
		return "This program is not a game server."
	}
	if managed(l) {
		return "Game Harbor runs this server. Share it from its own card."
	}
	return ""
}

// managedServers recognises the servers Game Harbor runs, including their other
// ports, such as a console on an unusual number. Those have their own checks.
func managedServers(all []localListener, rooms []Room) func(localListener) bool {
	ports, pids := map[int]bool{}, map[int]bool{}
	for _, r := range rooms {
		if addr, err := netip.ParseAddrPort(r.Address); err == nil {
			ports[int(addr.Port())] = true
			if r.Game == "Project Zomboid" {
				ports[int(addr.Port())+1] = true
			}
		}
	}
	for _, l := range all {
		if ports[l.Port] && l.PID != 0 {
			pids[l.PID] = true
		}
	}
	return func(l localListener) bool { return ports[l.Port] || pids[l.PID] }
}

// A preset is a hint for names and ports. None was tested with the real game.
type gamePreset struct {
	name     string
	programs []string // lowercase prefixes
	ports    []GuestMapping
	same     bool // guests must see the port number the server uses
}

var gamePresets = []gamePreset{
	// The game does not support a different outside number for its main port.
	{"Satisfactory", []string{"factoryserver"}, []GuestMapping{{Proto: "tcp", Port: 7777}, {Proto: "udp", Port: 7777}, {Proto: "tcp", Port: 8888}}, true},
	{"Factorio", []string{"factorio"}, []GuestMapping{{Proto: "udp", Port: 34197}}, false},
	{"Vintage Story", []string{"vintagestory"}, []GuestMapping{{Proto: "tcp", Port: 42420}, {Proto: "udp", Port: 42420}}, false},
	{"Minecraft Bedrock", []string{"bedrock_server"}, []GuestMapping{{Proto: "udp", Port: 19132}}, false},
}

// matchPreset goes by program name first, then by a complete set of ports.
func matchPreset(process string, ports []LocalPort) *gamePreset {
	program := programName(process)
	for n := range gamePresets {
		for _, prefix := range gamePresets[n].programs {
			if program != "" && strings.HasPrefix(program, prefix) {
				return &gamePresets[n]
			}
		}
	}
	for n := range gamePresets {
		if !slices.ContainsFunc(gamePresets[n].ports, func(m GuestMapping) bool {
			return !slices.ContainsFunc(ports, func(p LocalPort) bool { return p.Proto == m.Proto && p.Port == m.Port })
		}) {
			return &gamePresets[n]
		}
	}
	return nil
}

// LocalServer is one program with open ports, for the host to choose from.
type LocalServer struct {
	PID     int
	Process string      `json:",omitempty"` // empty: unknown, treat with care
	Game    string      `json:",omitempty"` // a guess from the name or ports
	Same    bool        `json:",omitempty"` // the guessed game needs equal port numbers
	Ports   []LocalPort // by port, TCP first
}
type LocalPort struct {
	Proto   string
	Port    int
	Hint    bool   `json:",omitempty"` // the guessed game uses it
	Refused string `json:",omitempty"`
}

// maxLocalServers keeps the page readable on a PC with very many sockets.
const maxLocalServers = 100

// listServers groups listeners by program: likely games first.
func listServers(all []localListener, rooms []Room) []LocalServer {
	managed := managedServers(all, rooms)
	byPID := map[int]*LocalServer{}
	var order []*LocalServer
	for _, l := range all {
		if l.Port == 0 || !l.IP.IsValid() {
			continue
		}
		s := byPID[l.PID]
		if s == nil {
			s = &LocalServer{PID: l.PID, Process: l.Process}
			byPID[l.PID] = s
			order = append(order, s)
		}
		if !slices.ContainsFunc(s.Ports, func(p LocalPort) bool { return p.Proto == l.Proto && p.Port == l.Port }) {
			s.Ports = append(s.Ports, LocalPort{Proto: l.Proto, Port: l.Port, Refused: refuseTarget(l, managed)})
		}
	}
	rank := func(s *LocalServer) int {
		switch {
		case s.Game != "":
			return 0
		case !slices.ContainsFunc(s.Ports, func(p LocalPort) bool { return p.Refused == "" }):
			return 3
		case s.PID == 0:
			return 2
		}
		return 1
	}
	for _, s := range order {
		slices.SortFunc(s.Ports, func(a, b LocalPort) int {
			return compareMappings(GuestMapping{Proto: a.Proto, Port: a.Port}, GuestMapping{Proto: b.Proto, Port: b.Port})
		})
		if g := matchPreset(s.Process, s.Ports); g != nil {
			s.Game, s.Same = g.name, g.same
			for n := range s.Ports {
				p := &s.Ports[n]
				p.Hint = p.Refused == "" && slices.ContainsFunc(g.ports, func(m GuestMapping) bool { return m.Proto == p.Proto && m.Port == p.Port })
			}
		}
	}
	slices.SortStableFunc(order, func(a, b *LocalServer) int {
		if d := rank(a) - rank(b); d != 0 {
			return d
		}
		return strings.Compare(programName(a.Process), programName(b.Process))
	})
	var out []LocalServer
	for _, s := range order[:min(len(order), maxLocalServers)] {
		out = append(out, *s)
	}
	return out
}

// owners returns the programs that would receive traffic sent to addr. The
// most specific binding wins, as it does in the system.
func owners(all []localListener, proto string, addr netip.AddrPort) map[int]bool {
	levels := []netip.Addr{addr.Addr(), netip.IPv6Unspecified()}
	if addr.Addr().Is4() {
		// An IPv6 wildcard socket may take IPv4 too, when nothing else does.
		levels = []netip.Addr{addr.Addr(), netip.IPv4Unspecified(), netip.IPv6Unspecified()}
	}
	for _, ip := range levels {
		found := map[int]bool{}
		for _, l := range all {
			if l.Proto == proto && l.Port == int(addr.Port()) && l.IP == ip {
				found[l.PID] = true
			}
		}
		if len(found) > 0 {
			return found
		}
	}
	return nil
}

// owned reports whether pid, and nothing else, answers at addr.
func owned(all []localListener, proto string, addr netip.AddrPort, pid int) bool {
	found := owners(all, proto, addr)
	return len(found) == 1 && found[pid]
}

// resolveTarget finds where to connect for a listener of pid: loopback for a
// wildcard, otherwise the listener's own address. It fails when another program
// would answer there.
func resolveTarget(all []localListener, m GuestMapping, pid int) (netip.AddrPort, bool) {
	var at []netip.Addr
	for _, l := range all {
		if l.Proto != m.Proto || l.Port != m.Port || l.PID != pid || l.IP.IsMulticast() || l.IP.IsLinkLocalUnicast() {
			continue
		}
		switch l.IP {
		case netip.IPv4Unspecified():
			at = append(at, netip.AddrFrom4([4]byte{127, 0, 0, 1}))
		case netip.IPv6Unspecified():
			at = append(at, netip.IPv6Loopback())
		default:
			at = append(at, l.IP)
		}
	}
	// Loopback first, then IPv4, so that the choice does not depend on order.
	slices.SortFunc(at, func(a, b netip.Addr) int {
		if a.Is4() != b.Is4() {
			if a.Is4() {
				return -1
			}
			return 1
		}
		if a.IsLoopback() != b.IsLoopback() {
			if a.IsLoopback() {
				return -1
			}
			return 1
		}
		return a.Compare(b)
	})
	for _, ip := range at {
		if addr := netip.AddrPortFrom(ip, uint16(m.Port)); owned(all, m.Proto, addr, pid) {
			return addr, true
		}
	}
	return netip.AddrPort{}, false
}

func describePorts(maps []GuestMapping) string {
	var out []string
	for _, m := range maps {
		out = append(out, strings.ToUpper(m.Proto)+" "+strconv.Itoa(m.Port))
	}
	return strings.Join(out, ", ")
}
