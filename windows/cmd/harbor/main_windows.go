package main

import (
	"context"
	"crypto/rand"
	_ "embed"
	"encoding/hex"
	"errors"
	"fmt"
	"gameharbor/windows/internal/desktop"
	"gameharbor/windows/internal/minecraft"
	"gameharbor/windows/internal/preflight"
	"gameharbor/windows/internal/social"
	webview "github.com/jchv/go-webview2"
	"github.com/jchv/go-webview2/webviewloader"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
)

//go:embed host.html
var dashboard string

//go:embed art.js
var artwork string

//go:embed dashboard.js
var script string

//go:embed nights.js
var nightsJS string

//go:embed mods.js
var modsJS string

//go:embed terraria.js
var terrariaJS string

//go:embed saved.js
var savedJS string

//go:embed navigation.js
var navigationJS string

var extras = savedJS + "\n;" + navigationJS + "\n;" + prismLibraryJS + "\n;" + prismJS + "\n;" + prismRecoveryJS + "\n;" + sourcesJS + "\n;" + exportJS + "\n;" + terrariaJS + "\n;" + nightsJS + "\n;" + modsJS + "\n;" + trialsJS + "\n;" + backupsJS + "\n;" + storyJS + "\n;"

type app struct {
	desktopInvite atomic.Pointer[string]
	gate          sync.Mutex
	night         nightManager
	home          string
	window        *desktop.Window
	host          *minecraft.Host
	packs         []minecraft.Pack
	community     social.Client
	live          social.Room
	world         minecraft.World
	alerts        int
	pairedClients sync.Map // release -> locally reviewed Pack Hub token
	joiningServer bool     // guarded by gate
	// Never take gate while holding this. Community calls wait for the network.
	communityMu sync.Mutex
}

//go:embed valheim.js
var valheimJS string

//go:embed dedicated.js
var dedicatedJS string

//go:embed friends.js
var friendsJS string

//go:embed settings.js
var settingsJS string

func main() {
	if valheimWorker() {
		return
	}
	defer stopDedicated()
	runtime.LockOSThread()
	window := &desktop.Window{}
	home, err := preflight.Home()
	if err != nil {
		window.Error(err)
		return
	}
	if len(os.Args) == 2 && os.Args[1] == "--network" {
		desktop.Run("Game Harbor · Network", func(w *desktop.Window) { w.Network(home, false, w.Close, w.Close) })
		return
	}
	uri, err := invitationArgs(os.Args[1:], os.Stdin)
	if err != nil {
		window.Error(err)
		return
	}
	if uri != "" && os.Args[1] == "--review-invite" {
		if !forwardInvitation(uri) && launchInvite(uri) != nil {
			window.Error(errors.New("Could not open this invite. Start Game Harbor and choose Join game → Paste invite link."))
		}
		return
	}
	if v, e := webviewloader.GetInstalledVersion(); e != nil || v == "" {
		if window.Message("Game Harbor", "This PC needs Microsoft Edge WebView2. Open Microsoft's runtime download page? Install the Evergreen Runtime and reopen Game Harbor from Start.", 0x24) == 6 {
			window.Open("https://developer.microsoft.com/microsoft-edge/webview2/")
		}
		return
	}
	view := webview.NewWithOptions(webview.WebViewOptions{AutoFocus: true, DataPath: filepath.Join(home, "Dashboard"), WindowOptions: dashboardSize()})
	if view == nil {
		window.Error(errors.New("Unable to open the dashboard. Check your Microsoft WebView2 installation."))
		return
	}
	defer view.Destroy()
	window.Handle = uintptr(view.Window())
	a := &app{home: home, window: window, host: minecraft.New(), packs: minecraft.Catalog()}
	if link := social.DesktopInvite(uri); link != "" {
		a.desktopInvite.Store(&link)
	}
	defer a.stopTerraria()
	defer stopBackups()
	a.community.Home = home
	a.community.CurseKey = a.curseKey
	a.community.Technic = a.runPackHub
	a.community.LANManaged = func(_, port int) bool {
		conf, e := preflight.Load(a.home)
		state := a.host.Status().State
		return e != nil || port == conf.Port && state != "stopped" && state != "failed"
	}
	a.community.LANHost = func() string {
		conf, e := preflight.Load(a.home)
		if e != nil || preflight.ValidateNetwork(conf.Network) != nil {
			return ""
		}
		return conf.Network.Address.String()
	}
	a.community.GameRunning = func(r social.Room) bool {
		if r.Game == "Terraria" {
			live, ok := a.terrariaRoom()
			return ok && live.Session == r.Session && live.Address == r.Address
		}
		game := Palworld
		if r.Game == "Project Zomboid" {
			game = Zomboid
		} else if r.Game != "Palworld" {
			return false
		}
		dedicatedMu.Lock()
		defer dedicatedMu.Unlock()
		live := dedicatedRuns[game]
		return live != nil && live.cancel != nil && live.password != "" && live.Session == r.Session && live.Endpoint == r.Address && strings.HasPrefix(live.Status, "Running ")
	}
	a.community.MinecraftRunning = func(r social.Room, anyone bool) bool {
		a.gate.Lock()
		defer a.gate.Unlock()
		state := a.host.Status()
		return state.State == "running" && state.Address == r.Address && a.inviteRoom().Session == r.Session && !a.trialActive() && a.world.Anyone == anyone && a.world.CanShare(a.home)
	}
	a.community.MinecraftPlayers = func(r social.Room) ([]string, bool) {
		a.gate.Lock()
		defer a.gate.Unlock()
		if a.inviteRoom().Session != r.Session || a.trialActive() || a.host.Status().Address != r.Address {
			return nil, false
		}
		return a.host.OnlinePlayers()
	}
	defer a.community.Close()
	// Only the embedded document knows this per-launch capability.
	var nonce [24]byte
	if _, err = rand.Read(nonce[:]); err != nil {
		window.Error(err)
		return
	}
	key := hex.EncodeToString(nonce[:])
	err = view.Bind("harborRequest", func(token string, r request) (any, error) {
		if token != key {
			return nil, errors.New("Invalid dashboard session")
		}
		if r.Action == "community" || r.Action == "profileCheck" {
			return nil, a.communityCall(r, func(js string) { view.Dispatch(func() { view.Eval(js) }) })
		}
		return a.handle(r)
	})
	if err != nil {
		window.Error(err)
		return
	}
	if err = a.protectClose(view); err != nil {
		window.Error(err)
		return
	}
	view.SetHtml(strings.Replace(dashboard, "<!--COMMUNITY-->", social.Panel, 1) + "<script>" + artwork + "\n" + strings.ReplaceAll(script, "SESSION_KEY", key) + "\n" + settingsJS + "\n" + social.GaleJS + "\n;" + valheimJS + "\n" + dedicatedJS + "\n" + friendsJS + "\n" + social.Script + extras + "\ninitializeDashboard();" + "</script></body></html>")
	done := make(chan struct{})
	go a.nightLoop(done)
	view.Run()
	close(done)
	a.gate.Lock()
	defer a.gate.Unlock()
	a.night.restart = ""
	a.pauseLAN()
	a.host.Stop()
	a.host.Wait(context.Background())
	a.finished()
}

