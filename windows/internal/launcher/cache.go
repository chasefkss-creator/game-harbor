package launcher

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha1"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
)

func openCache(dir string) (*os.Root, error) {
	if err := os.MkdirAll(dir, 0700); err != nil {
		return nil, err
	}
	info, err := os.Lstat(dir)
	if err != nil {
		return nil, err
	}
	if !info.IsDir() {
		return nil, errors.New("launcher cache must be a directory, not a link")
	}
	return os.OpenRoot(dir)
}

func openDownload(ctx context.Context, client *http.Client, url string, limit int64) (io.ReadCloser, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return nil, err
	}
	resp, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	if resp.StatusCode != http.StatusOK || resp.ContentLength > limit {
		resp.Body.Close()
		return nil, fmt.Errorf("unexpected Mojang response (HTTP %d, length %d)", resp.StatusCode, resp.ContentLength)
	}
	return resp.Body, nil
}

// Mojang's manifest uses SHA-1 object IDs. Recheck cached bytes against the
// fresh manifest, including the bytes we pass on to the metadata parser.
func (d download) verify(input io.Reader, output io.Writer, limit int64) error {
	h := sha1.New()
	n, err := io.Copy(io.MultiWriter(output, h), io.LimitReader(input, limit+1))
	if err != nil {
		return err
	}
	if n > limit || (d.Size != 0 && n != d.Size) || hex.EncodeToString(h.Sum(nil)) != d.SHA1 {
		return errors.New("file does not match Mojang's published size or checksum")
	}
	return nil
}

func cacheDownload(ctx context.Context, client *http.Client, root *os.Root, name string, d download, metadata *bytes.Buffer) error {
	limit := d.Size
	if limit == 0 {
		limit = maxJSON
	}
	var sink io.Writer = io.Discard
	if metadata != nil {
		sink = metadata
	}
	info, err := root.Lstat(name)
	if err == nil {
		if !info.Mode().IsRegular() {
			return errors.New("expected a regular launcher cache file")
		}
		f, err := root.Open(name)
		if err != nil {
			return err
		}
		err = d.verify(f, sink, limit)
		f.Close()
		if err == nil {
			return nil
		}
		if metadata != nil {
			metadata.Reset()
		}
	} else if !os.IsNotExist(err) {
		return err
	}

	body, err := openDownload(ctx, client, d.URL, limit)
	if err != nil {
		return err
	}
	defer body.Close()
	tmp := "." + rand.Text() + ".part"
	f, err := root.OpenFile(tmp, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err != nil {
		return err
	}
	defer root.Remove(tmp)
	err = d.verify(body, io.MultiWriter(f, sink), limit)
	if err == nil {
		err = f.Sync()
	}
	if err = errors.Join(err, f.Close()); err != nil {
		return err
	}
	return root.Rename(tmp, name)
}
