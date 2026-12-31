// Package minecraft manages a local Java world and its server process.
package minecraft

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"gameharbor/windows/internal/preflight"
	"io"
	"net"
	"net/netip"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"
)

type Status struct {
	Health  *Health `json:"health,omitempty"`
	Version string  `json:"version"`
	State   string  `json:"state"`
	Message string  `json:"message"`
	Address string  `json:"address,omitempty"`
	Program string  `json:"-"` // Local server executable for firewall review.
}

type Launch struct {
	World                              World
	DataDirectory, Java, Address, Name string
	Players                            []string
	Port                               int
	// Trials isolate their worlds but share the app's verified Java cache.
	javaHome string
}

type session struct {
	health               *Health
	lag                  time.Time
	done                 chan struct{}
	cancel               context.CancelFunc
	stdin                io.WriteCloser
	stopping, ready      bool
	note                 string // Replaces the usual message after a clean stop.
	reply                string
	emptySince, lastList time.Time
	uncertain            bool
	online               map[string]string // Joined players by lowercase name.
}

// counted records a player count or a join. Call it with Host.mu held.
func (s *session) counted(zero bool) {
	now := time.Now()
	if !zero {
		s.emptySince = time.Time{}
	} else {
		clear(s.online)
		if s.emptySince.IsZero() || now.Sub(s.lastList) > 65*time.Second {
			s.emptySince = now
		}
	}
	s.lastList = now
}

type Host struct {
	mu          sync.Mutex
	current     *session
	status      Status
	prepare     func(context.Context, string, Pack) error
	resolveJava func(context.Context, string, Release, func(string)) (string, error)
	command     func(string, ...string) *exec.Cmd
	checkPort   func(netip.Addr, int) error
}

func New() *Host {
	return &Host{
		status:      Status{Version: Version, State: "stopped", Message: "Ready to play."},
		prepare:     preparePack,
		resolveJava: serverJava,
		command:     exec.Command, checkPort: preflight.CheckPort,
	}
}

var playerName = regexp.MustCompile(`^[a-zA-Z0-9_]{3,16}$`)

func (h *Host) Status() Status {
	h.mu.Lock()
	defer h.mu.Unlock()
	s := h.status
	if h.current != nil && !h.current.stopping {
		s.Health = h.current.health
	}
	return s
}