type request struct {
	Action, ID, Name, Version, Players, Value string
	Pack                                      int
	Accepted, Anyone                          bool
	Options                                   minecraft.Options
	Profile                                   string
}

var steamIDs = map[string]string{"valheim": "896660", "zomboid": "380870", "palworld": "2394010", "terraria": "105600"}

func (a *app) handle(r request) (any, error) {
	if r.Action == "takeDesktopInvite" {
		if link := a.desktopInvite.Swap(nil); link != nil {
			return *link, nil
		}
		return "", nil
	}
	a.gate.Lock()
	defer a.gate.Unlock()
	a.finished()
	s := a.host.Status()
	idle := s.State == "stopped" || s.State == "failed"
	switch r.Action {
	case "reviewFirewall":
		return nil, a.reviewFirewall()
	case "terrariaRuntime":
		if r.Value == "xna" {
			return nil, a.open("https://www.microsoft.com/en-us/download/details.aspx?id=27598")
		}
		if r.Value == "2010" {
			return nil, a.open("https://www.microsoft.com/en-us/download/details.aspx?id=26999")
		}
		if r.Value == "2015" {
			return nil, a.open("https://aka.ms/vs/17/release/vc_redist.x86.exe")
		}
		return nil, errors.New("Unknown runtime.")
	case "installTerraria", "installTerrariaStatus":
		return runTerrariaSetup(a.home, r.Action == "installTerraria"), nil
	case "controls":
		return a.controls(r.ID, r.Name)
	case "terraria":
		return a.terraria(r.ID, r.Players)
	case "nights":
		return a.nights(r.ID, r.Players)
	case "packHelper":
		return nil, a.openHelper()
	case "releaseNotices":
		return releaseNotices(a.home, r.Value)
	case "checkReleases":
		return checkHarborReleases()
	case "releaseNotes":
		if !publicTag.MatchString(r.ID) {
			return nil, errInvalid
		}
		return nil, a.open(releasesBase + r.ID)
	case "prismTools":
		return a.prismTools(r.ID, r.Players)
	case "exportPack":
		return a.exportPack(r.ID, r.Players)
	case "sources":
		return a.sources(r.ID, r.Players)
	case "mods":
		return a.mods(r.ID, r.Players)
	case "story":
		return a.story(r.ID, r.Players)
	case "trials":
		return a.trials(r.ID, r.Players)
	case "backups":
		return a.backups(r.ID, r.Players)
	case "valheim":
		return handleValheim(a.home, r.ID, r.Players)
	case "dedicated":
		return handleDedicated(a.home, r.ID, r.Players)
	case "openFriends":
		return nil, a.openFriends(r.Name)
	case "friends":
		return handleFriends(a.home, r.ID, r.Players)
	case "status":
		if target, ok := a.localJoinTarget(s); ok {
			return struct {
				minecraft.Status
				JoinID   string `json:"joinID"`
				JoinPack string `json:"joinPack"`
			}{s, target.session, a.world.Pack.Name}, nil
		}
		return s, nil
	case "joinMyServer":
		return a.joinMyServer(r.ID, s)
	case "save":
		return nil, a.host.Save()
	case "stop":
		a.night.restart = ""
		return nil, a.host.Stop()
	case "library":
		worlds, warning := minecraft.Library(a.home)
		conf, _ := preflight.Load(a.home)
		downloads, downloadErr := minecraft.DownloadedPacks(a.home)
		if downloadErr != nil {
			warning = downloadErr
		}
		for _, p := range downloads {
			a.packIndex(p)
		}
		profiles, profileErr := minecraft.Profiles(a.home)
		if profileErr != nil {
			warning = profileErr
		}
		generated := map[string]bool{}
		for i, w := range worlds {
			o := w.Settings(a.home)
			worlds[i].Options = &o
			a.packIndex(w.Pack)
			generated[w.ID] = w.Generated(a.home)
		}
		for n, profile := range profiles {
			profiles[n].Pack.SyncCode = profile.Pack.ClientCode()
			a.packIndex(profiles[n].Pack)
		}
		result := map[string]any{"profiles": profiles, "defaults": minecraft.Defaults(), "generated": generated, "worlds": worlds, "network": conf.Network, "packs": a.packs, "versions": minecraft.Releases}
		legacyRelease, _ := minecraft.FindRelease("1.16.5")
		technicRelease, _ := minecraft.TechnicServers()[0].Release()
		result["packVersions"] = []minecraft.Release{legacyRelease, technicRelease}
		if warning != nil {
			result["warning"] = warning.Error()
		}
		return result, nil
	case "getPrism":
		return nil, a.open("https://prismlauncher.org/download/")
	case "java":
		return nil, a.open("https://adoptium.net/temurin/releases/")
	case "eula":
		return nil, a.open("https://www.minecraft.net/en-us/eula")
	case "install", "launch":
		id, ok := steamIDs[r.ID]
		if !ok {
			return nil, errors.New("Unknown game")
		}
		if r.Action == "install" {
			return nil, a.open("steam://install/" + id)
		}
		return nil, a.open("steam://rungameid/" + id)
	case "network":
		if !idle {
			return nil, errors.New("Stop Minecraft before changing the network.")
		}
		exe, err := os.Executable()
		if err != nil {
			return nil, err
		}
		cmd := exec.Command(exe, "--network")
		if err := cmd.Start(); err != nil {
			return nil, err
		}
		go cmd.Wait()
		return nil, nil
	}
	if !idle {
		return nil, errors.New("Save and stop the current Minecraft server first.")
	}
	switch r.Action {
	case "import":
		path := a.window.PickPack()
		if path == "" {
			return nil, nil
		}
		p, err := minecraft.Import(path)
		if err != nil {
			return nil, err
		}
		if err := minecraft.SaveDownloadedPack(a.home, p); err != nil {
			return nil, err
		}
		return map[string]any{"pack": p, "index": a.packIndex(p)}, nil
	case "removeProfile":
		return nil, minecraft.SaveProfile(a.home, minecraft.Profile{Name: r.Profile}, true)
	case "saveProfile", "create":
		if r.ID != "" && r.Action == "saveProfile" {
			worlds, _ := minecraft.Library(a.home)
			for _, w := range worlds {
				if w.ID == r.ID {
					return nil, minecraft.SaveProfile(a.home, minecraft.Profile{Name: r.Profile, Pack: w.Pack, Options: r.Options}, false)
				}
			}
			return nil, errors.New("Reopen the world first.")
		}
		if r.Pack < 0 || r.Pack >= len(a.packs) {
			return nil, errors.New("Choose a pack.")
		}
		p := a.packs[r.Pack]
		if r.Pack == 0 {
			p = minecraft.Vanilla(r.Version)
		}
		if r.Action == "saveProfile" {
			return nil, minecraft.SaveProfile(a.home, minecraft.Profile{Name: r.Profile, Pack: p, Options: r.Options}, false)
		}
		return minecraft.CreateConfigured(a.home, r.Name, p, r.Options)
	case "start", "settings", "copyWorld":
		if r.Action == "start" && !r.Accepted {
			return nil, errors.New("Review the Minecraft EULA first.")
		}
		worlds, _ := minecraft.Library(a.home)
		for _, w := range worlds {
			if w.ID == r.ID {
				if r.Action == "copyWorld" {
					return minecraft.CopyWorld(a.home, w, r.Name)
				}
				if err := r.Options.Validate(); err != nil {
					return nil, err
				}
				if w.Generated(a.home) {
					old := w.Settings(a.home)
					r.Options.Seed = old.Seed
					r.Options.Mode = old.Mode
				}
				w.Options = &r.Options
				if r.Action == "settings" {
					if !r.Anyone && strings.TrimSpace(r.Players) != "" {
						players, err := minecraft.Players(r.Players)
						if err != nil {
							return nil, err
						}
						w.Players = players
					} else if !r.Anyone {
						w.Players = nil
					}
					w.Anyone = r.Anyone
					return nil, w.Store(a.home)
				}
				return nil, a.start(w, r.Players, r.Anyone)
			}
		}
		return nil, errors.New("Reopen your saved server.")
	}
	return nil, errors.New("Unsupported dashboard action")
}

