package minecraft

import (
	"errors"
	"os"
	"path/filepath"
)

// serverStopped checks Minecraft's own world lock. harbor.lock ends with this
// app, but a server left behind by a crash keeps session.lock.
func serverStopped(dir string) error {
	file, err := os.OpenFile(filepath.Join(dir, "world", "session.lock"), os.O_RDWR, 0)
	if os.IsNotExist(err) {
		return nil
	}
	if err == nil {
		defer file.Close()
		err = lockFile(file)
	}
	if err != nil {
		return errors.New("Minecraft still has this world open. Close its Java process in Task Manager, then try again.")
	}
	return nil
}
