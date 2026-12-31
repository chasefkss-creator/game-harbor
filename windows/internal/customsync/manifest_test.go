package customsync

import (
	"encoding/base64"
	"fmt"
	"strings"
	"testing"

	"gameharbor.local/pack-helper/packcheck"
)

func TestManifestBoundsAndPin(t *testing.T) {
	entries := make([]packcheck.Entry, 500)
	for i := range entries {
		entries[i].Hashes.SHA512 = fmt.Sprintf("%0128x", i)
		entries[i].Hashes.SHA1 = fmt.Sprintf("%040x", i)
		entries[i].Size = 1
	}
	full := encode(entries)
	digest, err := Digest("1.21.1", "0.16.14", full)
	if err != nil || len(digest) != 128 {
		t.Fatal(err)
	}
	other, _ := Digest("1.21.1", "0.16.13", full)
	if other == digest {
		t.Fatal("not bound to loader")
	}
	if _, err := Review(t.Context(), nil, "1.21.1", "0.16.13", full, digest); err == nil {
		t.Fatal("accepted wrong version")
	}
	dup := encode([]packcheck.Entry{entries[0], entries[0]})
	entries[0].Size = 257 << 20
	for _, bad := range []string{"", full + "A", full[:len(full)-1], "\n" + full, dup, strings.Repeat("A", MaxManifest+2), encode(entries[:1]), base64.RawStdEncoding.EncodeToString(make([]byte, recordSize))} {
		if _, e := Digest("1.21.1", "0.16.14", bad); e == nil {
			t.Fatal("accepted invalid manifest", len(bad))
		}
	}
}
