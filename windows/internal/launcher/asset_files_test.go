package launcher

import (
	"crypto/sha1"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
)

type assetFixture struct {
	mu    sync.Mutex
	files map[string]string
	calls int
}

func (f *assetFixture) RoundTrip(r *http.Request) (*http.Response, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.calls++
	value, ok := f.files[r.URL.Path]
	if r.URL.Host != "resources.download.minecraft.net" || !ok {
		return nil, fmt.Errorf("unexpected request")
	}
	return &http.Response{StatusCode: 200, ContentLength: int64(len(value)), Body: io.NopCloser(strings.NewReader(value))}, nil
}
func TestAssetDownloadsResumeAndRepair(t *testing.T) {
	dir := t.TempDir()
	root, err := os.OpenRoot(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()
	body := "official resource"
	id := fmt.Sprintf("%x", sha1.Sum([]byte(body)))
	raw := []byte(fmt.Sprintf(`{"objects":{"a":{"hash":%q,"size":%d},"duplicate":{"hash":%q,"size":%d}}}`, id, len(body), id, len(body)))
	f := &assetFixture{files: map[string]string{"/" + id[:2] + "/" + id: body}}
	if err = downloadAssets(t.Context(), root, raw, f); err != nil {
		t.Fatal(err)
	}
	if err = downloadAssets(t.Context(), root, raw, f); err != nil || f.calls != 1 {
		t.Fatal("cache", err, f.calls)
	}
	path := filepath.Join(dir, "objects", id[:2], id)
	if err = os.WriteFile(path, []byte("bad"), 0600); err != nil {
		t.Fatal(err)
	}
	f.files["/"+id[:2]+"/"+id] = "bad"
	if downloadAssets(t.Context(), root, raw, f) == nil {
		t.Fatal("corrupt bytes accepted")
	}
	f.files["/"+id[:2]+"/"+id] = body
	if err = downloadAssets(t.Context(), root, raw, f); err != nil {
		t.Fatal("repair", err)
	}
	if b, err := os.ReadFile(path); err != nil || string(b) != body {
		t.Fatal("asset not restored")
	}
	for _, modified := range []string{strings.Replace(string(raw), `{"objects"`, `{"virtual":true,"objects"`, 1), `{"objects":{"bad":{"hash":"../../out","size":3}}}`} {
		if downloadAssets(t.Context(), root, []byte(modified), f) == nil {
			t.Fatal("invalid index")
		}
	}
}
func TestAssetFoldersRejectLinks(t *testing.T) {
	root, err := os.OpenRoot(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()
	outside := t.TempDir()
	if err = root.Symlink(outside, "objects"); err != nil {
		t.Skip("symlink unavailable")
	}
	id := "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
	raw := []byte(fmt.Sprintf(`{"objects":{"a":{"hash":%q,"size":3}}}`, id))
	f := &assetFixture{}
	if downloadAssets(t.Context(), root, raw, f) == nil || f.calls != 0 {
		t.Fatal("followed link")
	}
}
