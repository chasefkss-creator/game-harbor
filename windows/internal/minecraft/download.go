package minecraft

import (
	"context"
	"crypto/sha1"
	"crypto/sha256"
	"crypto/sha512"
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
	if len(a.digest) == 128 {
		return sha512.New()
	}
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
	return prepareArtifactFile(ctx, dir, "server.jar", "Mojang", expected, client)
}

func prepareArtifactFile(ctx context.Context, dir, name, provider string, expected artifact, client *http.Client) error {
	destination := filepath.Join(dir, name)
	if checkFile(destination, expected) {
		return nil
	}
	if info, err := os.Lstat(destination); err == nil && !info.Mode().IsRegular() {
		return fmt.Errorf("The cached download needs attention. Keep %s as a regular file.", name)
	}
	request, err := http.NewRequestWithContext(ctx, "GET", expected.url, nil)
	if err != nil {
		return err
	}
	response, err := client.Do(request)
	if err != nil {
		return downloadFailure(err, "Couldn’t download from "+provider+". Check your connection and try again.")
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK || response.ContentLength >= 0 && response.ContentLength != expected.size {
		return fmt.Errorf("%s did not return the expected download.", provider)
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
		return fmt.Errorf("The %s download was interrupted. Check your connection and retry.", provider)
	}
	if n != expected.size || hex.EncodeToString(hash.Sum(nil)) != expected.digest {
		out.Close()
		return fmt.Errorf("The file did not match the verified %s download.", provider)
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
