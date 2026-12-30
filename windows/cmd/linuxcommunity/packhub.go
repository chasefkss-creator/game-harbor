package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"path/filepath"
	"sync"
	"time"

	"gameharbor/windows/internal/packhub"
	"gameharbor/windows/internal/social"
)

// Only the local desktop parent can grant access to Prism. This socket
// carries lock/check/release bytes, never paths, keys, URLs or commands.
func invitePackHub(conn net.Conn) social.TechnicJob {
	var lock sync.Mutex
	return func(ctx context.Context, q packhub.Request, progress func(int, int)) (any, error) {
		if !lock.TryLock() {
			return nil, errors.New("Wait for the previous pack check to finish.")
		}
		defer lock.Unlock()
		h := packhub.Host{Free: packFree, Progress: progress}
		if q.Op == "install" {
			base := os.Getenv("XDG_DATA_HOME")
			if base == "" {
				home, e := os.UserHomeDir()
				if e != nil {
					return nil, errors.New("Could not locate your Prism library.")
				}
				base = filepath.Join(home, ".local", "share")
			}
			base = filepath.Join(base, "PrismLauncher")
			h.Instances = filepath.Join(base, "instances")
			h.Check = func() error {
				if ctx.Err() != nil {
					return ctx.Err()
				}
				conn.SetDeadline(time.Now().Add(10 * time.Second))
				var ok [1]byte
				_, err := conn.Write([]byte{'C'})
				if err == nil {
					_, err = io.ReadFull(conn, ok[:])
				}
				if err != nil {
					conn.Close()
					return errors.New("Reopen Friends & chat to reconnect to your Prism library.")
				}
				dirs := social.PrismLibraries(base)
				if ok[0] != '1' || len(dirs) == 0 || dirs[0] != h.Instances {
					return errors.New("Close Prism and Minecraft, finish other changes and check the primary Prism library before installing.")
				}
				return nil
			}
			defer func() {
				conn.SetWriteDeadline(time.Now().Add(time.Second))
				if _, err := conn.Write([]byte{'R'}); err != nil {
					conn.Close()
				}
			}()
		}
		return (packhub.Client{}).Do(ctx, q, h)
	}
}

func packHub(in io.Reader, out io.Writer) error {
	var args struct {
		Request                   packhub.Request
		Hosted                    bool
		Key, Instances, Downloads string
	}
	decoder := json.NewDecoder(io.LimitReader(in, 16384))
	if decoder.Decode(&args) != nil {
		return errors.New("Invalid modpack selection.")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Minute)
	defer cancel()
	c := packhub.Client{Key: args.Key, Downloads: args.Downloads}
	h := packhub.Host{Instances: args.Instances}
	h.Free = packFree
	h.Check = func() error {
		var idle bool
		if json.NewEncoder(out).Encode(map[string]bool{"checkIdle": true}) != nil || decoder.Decode(&idle) != nil || !idle {
			return errors.New("Close Prism and Minecraft and check the selected library before installing.")
		}
		dirs := social.PrismLibraries(filepath.Dir(args.Instances))
		if len(dirs) == 0 || dirs[0] != args.Instances {
			return errors.New("Prism’s library changed. Refresh and try again.")
		}
		return nil
	}
	h.Progress = func(done, total int) {
		if done == total || done%5 == 0 {
			json.NewEncoder(out).Encode(map[string]string{"progress": fmt.Sprintf("%d / %d files", done, total)})
		}
	}
	result, err := c.Do(ctx, args.Request, h)
	if err != nil {
		return json.NewEncoder(out).Encode(map[string]string{"error": err.Error()})
	}
	if args.Hosted {
		data, _ := result.(map[string]any)
		review, ok := data["review"].(packhub.Review)
		q := args.Request
		if ok && q.Source == "technic" && q.Op == "review" && review.Game == "1.12.2" && review.Loader == "forge" && review.LoaderVersion == "14.23.5.2860" && len(review.Manual) == 0 && len(review.Optional) == 0 {
			id := social.VerifiedTechnicProfile(ctx, args.Instances, q.Project+"@"+q.Version, review.Token, "")
			if id != "" {
				return json.NewEncoder(out).Encode(map[string]string{"profile": id})
			}
		}
		return json.NewEncoder(out).Encode(map[string]string{"error": "No matching player files. Prepare this pack in Game Harbor again."})
	}
	return json.NewEncoder(out).Encode(result)
}