func (a *app) packIndex(p minecraft.Pack) int {
	if p.Name == "Vanilla" && p.Loader == "" {
		return 0
	}
	p.SyncCode = p.ClientCode()
	for i, existing := range a.packs {
		if reflect.DeepEqual(existing, p) {
			return i
		}
	}
	a.packs = append(a.packs, p)
	return len(a.packs) - 1
}

func (a *app) open(target string) error {
	if !a.window.Open(target) {
		return errors.New("Windows could not open the link. Check that the required app is installed.")
	}
	return nil
}

func bundledLoader(p minecraft.Pack) bool {
	return p.Family() == "forge" || p.Family() == "neoforge"
}
func loaderLabel(p minecraft.Pack) string {
	switch p.Family() {
	case "forge":
		return "Forge"
	case "neoforge":
		return "NeoForge"
	case "quilt":
		return "Quilt"
	case "fabric":
		return "Fabric"
	default:
		return "Vanilla"
	}
}
func modConsent(p minecraft.Pack, automatic bool) string {
	action := "Run"
	if automatic {
		action = "Allow automatic starts for"
	}
	if p.BundledServer() {
		release, _ := p.Release()
		return fmt.Sprintf("%s the official Technic server for %s, with %s %s and its bundled mods? Only run trusted code. Game Harbor will download the verified server pack, and Java %d for this app if needed. Set server RAM to 6 GB or more. Friends need the same pack version from Technic.", action, p.Name, loaderLabel(p), p.Loader, release.Java)
	}
	text := fmt.Sprintf("%s %s with %s %s and %d mods? Only run trusted code.", action, p.Name, loaderLabel(p), p.Loader, len(p.Mods))
	if bundledLoader(p) {
		release, _ := minecraft.FindRelease(p.Game)
		text += fmt.Sprintf(" Game Harbor will set up the loader and download Java %d for this app if needed.", release.Java)
	}
	return text
}
func (a *app) start(w minecraft.World, players string, anyone bool) error {
	return a.startApproved(w, players, anyone, false)
}
func (a *app) startApproved(w minecraft.World, players string, anyone, approved bool) error {
	var names []string
	if !anyone {
		var err error
		names, err = minecraft.Players(players)
		if err != nil {
			return err
		}
		w.Players = names
	}
	w.Anyone = anyone
	conf, err := preflight.Load(a.home)
	if err != nil || preflight.ValidateNetwork(conf.Network) != nil {
		return errors.New("Choose your current home connection in Network settings.")
	}
	if !approved && (bundledLoader(w.Pack) || len(w.Pack.Mods) > 0) && a.window.Message("Trust server mods?", modConsent(w.Pack, false), 0x134) != 6 {
		return errors.New("Start cancelled.")
	}
	if err = w.Store(a.home); err != nil {
		return err
	}
	a.world = w
	a.live = social.Room{Game: "Minecraft", Session: social.PackSession(rand.Text(), w.Pack.Game, w.Pack.ClientCode()), Version: w.Pack.Game, Pack: w.Pack.Name, Loader: w.Pack.Family(), LoaderVersion: w.Pack.Loader}
	if w.Pack.ClientRelease != "" && w.Pack.Loader == "" && len(w.Pack.Mods) == 0 {
		a.live.Pack = "Vanilla"
	}
	return a.host.Start(minecraft.Launch{DataDirectory: a.home, World: w, Address: conf.Network.Address.String(), Port: conf.Port, Name: w.Name, Players: w.Players})
}
