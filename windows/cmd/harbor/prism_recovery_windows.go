package main

import (
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"path/filepath"
	"slices"
	"sync"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

// A game can keep running after its window closes. Ending it can lose
// progress. Scans and Task Manager never end a game. Only a separately
// confirmed request for a specific, rechecked client can force it to exit.

const prismLeftoverExpiry = 2 * time.Minute

var (
	prismLeftovers = struct {
		sync.Mutex
		rows map[string]prismLeftover
	}{rows: map[string]prismLeftover{}}

	errPrismUnchecked = errors.New("Could not check running games. Changes are locked.")
	errPrismWriting   = errors.New("This game is still writing and may be saving or connected to a server. If you closed it, ask the host to disconnect you. Wait a minute and check again.")

	// Replaced by tests.
	prismGameScan    = func(dir string) ([]prismGame, bool, bool) { return scanPrismGames(dir, 0) }
	prismSettle      = 5 * time.Second // How long a game must go without writing.
	prismTaskManager = func(a *app) error {
		system, err := windows.GetSystemDirectory()
		if err != nil || !a.window.Open(filepath.Join(system, "Taskmgr.exe")) {
			return errors.New("Windows could not open Task Manager. Press Ctrl+Shift+Esc to open it. No game was closed.")
		}
		return nil
	}
)

type prismLeftover struct {
	game    prismGame
	expires time.Time
}

// prismActivity reads when a process started and how often it has written.
func prismActivity(pid uint32) (created int64, writes uint64, ok bool) {
	process, err := windows.OpenProcess(windows.PROCESS_QUERY_LIMITED_INFORMATION, false, pid)
	if err != nil {
		return 0, 0, false
	}
	defer windows.CloseHandle(process)
	return prismHandleActivity(process)
}

func prismHandleActivity(process windows.Handle) (created int64, writes uint64, ok bool) {
	var started, exited, kernel, user windows.Filetime
	if windows.GetProcessTimes(process, &started, &exited, &kernel, &user) != nil {
		return 0, 0, false
	}
	// IO_COUNTERS
	var io struct{ ReadOps, WriteOps, OtherOps, ReadBytes, WriteBytes, OtherBytes uint64 }
	if done, _, _ := prismKernel.NewProc("GetProcessIoCounters").Call(uintptr(process), uintptr(unsafe.Pointer(&io))); done == 0 {
		return 0, 0, false
	}
	return started.Nanoseconds(), io.WriteOps, true
}

// blocked explains why Harbor won't offer to help end this game.
func (g prismGame) blocked() error {
	switch {
	case g.shown:
		return errors.New("This game has an open window. Save and quit from there.")
	case g.age < prismStartup:
		return errors.New("This game may still be starting. Check again in a few minutes.")
	case !g.hidden:
		return errors.New("Harbor couldn’t check for open windows. Look for the game on your taskbar.")
	case !g.client || g.profile == "":
		return errors.New("Harbor couldn’t match this process to one Prism profile, so it can’t help end it.")
	case !g.counted || g.created <= 0:
		return errors.New("Harbor couldn’t check whether this game is still saving.")
	}
	return nil
}

func (g prismGame) same(other prismGame) bool {
	return g.counted && other.counted && g.pid == other.pid && g.created == other.created &&
		g.profile == other.profile && g.program == other.program
}

func listPrismLeftovers(ctx context.Context) (any, error) {
	dir, err := prismInstances()
	if err != nil {
		return nil, err
	}
	before, _, _ := prismGameScan(dir)
	if slices.ContainsFunc(before, func(g prismGame) bool { return g.blocked() == nil }) {
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-time.After(prismSettle):
		}
	}
	games, launcher, complete := prismGameScan(dir)
	if len(games) == 0 && !complete {
		return nil, errPrismUnchecked
	}
	prismLeftovers.Lock()
	defer prismLeftovers.Unlock()
	clear(prismLeftovers.rows) // Only the latest check can be used.
	rows := []map[string]any{}
	for _, game := range games {
		row := map[string]any{"label": game.String(), "profile": game.profile, "program": game.program, "pid": game.pid}
		if game.created != 0 {
			row["started"] = time.Unix(0, game.created).Local().Format("Jan 2, 3:04 PM")
		}
		reason := game.blocked()
		if reason == nil && !slices.ContainsFunc(before, func(g prismGame) bool { return g.blocked() == nil && g.same(game) && g.writes == game.writes }) {
			reason = errPrismWriting
		}
		if reason != nil {
			row["blocked"] = reason.Error()
		} else {
			id := rand.Text()
			prismLeftovers.rows[id] = prismLeftover{game, time.Now().Add(prismLeftoverExpiry)}
			row["id"] = id
		}
		rows = append(rows, row)
	}
	message := ""
	switch {
	case len(rows) == 0 && launcher:
		message = "No Prism games are running. Close Prism Launcher before making changes."
	case len(rows) == 0:
		message = "No Prism games are running. Refresh your profile to continue."
	}
	return map[string]any{"games": rows, "message": message}, nil
}

