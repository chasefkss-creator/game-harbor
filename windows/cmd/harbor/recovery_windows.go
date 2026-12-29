package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"golang.org/x/sys/windows"
)

var errStillRunning = errors.New("This world's last server is still running. Close it in Task Manager, then try again. No save was changed.")

// A process record outlives Harbor, so a restart can tell that an earlier
// server still has the world open. The start time guards against reused IDs.
type processRecord struct {
	PID     int
	Created int64
}

func processCreated(pid int) (int64, bool) {
	h, err := windows.OpenProcess(windows.PROCESS_QUERY_LIMITED_INFORMATION|windows.SYNCHRONIZE, false, uint32(pid))
	if err != nil {
		return 0, false
	}
	defer windows.CloseHandle(h)
	if state, err := windows.WaitForSingleObject(h, 0); err != nil || state != uint32(windows.WAIT_TIMEOUT) {
		return 0, false
	}
	var created, exited, kernel, user windows.Filetime
	if windows.GetProcessTimes(h, &created, &exited, &kernel, &user) != nil {
		return 0, false
	}
	return created.Nanoseconds(), true
}

func recordProcess(file string, pid int) error {
	created, ok := processCreated(pid)
	if !ok {
		return nil // It already ended.
	}
	return writeValheim(file, processRecord{pid, created})
}

func recordedProcessRunning(file string) bool {
	var r processRecord
	raw, err := os.ReadFile(file)
	if err != nil || json.Unmarshal(raw, &r) != nil || r.PID <= 0 {
		return false
	}
	created, ok := processCreated(r.PID)
	return ok && created == r.Created
}

func saveFolders(game DedicatedGame) []string {
	if game == Palworld {
		return []string{"SaveGames"}
	}
	return []string{"Saves", "db"}
}

// saveFiles lists the save files of a world with the newest change time.
func saveFiles(world string, game DedicatedGame) (map[string]int64, time.Time, error) {
	files := map[string]int64{}
	var newest time.Time
	for _, folder := range saveFolders(game) {
		err := filepath.WalkDir(filepath.Join(world, folder), func(path string, d fs.DirEntry, err error) error {
			if os.IsNotExist(err) {
				return nil
			}
			if err != nil || d.IsDir() {
				return err
			}
			if !d.Type().IsRegular() {
				return errInvalid
			}
			info, err := d.Info()
			if err != nil {
				return err
			}
			rel, err := filepath.Rel(world, path)
			if err != nil {
				return err
			}
			files[rel] = info.Size()
			if info.ModTime().After(newest) {
				newest = info.ModTime()
			}
			return nil
		})
		if err != nil {
			return nil, newest, err
		}
	}
	return files, newest, nil
}

func sameFile(a, b string) bool {
	x, err := os.Open(a)
	if err != nil {
		return false
	}
	defer x.Close()
	y, err := os.Open(b)
	if err != nil {
		return false
	}
	defer y.Close()
	p, q := make([]byte, 64<<10), make([]byte, 64<<10)
	for {
		n, e1 := io.ReadFull(x, p)
		m, e2 := io.ReadFull(y, q)
		if !bytes.Equal(p[:n], q[:m]) {
			return false
		}
		if e1 != nil || e2 != nil {
			ended := func(e error) bool { return e == io.EOF || e == io.ErrUnexpectedEOF }
			return ended(e1) && ended(e2)
		}
	}
}

// sameSave reports whether world holds no progress beyond prior.
func sameSave(world, prior string, game DedicatedGame) bool {
	files, _, err := saveFiles(world, game)
	if err != nil {
		return false
	}
	if prior == "" {
		return len(files) == 0
	}
	old, _, err := saveFiles(prior, game)
	if err != nil || len(old) != len(files) {
		return false
	}
	for name, size := range files {
		if other, ok := old[name]; !ok || other != size || !sameFile(filepath.Join(world, name), filepath.Join(prior, name)) {
			return false
		}
	}
	return true
}

func sessionWorld(engine string, game DedicatedGame) string {
	if game == Palworld {
		return filepath.Join(engine, "Pal", "Saved")
	}
	return filepath.Join(engine, "harbor-world")
}

// recoverSession archives a save that an earlier session never archived, such
// as after a crash or a power cut. It becomes the next numbered snapshot. The
// prior snapshot and any other session folder stay in place.
func recoverSession(dir string, room HostRoom, prior, next string) (bool, error) {
	if recordedProcessRunning(filepath.Join(dir, "server.json")) {
		return false, errStillRunning
	}
	var latest time.Time
	if prior != "" {
		_, at, err := saveFiles(prior, room.Game)
		if err != nil {
			return false, err
		}
		latest = at
	}
	runs, err := os.ReadDir(dir)
	if err != nil {
		return false, err
	}
	engine := ""
	for _, d := range runs {
		path := filepath.Join(dir, d.Name())
		if !d.IsDir() || !strings.HasPrefix(d.Name(), "run-") || !directPath(path) {
			continue
		}
		world := sessionWorld(path, room.Game)
		if !directPath(world) || !completeSave(world, room.Game) {
			continue
		}
		_, at, err := saveFiles(world, room.Game)
		// A folder older than the last snapshot was already left behind.
		if err != nil || !at.After(latest) || sameSave(world, prior, room.Game) {
			continue
		}
		engine, latest = path, at
	}
	if engine == "" {
		return false, nil
	}
	exe := javaServer
	if room.Game == Palworld {
		exe = palServer
	}
	// Windows refuses to open a running program for writing.
	if f, err := os.OpenFile(filepath.Join(engine, exe), os.O_RDWR, 0); err == nil {
		f.Close()
	} else if !os.IsNotExist(err) {
		return false, errStillRunning
	}
	if err := os.Rename(sessionWorld(engine, room.Game), next); err != nil {
		return false, errors.New("The last session's save could not be recovered. Close its server and check disk access. Its files were left in place.")
	}
	os.RemoveAll(engine) // Only the copied server is left here.
	return true, nil
}

// The ignore flag set for our own Ctrl+C is inherited by child processes. A
// server started while it is set would never react to its stop signal.
var consoleMu sync.Mutex

func ignoreCtrlC(ignore bool) bool {
	flag := uintptr(0)
	if ignore {
		flag = 1
	}
	ok, _, _ := windows.NewLazySystemDLL("kernel32.dll").NewProc("SetConsoleCtrlHandler").Call(0, flag)
	return ok != 0
}

func startListening(start func() error) error {
	consoleMu.Lock()
	defer consoleMu.Unlock()
	ignoreCtrlC(false)
	return start()
}

// keepOnCtrlC lets this process outlive the Ctrl+C it sends to its server.
// AllocConsole removes the handler that the Go runtime installed at startup.
func keepOnCtrlC() bool {
	handler := windows.NewCallback(func(event uintptr) uintptr {
		if slices.Contains([]uintptr{windows.CTRL_C_EVENT, windows.CTRL_BREAK_EVENT}, event) {
			return 1
		}
		return 0
	})
	ok, _, _ := windows.NewLazySystemDLL("kernel32.dll").NewProc("SetConsoleCtrlHandler").Call(handler, 1)
	return ok != 0
}
