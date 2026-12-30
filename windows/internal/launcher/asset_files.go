package launcher

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"sync"
)

var assetIndexID = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9_.+-]{0,99}$`)

// provisionAssets fills Mojang's objects layout. Each file is installed only
// after its bytes match the verified asset index. Logical names never become
// disk paths. Legacy virtual resource layouts require a separate implementation.
func provisionAssets(ctx context.Context, cache string, c PreparedClient) (string, error) {
	var meta struct {
		AssetIndex struct {
			ID string
			download
		}
	}
	if json.Unmarshal(c.metadata, &meta) != nil || !assetIndexID.MatchString(meta.AssetIndex.ID) {
		return "", errors.New("invalid asset index selection")
	}
	a := meta.AssetIndex
	raw, err := fetchAssetIndex(ctx, cache, a.URL, a.SHA1, a.Size)
	if err != nil {
		return "", err
	}
	root, err := openCache(cache)
	if err != nil {
		return "", err
	}
	defer root.Close()
	assets, err := assetDirectory(root, "assets")
	if err != nil {
		return "", err
	}
	defer assets.Close()
	if err = downloadAssets(ctx, assets, raw, http.DefaultTransport); err != nil {
		return "", err
	}
	indexes, err := assetDirectory(assets, "indexes")
	if err != nil {
		return "", err
	}
	defer indexes.Close()
	// Recheck or publish the trusted index after every required object is ready.
	if err = writeAssetIndex(indexes, a.ID+".json", raw); err != nil {
		return "", err
	}
	return filepath.Join(cache, "assets"), nil
}

func assetDirectory(parent *os.Root, name string) (*os.Root, error) {
	if err := parent.Mkdir(name, 0700); err != nil && !os.IsExist(err) {
		return nil, err
	}
	info, err := parent.Lstat(name)
	if err != nil || !info.IsDir() {
		return nil, errors.New("asset directory must be an ordinary folder")
	}
	child, err := parent.OpenRoot(name)
	if err != nil {
		return nil, err
	}
	after, err := child.Stat(".")
	if err != nil || !os.SameFile(info, after) {
		child.Close()
		return nil, errors.New("asset folder changed")
	}
	return child, nil
}

func writeAssetIndex(root *os.Root, name string, raw []byte) error {
	if st, e := root.Lstat(name); e == nil && !st.Mode().IsRegular() {
		return errors.New("unexpected asset index file")
	} else if e != nil && !os.IsNotExist(e) {
		return e
	}
	tmp := "." + rand.Text() + ".part"
	f, err := root.OpenFile(tmp, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err != nil {
		return err
	}
	defer root.Remove(tmp)
	_, err = f.Write(raw)
	if err == nil {
		err = f.Sync()
	}
	if err = errors.Join(err, f.Close()); err != nil {
		return err
	}
	return root.Rename(tmp, name)
}

func downloadAssets(ctx context.Context, assets *os.Root, raw []byte, transport http.RoundTripper) error {
	if _, err := countAssets(raw); err != nil {
		return err
	}
	var index struct {
		Virtual        bool
		MapToResources bool `json:"map_to_resources"`
		Objects        map[string]struct {
			Hash string
			Size int64
		}
	}
	if json.Unmarshal(raw, &index) != nil || index.Virtual || index.MapToResources {
		return errors.New("this resource layout is not supported yet")
	}
	objects, err := assetDirectory(assets, "objects")
	if err != nil {
		return err
	}
	defer objects.Close()
	entries := map[string]int64{}
	for _, v := range index.Objects {
		entries[v.Hash] = v.Size
	}
	jobs := make(chan download, len(entries))
	for hash, size := range entries {
		jobs <- download{URL: "https://resources.download.minecraft.net/" + hash[:2] + "/" + hash, SHA1: hash, Size: size}
	}
	close(jobs)
	ctx, cancel := context.WithCancelCause(ctx)
	defer cancel(nil)
	client := downloadClient(transport)
	var workers sync.WaitGroup
	for range min(6, len(entries)) {
		workers.Go(func() {
			for d := range jobs {
				if ctx.Err() != nil {
					return
				}
				folder, e := assetDirectory(objects, d.SHA1[:2])
				if e == nil {
					// Empty objects still require the exact zero length, unlike metadata
					// whose size can be absent in Mojang's release list.
					if d.Size == 0 && d.SHA1 != "da39a3ee5e6b4b0d3255bfef95601890afd80709" {
						e = errors.New("invalid empty asset")
					}
					if e == nil {
						e = cacheDownload(ctx, client, folder, d.SHA1, d, nil)
					}
					folder.Close()
				}
				if e != nil {
					var pathError *os.PathError
					if errors.As(e, &pathError) {
						cancel(errors.New("could not save Minecraft resources; check free disk space and file permissions"))
					} else {
						cancel(errors.New("could not download or verify Minecraft resources; check the connection and try again"))
					}
					return
				}
			}
		})
	}
	workers.Wait()
	return context.Cause(ctx)
}