// Consume the single-use ticket before prompting. Recheck after the dialog
// because the client may have resumed, exited or started saving meanwhile.
func (a *app) recoverPrismLeftover(id string, force bool) (any, error) {
	prismLeftovers.Lock()
	picked, ok := prismLeftovers.rows[id]
	delete(prismLeftovers.rows, id)
	prismLeftovers.Unlock()
	if !ok || time.Now().After(picked.expires) {
		return nil, errors.New("This check is out of date. Find the stuck game again.")
	}
	if force && !prismConfirmEnd(a, picked.game) {
		return map[string]any{"message": "Cancelled. No game was closed."}, nil
	}
	if !prismMu.TryLock() {
		return nil, errors.New("Harbor is still working with your Prism files. Wait for it to finish, then check again.")
	}
	defer prismMu.Unlock()
	dir, err := prismInstances()
	if err != nil {
		return nil, err
	}
	want := picked.game
	games, _, complete := prismGameScan(dir)
	at := slices.IndexFunc(games, func(g prismGame) bool { return g.pid == want.pid })
	if at < 0 && !complete {
		return nil, errPrismUnchecked
	}
	if at < 0 {
		return map[string]any{"message": "This game has already closed. Refresh your profile to continue."}, nil
	}
	game := games[at]
	if err := game.blocked(); err != nil {
		return nil, err
	}
	if !game.same(want) {
		return nil, errors.New("A different game is using this PID now. Find the stuck game again.")
	}
	if game.writes != want.writes {
		return nil, errPrismWriting
	}
	if time.Now().After(picked.expires) {
		return nil, errors.New("This check is out of date. Find the stuck game again.")
	}
	if force {
		if err := endPrismGame(dir, game); err != nil {
			return nil, err
		}
		return map[string]any{"message": fmt.Sprintf("Closed “%s” (PID %d). Refresh your profile to continue.", game.profile, game.pid)}, nil
	}
	if err := prismTaskManager(a); err != nil {
		return nil, err
	}
	return map[string]any{"message": fmt.Sprintf("Harbor asked Windows to open Task Manager. Choose Details and find %s with PID %d. "+
		"Check that both match, then choose End task. Leave every other Java process alone. "+
		"If that PID isn’t listed, the game has already closed. Then choose “Find a stuck game” again to check.", game.program, game.pid)}, nil
}

// prismRecoveryJS adds the recovery panel above the Prism profile tools.
const prismRecoveryJS = `
function initPrismRecovery() {
  const root = el("prismTools");
  if (!root || root.querySelector("[data-recovery]")) return;
  const make = (tag, text = "", className = "") => {
    const node = document.createElement(tag);
    node.textContent = text;
    if (className) node.className = className;
    return node;
  };
  const send = (ID, value) => call("prismTools", {ID, Players:JSON.stringify(value)});
  async function ask(operation, data = {}) {
    let result = await send(operation, data);
    while (result?.job) {
      await new Promise(done => setTimeout(done, 300));
      result = await send("poll", {Job:result.job});
    }
    return result;
  }
  const box = make("section", "", "panel"), check = make("button", "Find a stuck game", "nightButton");
  const note = make("p"), problem = make("p"), rows = make("div");
  box.dataset.recovery = "true";
  box.setAttribute("aria-label", "Stuck game recovery");
  check.type = "button";
  note.setAttribute("role", "status");
  problem.setAttribute("role", "alert");
  box.append(make("p", "Closed Minecraft, but Harbor says it’s still running?"), check, note, problem, rows);
  let busy = false;
  async function run(message, task) {
    if (busy) return;
    busy = check.disabled = true;
    problem.textContent = "";
    note.textContent = message;
    try { note.textContent = await task() || ""; }
    catch (error) { note.textContent = ""; problem.textContent = String(error); }
    finally { busy = check.disabled = false; }
  }
  function gameRow(game) {
    const row = make("div", "", "panel");
    row.append(make("strong", game.label));
    if (game.started) row.append(make("p", "Started " + game.started));
    if (!game.id) {
      row.append(make("p", game.blocked));
      return row;
    }
    const open = make("button", "Open Task Manager to end it…", "nightButton");
    open.type = "button";
    open.onclick = () => {
      if (busy || !confirm("Open Task Manager to end “" + game.profile + "” (" + game.program + ", PID " + game.pid + ")?\n\n" +
        "Ending it can lose unsaved progress or damage a world that’s still saving. Harbor can’t tell whether everything was saved. " +
        "Harbor won’t end the game. You choose End task in Task Manager.")) return;
      run("Checking the game again…", async () => {
        rows.replaceChildren(); // Each check can be used once, including after an error.
        return (await ask("leftover", {Check:game.id, Confirm:true})).message;
      });
    };
    const end = make("button", "Force quit this game…", "nightButton");
    end.type = "button";
    end.onclick = () => run("Waiting for confirmation and checking the game again…", async () => {
      rows.replaceChildren();
      return (await ask("endleftover", {Check:game.id, Confirm:true})).message;
    });
    row.append(make("p", "If you’re still listed on a server, ask the host to disconnect you first. Force quitting can lose unsaved progress."), end, open);
    return row;
  }
  check.onclick = () => run("Checking whether any game is still running or saving…", async () => {
    rows.replaceChildren();
    const {games, message} = await ask("leftovers");
    rows.replaceChildren(...games.map(gameRow));
    return message;
  });
  root.prepend(box);
}
initPrismTools = (init => () => { init(); initPrismRecovery(); })(initPrismTools);
`
