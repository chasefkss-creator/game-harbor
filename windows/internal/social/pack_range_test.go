package social

import (
	"io"
	"net/http"
	"os"
	"strings"
	"testing"
)

func TestPackResumesShortTransfer(t *testing.T) {
	for _, mode := range []string{"resume", "ignored", "wrong-range", "corrupt", "refused", "permanent"} {
		t.Run(mode, func(t *testing.T) {
			entry := installFixture(t, "").Files[0]
			dir, err := os.OpenRoot(t.TempDir())
			if err != nil {
				t.Fatal(err)
			}
			defer dir.Close()
			attempts := 0
			client := &http.Client{Transport: packTestSource(func(r *http.Request) *http.Response {
				attempts++
				code, part := 200, "demo"
				header := http.Header{}
				switch attempts {
				case 1:
					part = "de"
				case 2:
					if r.Header.Get("Range") != "bytes=2-" {
						t.Error("retry did not request the remaining bytes")
					}
					code, part = 206, "mo"
					header.Set("Content-Range", "bytes 2-3/4")
					switch mode {
					case "ignored":
						code, part = 200, "demo"
						header.Del("Content-Range")
					case "wrong-range":
						header.Set("Content-Range", "bytes 0-1/4")
					case "corrupt":
						part = "xx"
					case "refused":
						code = 416
					case "permanent":
						code = 403
					}
				case 3:
					if r.Header.Get("Range") != "" {
						t.Error("must restart after bad range or bad checksum")
					}
				}
				return &http.Response{StatusCode: code, Header: header, ContentLength: -1, Body: io.NopCloser(strings.NewReader(part))}
			})}
			err = stagePackFile(t.Context(), client, dir, dir, nil, "file.jar", &entry, nil)
			if mode == "permanent" {
				if err == nil || attempts != 2 {
					t.Fatal("retried permanent refusal", err, attempts)
				}
				return
			}
			data, e := dir.ReadFile("file.jar")
			want := 3
			if mode == "resume" || mode == "ignored" {
				want = 2
			}
			if err != nil || e != nil || attempts != want || string(data) != "demo" {
				t.Fatal(err, e, attempts, string(data))
			}
		})
	}
}