func (h *Host) Start(options Launch) error {
	if err := options.World.validate(); err != nil {
		return err
	}
	address, err := netip.ParseAddr(options.Address)
	if err != nil || !address.Is4() || !address.IsPrivate() || options.Port < 1024 || options.Port > 65535 {
		return errors.New("Choose a home network and a Minecraft port between 1024 and 65535.")
	}
	if !options.World.Anyone && (len(options.Players) < 1 || len(options.Players) > 12) {
		return errors.New("Enter 1 to 12 Minecraft Java player names.")
	}
	if options.World.Anyone {
		options.Players = nil
	}
	for _, name := range options.Players {
		if !playerName.MatchString(name) {
			return errors.New("Enter the exact Minecraft Java player names.")
		}
	}
	if strings.ContainsAny(options.Name, "\r\n\\") {
		return errors.New("Save a valid PC name first.")
	}
	if !filepath.IsAbs(options.DataDirectory) || options.Java != "" && !filepath.IsAbs(options.Java) {
		return errors.New("Check your local server folder and Java path.")
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.current != nil {
		return errors.New("Game Harbor already has a Minecraft server open.")
	}
	ctx, cancel := context.WithCancel(context.Background())
	run := &session{cancel: cancel, done: make(chan struct{})}
	h.current = run
	h.status = Status{Version: options.World.Pack.Game, State: "preparing", Message: "Checking the world and server download…"}
	go h.run(ctx, run, options)
	return nil
}

// Approve grants this session only. A new launch rebuilds the list from world settings.
func (h *Host) Approve(root string, w World, player string) error {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.current == nil || h.status.State != "running" {
		return errors.New("Start Minecraft first.")
	}
	if w.Anyone {
		return nil
	}
	if !playerName.MatchString(player) {
		return errors.New("Ask your friend to set their Minecraft Java name first.")
	}
	list := filepath.Join(w.directory(root), "whitelist.json")
	if whitelistContains(list, []string{player}) {
		return nil
	}
	if _, err := io.WriteString(h.current.stdin, "whitelist add "+player+"\n"); err != nil {
		return err
	}
	run := h.current
	h.mu.Unlock()
	for attempts := 0; attempts < 25; attempts++ {
		time.Sleep(100 * time.Millisecond)
		if whitelistContains(list, []string{player}) {
			h.mu.Lock()
			if h.current == run && h.status.State == "running" {
				return nil
			}
			return errors.New("Minecraft stopped before the invite was ready.")
		}
	}
	h.mu.Lock()
	return errors.New("Minecraft hasn’t confirmed the name yet. Check the Java name and try again.")
}

var consoleReply = regexp.MustCompile(`\[Server thread/INFO\](?: \[[^\]]+\])?: (?:System chat: )?((?:There are |The game is |Target tick rate|Current tick rate|Average tick|Server tick|Saving |Saved |Set the time|Set minecraft:overworld|Set the weather|Changing to |Set weather|Made |Kicked |Set own game mode|Set .*game mode|Unknown or incomplete command).*)$`)

func (h *Host) Control(action string) (string, error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	s := h.current
	if s == nil || s.stopping || s.stdin == nil || h.status.State != "running" {
		return "", errors.New("Wait for the server to start.")
	}
	if action == "read" {
		return s.reply, nil
	}
	cmd := map[string]string{"players": "list", "ticks": "tick query", "save": "save-all flush", "day": "time set day", "night": "time set night", "clear": "weather clear", "rain": "weather rain"}[action]
	if v, name, ok := strings.Cut(action, ":"); ok && playerName.MatchString(name) {
		if prefix := map[string]string{"op": "op", "deop": "deop", "kick": "kick", "survival": "gamemode survival", "creative": "gamemode creative", "adventure": "gamemode adventure", "spectator": "gamemode spectator"}[v]; prefix != "" {
			cmd = prefix + " " + name
		}
	}
	if cmd == "" {
		return "", errors.New("Unsupported action")
	}
	if _, err := io.WriteString(s.stdin, cmd+"\n"); err != nil {
		return "", err
	}
	s.reply = "Command sent. Waiting for Minecraft…"
	return s.reply, nil
}
func (h *Host) Save() error {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.current == nil || h.status.State != "running" {
		return errors.New("Wait for Minecraft to finish starting.")
	}
	if _, err := io.WriteString(h.current.stdin, "save-all flush\n"); err != nil {
		return errors.New("Minecraft is no longer receiving console commands.")
	}
	h.status.Message = "Save requested. Minecraft also saves when stopped."
	return nil
}

func (h *Host) Stop() error {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.stopLocked(h.current)
}
func (h *Host) stopLocked(run *session) error {
	if run == nil || h.current != run {
		return nil
	}
	if run.stopping {
		return nil
	}
	run.stopping = true
	h.status = Status{Version: h.status.Version, State: "stopping", Message: "Saving and stopping Minecraft… Keep Game Harbor open. Mods can take a minute to close."}
	run.cancel()
	if run.stdin == nil {
		return nil
	}
	commands := "stop\n"
	if run.ready {
		commands = "save-all flush\nstop\n"
	}
	if _, err := io.WriteString(run.stdin, commands); err != nil {
		h.status.Message = "Waiting for Minecraft to exit. Keep this window open."
	}
	return nil
}

// Wait returns once the current run, including any save on shutdown, finishes.
func (h *Host) Wait(ctx context.Context) error {
	h.mu.Lock()
	run := h.current
	h.mu.Unlock()
	if run == nil {
		return nil
	}
	select {
	case <-run.done:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

func (h *Host) run(ctx context.Context, run *session, opts Launch) {
	var result error
	defer func() {
		run.cancel()
		h.mu.Lock()
		defer h.mu.Unlock()
		if result != nil && !errors.Is(result, context.Canceled) {
			h.status = Status{Version: h.status.Version, State: "failed", Message: result.Error()}
		} else if errors.Is(result, context.Canceled) {
			h.status = Status{Version: h.status.Version, State: "stopped", Message: "Start cancelled."}
		} else {
			h.status = Status{Version: h.status.Version, State: "stopped", Message: cmp.Or(run.note, "Minecraft stopped. Your world is stored on this PC.")}
		}
		h.current = nil
		close(run.done)
	}()
	result = h.runServer(ctx, run, opts)
}

func (h *Host) runServer(ctx context.Context, run *session, opts Launch) error {
	dir := opts.World.directory(opts.DataDirectory)
	if err := os.MkdirAll(dir, 0700); err != nil {
		return errors.New("Couldn’t open the Minecraft world folder.")
	}
	info, err := os.Lstat(dir)
	if err != nil || !info.IsDir() || info.Mode()&os.ModeSymlink != 0 {
		return errors.New("The Minecraft world folder must be a regular local folder.")
	}
	lock, err := os.OpenFile(filepath.Join(dir, "harbor.lock"), os.O_CREATE|os.O_RDWR, 0600)
	if err != nil {
		return errors.New("Couldn’t lock the Minecraft world folder.")
	}
	defer lock.Close()
	if err := lockFile(lock); err != nil {
		return errors.New("This world is already open in another Game Harbor window.")
	}
	if err := serverStopped(dir); err != nil {
		return err
	}
	spec := opts.World.Pack.loaderRelease()
	phase := func(text string) {
		h.mu.Lock()
		defer h.mu.Unlock()
		if h.current == run && !run.stopping {
			h.status.Message = text
		}
	}
	if opts.Java == "" {
		rel, ok := opts.World.Pack.Release()
		if !ok {
			return errors.New("This Minecraft version isn’t in this build.")
		}
		phase(fmt.Sprintf("Checking this PC for Java %d…", rel.Java))
		home := opts.javaHome
		if home == "" {
			home = opts.DataDirectory
		}
		java, e := h.resolveJava(ctx, home, rel, phase)
		if e != nil {
			if ctx.Err() != nil {
				return ctx.Err()
			}
			return e
		}
		opts.Java = java
		phase(fmt.Sprintf("Checking the Minecraft %s server files…", rel.Version))
	}
	if spec != nil {
		phase(fmt.Sprintf("Installing %s %s for %s. First setup can take a few minutes…", spec.family, spec.version, spec.title))
		installCtx, cancel := context.WithTimeout(ctx, 15*time.Minute)
		defer cancel()
		if e := spec.install(installCtx, dir, opts.Java); e != nil {
			return e
		}
		phase(fmt.Sprintf("Checking %d server mods for %s…", len(opts.World.Pack.Mods), spec.title))
	}
	technic := opts.World.Pack.technic()
	if technic != nil {
		phase(fmt.Sprintf("Preparing %s. First setup downloads %d MB and can take several minutes. Keep this PC online…", technic.name, (technic.archive.size+999999)/1000000))
	}
	if err := h.prepare(ctx, dir, opts.World.Pack); err != nil {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		return err
	}
	if ctx.Err() != nil {
		return ctx.Err()
	}
	port, err := preflight.GamePort(netip.MustParseAddr(opts.Address), opts.Port, h.checkPort)
	if err != nil {
		return err
	}
	opts.Port = port
	endpoint := net.JoinHostPort(opts.Address, strconv.Itoa(port))
	trial := opts.javaHome != "" // A disposable copy. Its original already has backups.
	if !trial {
		phase("Backing up this world before it starts…")
		if err := autoBackup(opts.DataDirectory, opts.World, BackupStart); err != nil {
			return errors.New("Couldn’t back up this world, so it was not started. Check free disk space.")
		}
	}
	if err := configure(dir, opts); err != nil {
		return err
	}
	jar := "server.jar"
	if opts.World.Pack.Loader != "" {
		jar = "fabric.jar"
	}
	settings := opts.World.Settings(opts.DataDirectory)
	args := []string{"-Xms512M", fmt.Sprintf("-Xmx%dG", settings.RAM-1)}
	if technic != nil {
		// Java 8 has no argument files. Keep Log4j message lookups off as well.
		args = append(args, "-Dlog4j2.formatMsgNoLookups=true", "-jar", technicLaunch, "nogui")
	} else if opts.World.Pack.quilt() {
		args = append(args, quiltArgs()...)
	} else if spec != nil && spec.game == "1.16.5" {
		args = append(args, "-jar", spec.argPath(), "nogui")
	} else if spec != nil {
		args = append(args, "@"+spec.argPath(), "nogui")
	} else {
		args = append(args, "-jar", jar, "nogui")
	}
	command := h.command(opts.Java, args...)
	command.Dir = dir
	isolateConsole(command)
	lines := &serverOutput{
		lag:     func() { h.mu.Lock(); run.lag = time.Now(); h.mu.Unlock() },
		answer:  func(v string) { h.mu.Lock(); defer h.mu.Unlock(); run.reply = v },
		listing: func(count, names string) { h.mu.Lock(); defer h.mu.Unlock(); run.listed(count, names) },
		player:  func(name string, joined bool) { h.mu.Lock(); defer h.mu.Unlock(); run.present(name, joined) },
		ready: func() {
			h.mu.Lock()
			run.ready = true
			h.mu.Unlock()
			go h.verifyPlayers(ctx, run, dir, endpoint, command.Path, opts.Players, settings, opts.World.Pack.Game)
		}}
	command.Stdout = lines
	command.Stderr = lines
	stdin, err := command.StdinPipe()
	if err != nil {
		return errors.New("Couldn’t open Minecraft’s console.")
	}
	h.mu.Lock()
	if run.stopping {
		h.mu.Unlock()
		stdin.Close()
		return context.Canceled
	}
	// Left in place by a crash or a power cut, and removed after a clean stop.
	crashes := crashReports(dir)
	marker, interrupted := filepath.Join(dir, openMarker), opts.World.Interrupted(opts.DataDirectory)
	if err = os.WriteFile(marker, nil, 0600); err == nil {
		err = command.Start()
	}
	if err == nil {
		run.stdin = stdin
		h.monitor(run, command.Process.Pid, dir, settings.RAM)
		h.status = Status{Version: h.status.Version, State: "starting", Message: "Starting Minecraft. First launch can take a few minutes."}
	}
	h.mu.Unlock()
	if err != nil {
		stdin.Close()
		if !interrupted {
			os.Remove(marker)
		}
		return errors.New("Minecraft couldn’t launch. Check your Java installation.")
	}
	if err := command.Wait(); err != nil {
		return errors.New("Minecraft exited with an error. Check logs/latest.log in the world folder." + lines.hint)
	}
	if lines.shutdownError {
		return errors.New("Java reported a shutdown error. Check the last save. Have players disconnect before the next stop.")
	}
	h.mu.Lock()
	stopped, ready := run.stopping, run.ready
	// Java can crash while stopping and still report success.
	crashed := crashReports(dir) > crashes
	if stopped && !crashed && !trial {
		h.status.Message = "World saved. Making a backup copy…"
	}
	h.mu.Unlock()
	if !stopped {
		return errors.New("Minecraft exited unexpectedly. Check logs/latest.log in the world folder." + lines.hint)
	}
	if crashed {
		return errors.New("Minecraft crashed while stopping. Check crash-reports in the world folder.")
	}
	if trial {
		return nil
	}
	kind := BackupStart
	if ready {
		kind = BackupGood
		os.Remove(marker)
	} else if !interrupted {
		os.Remove(marker) // Stopped while loading. Nothing new to worry about.
	}
	run.note = "Minecraft stopped. World saved and backed up."
	if err := autoBackup(opts.DataDirectory, opts.World, kind); err != nil {
		run.note = "Minecraft stopped. World saved, but the backup failed. Check free disk space."
	}
	return nil
}

func (h *Host) verifyPlayers(ctx context.Context, run *session, dir, endpoint, program string, names []string, settings Options, version string) {
	h.mu.Lock()
	if h.current != run || run.stopping {
		h.mu.Unlock()
		return
	}
	if settings.Hours > 0 {
		go func() {
			timer := time.NewTimer(time.Duration(settings.Hours) * time.Hour)
			defer timer.Stop()
			select {
			case <-run.done:
				return
			case <-timer.C:
				h.mu.Lock()
				defer h.mu.Unlock()
				h.stopLocked(run)
			}
		}()
	}
	if _, err := io.WriteString(run.stdin, settings.commands(version)); err != nil {
		h.status = Status{State: "needs-attention", Message: "Unable to apply game settings. Save and stop Minecraft."}
		h.mu.Unlock()
		return
	}
	if len(names) == 0 {
		h.status = runningStatus(h.status.Version, endpoint, program)
		h.mu.Unlock()
		return
	}
	for _, name := range names {
		if _, err := io.WriteString(run.stdin, "whitelist add "+name+"\n"); err != nil {
			h.mu.Unlock()
			return
		}
	}
	h.status.Message = "Checking approved Minecraft players…"
	h.mu.Unlock()
	deadline := time.NewTimer(30 * time.Second)
	defer deadline.Stop()
	poll := time.NewTicker(250 * time.Millisecond)
	defer poll.Stop()
	ok := false
check:
	for {
		if whitelistContains(filepath.Join(dir, "whitelist.json"), names) {
			ok = true
			break
		}
		select {
		case <-ctx.Done():
			return
		case <-deadline.C:
			break check
		case <-poll.C:
		}
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.current != run || run.stopping {
		return
	}
	if ok {
		h.status = runningStatus(h.status.Version, endpoint, program)
	} else {
		h.status = Status{Version: h.status.Version, State: "needs-attention", Message: "Minecraft started, but some player names couldn’t be approved. Save and stop, then check the Minecraft Java names and your connection."}
	}
}

func crashReports(dir string) int {
	reports, _ := filepath.Glob(filepath.Join(dir, "crash-reports", "*.txt"))
	return len(reports)
}

func runningStatus(version, endpoint, program string) Status {
	return Status{Version: version, State: "running", Message: "Use Invite for friends away from home. This address works on your home network.", Address: endpoint, Program: program}
}

func whitelistContains(path string, names []string) bool {
	in, err := os.Open(path)
	if err != nil {
		return false
	}
	defer in.Close()
	raw, err := io.ReadAll(io.LimitReader(in, 65537))
	if err != nil || len(raw) > 65536 {
		return false
	}
	var list []struct {
		Name string
		UUID string
	}
	if json.Unmarshal(raw, &list) != nil {
		return false
	}
	for _, name := range names {
		found := false
		for _, entry := range list {
			if len(entry.UUID) == 36 && strings.EqualFold(name, entry.Name) {
				found = true
				break
			}
		}
		if !found {
			return false
		}
	}
	return true
}

func configure(dir string, options Launch) error {
	// Each start uses the names the host just approved. Java resolves them
	// through its normal online-mode whitelist command once it is ready.
	if !options.World.Anyone {
		if err := writeText(dir, "whitelist.json", "[]\n"); err != nil {
			return errors.New("Could not reset the Minecraft player list.")
		}
	}
	if err := writeText(dir, "eula.txt", "eula=true\n"); err != nil {
		return errors.New("Couldn’t save EULA acceptance.")
	}
	properties := fmt.Sprintf("server-ip=%s\nserver-port=%d\nmotd=%s\nlevel-name=world\nonline-mode=true\nenforce-whitelist=%t\nwhite-list=%t\nenable-rcon=false\nenable-query=false\n", options.Address, options.Port, options.Name, !options.World.Anyone, !options.World.Anyone)
	// Retain gameplay preferences. Append managed keys last so they take precedence.
	settings := options.World.Settings(options.DataDirectory)
	if options.World.Pack.technic() != nil {
		properties += settings.legacyProperties()
	} else {
		properties += settings.properties()
	}
	path := filepath.Join(dir, "server.properties")
	if info, err := os.Lstat(path); err == nil {
		if !info.Mode().IsRegular() || info.Size() > 1<<20 {
			return errors.New("Check the server.properties file before starting.")
		}
		raw, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		managed := regexp.MustCompile("(?m)^[[:blank:]]*(server-ip|server-port|motd|level-name|online-mode|enforce-whitelist|white-list|enable-rcon|enable-query|gamemode|difficulty|level-type|level-seed|max-players|view-distance|simulation-distance|pvp|spawn-monsters|enable-command-block|spawn-protection|enforce-secure-profile)[[:blank:]]*=[^\\n]*\\n?")
		extra := strings.TrimRight(managed.ReplaceAllString(string(raw), ""), "\r\n")
		if extra != "" {
			properties = extra + "\n\n" + properties
		}
	} else if !os.IsNotExist(err) {
		return err
	}
	if err := writeText(dir, "server.properties", properties); err != nil {
		return errors.New("Couldn’t save the Minecraft server configuration.")
	}
	return nil
}

// serverOutput extracts the ready signal without retaining console history.
var countLine = regexp.MustCompile(`^\[[^\]]+\] \[Server thread/INFO\](?: \[[^\]]+\])?: (?:System chat: )?There are ([0-9]+) of a max of [0-9]+ players online(?:: *([^\r\n]*))?\r?$`)

// Minecraft 1.12 prints the count first and the names on the next line.
var legacyCountLine = regexp.MustCompile(`^\[[^\]]+\] \[Server thread/INFO\](?: \[[^\]]+\])?: There are ([0-9]+)/[0-9]+ players online:\r?$`)
var legacyNames = regexp.MustCompile(`^\[[^\]]+\] \[Server thread/INFO\](?: \[[^\]]+\])?: (.*?)\r?$`) // The session checks the names.

func (h *Host) PollEmpty() bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	s := h.current
	if s == nil || s.stopping || s.stdin == nil || h.status.State != "running" {
		return false
	}
	if _, err := io.WriteString(s.stdin, "list\n"); err != nil {
		return false
	}
	return !s.emptySince.IsZero() && time.Since(s.emptySince) >= 10*time.Minute && time.Since(s.lastList) < 40*time.Second
}

type serverOutput struct {
	shutdownError bool
	lag           func()
	hint          string
	answer        func(string)
	listing       func(count, names string)
	player        func(name string, joined bool)
	legacyCount   string // A 1.12 player count waiting for its line of names.
	partial       []byte
	ready         func()
	seen          bool
	discard       bool
}

var readyLine = regexp.MustCompile(`\[Server thread/INFO\](?: \[[^\]]+\])?: Done \([0-9.,]+s\)!`)

func (o *serverOutput) Write(data []byte) (int, error) {
	size := len(data)
	for len(data) > 0 {
		line, rest, found := bytes.Cut(data, []byte{'\n'})
		if !o.discard && len(o.partial)+len(line) <= 4096 {
			o.partial = append(o.partial, line...)
			// The JVM may exit 0 immediately after this prefix, without a newline.
			if bytes.HasPrefix(o.partial, []byte(`Exception in thread "Server Shutdown Thread"`)) {
				o.shutdownError = true
			}
		} else {
			o.partial = nil
			o.discard = true
		}
		if found {
			if !o.discard {
				if o.lag != nil && lagLine.Match(o.partial) {
					o.lag()
				}
				if hint := crashHint(o.partial); hint != "" {
					o.hint = hint
				}
			}
			if o.answer != nil && !o.discard {
				if m := consoleReply.FindSubmatch(o.partial); m != nil {
					o.answer(string(m[1]))
				}
			}
			if o.seen && !o.discard {
				if m := legacyNames.FindSubmatch(o.partial); m != nil && o.legacyCount != "" && o.listing != nil {
					o.listing(o.legacyCount, string(m[1]))
					o.legacyCount = ""
				} else if m := legacyCountLine.FindSubmatch(o.partial); m != nil && o.listing != nil {
					if string(m[1]) == "0" {
						o.listing("0", "")
					} else {
						o.legacyCount = string(m[1])
					}
				} else if m := countLine.FindSubmatch(o.partial); m != nil && o.listing != nil {
					o.listing(string(m[1]), string(m[2]))
				} else if m := accountLine.FindSubmatch(o.partial); m != nil && o.player != nil {
					o.player(string(m[1]), len(m[2]) > 0)
				} else if m := presenceLine.FindSubmatch(o.partial); m != nil && o.player != nil {
					o.player(string(m[1]), string(m[2]) == "joined")
				}
			}
			if !o.seen && readyLine.Match(o.partial) {
				o.seen = true
				o.ready()
			}
			o.partial = o.partial[:0]
			o.discard = false
		}
		data = rest
	}
	return size, nil
}

// CanShare requires the launched world's actual Java settings and, for restricted worlds, approved
// players. Recheck before forwarding a new connection.
func (w World) CanShare(root string) bool {
	if !w.Anyone && len(w.Players) == 0 {
		return false
	}
	dir := w.directory(root)
	if !w.Anyone && !whitelistContains(filepath.Join(dir, "whitelist.json"), w.Players) {
		return false
	}
	raw, err := os.ReadFile(filepath.Join(dir, "server.properties"))
	if err != nil {
		return false
	}
	required := map[string]string{"online-mode": "true", "white-list": strconv.FormatBool(!w.Anyone), "enforce-whitelist": strconv.FormatBool(!w.Anyone), "enable-rcon": "false", "enable-query": "false"}
	for _, line := range strings.Split(string(raw), "\n") {
		k, v, ok := strings.Cut(strings.TrimSpace(line), "=")
		if expected, needed := required[k]; needed {
			if !ok || expected == "" || v != expected {
				return false
			}
			required[k] = ""
		}
	}
	for _, v := range required {
		if v != "" {
			return false
		}
	}
	return true
}
