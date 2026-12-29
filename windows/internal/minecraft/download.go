package minecraft

import (
	"context"
	"crypto/sha1"
	"crypto/sha256"
	"crypto/x509"
	"encoding/hex"
	"errors"
	"fmt"
	"hash"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"time"
)

const Version = "1.21.4"

func (r Release) server() artifact {
	digest := r.SHA256
	if digest == "" {
		digest = r.Object
	}
	return artifact{url: "https://piston-data.mojang.com/v1/objects/" + r.Object + "/server.jar", digest: digest, size: r.Size}
}

func (a artifact) hash() hash.Hash {
	if len(a.digest) == 40 {
		return sha1.New()
	} // Mojang's published object identifier
	return sha256.New()
}

type artifact struct {
	url, digest string
	size        int64
}

var downloader = &http.Client{
	Timeout: 30 * time.Minute,
	CheckRedirect: func(_ *http.Request, _ []*http.Request) error {
		return errors.New("unexpected server download redirect")
	},
}

func downloadFailure(err error, fallback string) error {
	var invalid x509.CertificateInvalidError
	if errors.As(err, &invalid) && invalid.Reason == x509.Expired {
		return errors.New("The download certificate is outside its valid dates. Check Settings → Time & language → Date & time and sync your clock. If the time is correct, try again later.")
	}
	return errors.New(fallback)
}

func checkFile(file string, expected artifact) bool {
	info, err := os.Lstat(file)
	if err != nil || !info.Mode().IsRegular() || info.Size() != expected.size {
		return false
	}
	input, err := os.Open(file)
	if err != nil {
		return false
	}
	defer input.Close()
	hash := expected.hash()
	n, err := io.Copy(hash, io.LimitReader(input, expected.size+1))
	return err == nil && n == expected.size && hex.EncodeToString(hash.Sum(nil)) == expected.digest
}

func prepareJar(ctx context.Context, dir string, expected artifact, client *http.Client) error {
	destination := filepath.Join(dir, "server.jar")
	if checkFile(destination, expected) {
		return nil
	}
	if info, err := os.Lstat(destination); err == nil && !info.Mode().IsRegular() {
		return errors.New("The cached server file needs attention. Keep server.jar as a regular file.")
	}
	request, err := http.NewRequestWithContext(ctx, "GET", expected.url, nil)
	if err != nil {
		return err
	}
	response, err := client.Do(request)
	if err != nil {
		return downloadFailure(err, "Couldn’t download the server from Mojang. Check your connection and try again.")
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK || response.ContentLength >= 0 && response.ContentLength != expected.size {
		return errors.New("Mojang did not return the expected server download.")
	}
	out, err := os.CreateTemp(dir, ".server-*.part")
	if err != nil {
		return err
	}
	defer os.Remove(out.Name())
	hash := expected.hash()
	n, err := io.Copy(io.MultiWriter(out, hash), io.LimitReader(response.Body, expected.size+1))
	if err != nil || n < expected.size {
		out.Close()
		return errors.New("The Mojang download was interrupted. Check your connection and retry.")
	}
	if n != expected.size || hex.EncodeToString(hash.Sum(nil)) != expected.digest {
		out.Close()
		return errors.New("The server file did not match Mojang’s verified download.")
	}
	syncErr := out.Sync()
	closeErr := out.Close()
	if syncErr != nil {
		return syncErr
	}
	if closeErr != nil {
		return closeErr
	}
	if err := os.Rename(out.Name(), destination); err != nil {
		return fmt.Errorf("couldn’t store the verified server file: %w", err)
	}
	return nil
}

func writeText(dir, name, text string) error {
	out, err := os.CreateTemp(dir, ".settings-*")
	if err != nil {
		return err
	}
	defer os.Remove(out.Name())
	_, err = io.WriteString(out, text)
	if err == nil {
		err = out.Sync()
	}
	closeErr := out.Close()
	if err != nil {
		return err
	}
	if closeErr != nil {
		return closeErr
	}
	return os.Rename(out.Name(), filepath.Join(dir, name))
}
