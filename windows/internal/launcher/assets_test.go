package launcher

import (
	"strings"
	"testing"
)

func TestAssetPlan(t *testing.T) {
	raw := `{"objects":{"a/b":{"hash":"aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa","size":27},"c":{"hash":"aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa","size":27}}}`
	p, e := countAssets([]byte(raw))
	if e != nil || p.Bytes != 27 || p.Objects != 1 {
		t.Fatal(p, e)
	}
	for _, bad := range []string{"{}", strings.Replace(raw, "a/b", "../b", 1), strings.Replace(raw, "27", "28", 1), strings.ReplaceAll(raw, "27", "-1"), strings.Replace(raw, "aaaa", "xxx", 1)} {
		if _, err := countAssets([]byte(bad)); err == nil {
			t.Fatal(bad)
		}
	}
}
