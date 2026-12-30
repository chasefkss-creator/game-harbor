package launcher

import (
	"context"
	"crypto/sha1"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

type libraryFixture struct {
	requests int
	contents string
}

func (f *libraryFixture) RoundTrip(r *http.Request) (*http.Response, error) {
	f.requests++
	return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(f.contents)), ContentLength: int64(len(f.contents))}, nil
}

func TestInterruptedLibraryDownload(t *testing.T) {
	dir := t.TempDir()
	files := []LibraryFile{}
	for _, body := range []string{"one", "two"} {
		path := body + ".jar"
		files = append(files, LibraryFile{Path: path, URL: "https://libraries.minecraft.net/" + path, SHA1: fmt.Sprintf("%x", sha1.Sum([]byte(body))), Size: 3})
	}
	f := &libraryFixture{contents: "one"}
	if provisionLibraries(t.Context(), dir, files, f) == nil || f.requests != 2 {
		t.Fatal("accepted wrong contents")
	}
	paths, err := os.ReadDir(dir)
	if err != nil || len(paths) != 1 || paths[0].Name() != files[0].SHA1+".jar" {
		t.Fatal("expected only the first file")
	}
	f.contents = "two"
	if err := provisionLibraries(t.Context(), dir, files, f); err != nil || f.requests != 3 {
		t.Fatal("resume", err, f.requests)
	}
	if err := os.WriteFile(filepath.Join(dir, files[0].SHA1+".jar"), []byte("bad"), 0600); err != nil {
		t.Fatal(err)
	}
	f.contents = "one"
	if err := provisionLibraries(t.Context(), dir, files, f); err != nil || f.requests != 4 {
		t.Fatal("repair", err, f.requests)
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if provisionLibraries(ctx, dir, files, f) == nil || f.requests != 4 {
		t.Fatal("ignored cancellation")
	}
}
