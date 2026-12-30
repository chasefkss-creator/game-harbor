package launcher

import (
	"context"
	"encoding/json"
	"errors"
	"io/fs"
	"strings"
)

// AssetPlan counts the actual objects to provision. Some logical names
// reference the same object. Never treat those names as local file paths.
type AssetPlan struct {
	Objects int   `json:"objects"`
	Bytes   int64 `json:"bytes"`
}

func planAssets(ctx context.Context, cache string, metadata []byte) (AssetPlan, error) {
	var m struct{ AssetIndex download }
	if json.Unmarshal(metadata, &m) != nil {
		return AssetPlan{}, errors.New("invalid asset metadata")
	}
	a := m.AssetIndex
	raw, err := fetchAssetIndex(ctx, cache, a.URL, a.SHA1, a.Size)
	if err != nil {
		return AssetPlan{}, err
	}
	return countAssets(raw)
}

func countAssets(raw []byte) (AssetPlan, error) {
	var index struct {
		Objects map[string]struct {
			Hash string
			Size int64
		}
	}
	if json.Unmarshal(raw, &index) != nil || len(index.Objects) == 0 || len(index.Objects) > 100000 {
		return AssetPlan{}, errors.New("invalid Minecraft asset index")
	}
	sizes := map[string]int64{}
	var total int64
	for key, obj := range index.Objects {
		if len(key) > 1024 || !fs.ValidPath(key) || key == "." || strings.ContainsAny(key, "\\:\x00") || !objectID.MatchString(obj.Hash) || obj.Size < 0 || obj.Size > 256<<20 {
			return AssetPlan{}, errors.New("invalid Minecraft asset entry")
		}
		if previous, ok := sizes[obj.Hash]; ok {
			if previous != obj.Size {
				return AssetPlan{}, errors.New("conflicting asset lengths")
			}
			continue
		}
		sizes[obj.Hash] = obj.Size
		total += obj.Size
		if total > 8<<30 {
			return AssetPlan{}, errors.New("asset index exceeds the launcher size limit")
		}
	}
	return AssetPlan{Objects: len(sizes), Bytes: total}, nil
}
