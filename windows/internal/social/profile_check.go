package social

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
)

const MaxProfileRequest = 5700000

var comparisons = make(chan struct{}, 2)

func compareRun(fn func() (ModComparison, error)) (ModComparison, error) {
	select {
	case comparisons <- struct{}{}:
		defer func() { <-comparisons }()
	default:
		return ModComparison{}, errors.New("Two profile checks are in progress. Try again shortly.")
	}
	return fn()
}

// Local owner only. Never interpret a filename, URL or command from the caller.
func InspectLocalProfile(data []byte) (ModComparison, error) {
	var input struct {
		Profile string
		Archive []byte
	}
	invalid := errors.New("Select a Prism profile and an optional .mrpack file up to 4 MB.")
	if len(data) == 0 || len(data) > MaxProfileRequest || !bytes.HasPrefix(bytes.TrimSpace(data), []byte("{")) {
		return ModComparison{}, invalid
	}
	d := json.NewDecoder(bytes.NewReader(data))
	d.DisallowUnknownFields()
	if d.Decode(&input) != nil || d.Decode(new(any)) != io.EOF || len(input.Profile) > 256 || len(input.Archive) > 4<<20 {
		return ModComparison{}, invalid
	}
	return compareRun(func() (ModComparison, error) {
		if input.Archive != nil {
			if len(input.Archive) == 0 || input.Profile == "" {
				return ModComparison{}, invalid
			}
			return CompareArchive(input.Profile, input.Archive)
		}
		return ComparePrism(input.Profile)
	})
}

// Finish after releasing the community and host locks. Never send profile
// inventory or filenames to the hub, even as part of a subsequent refresh.
func (s Screen) FinishProfileCheck() (Screen, error) {
	if s.pendingComparison == nil {
		return s, nil
	}
	report, err := compareRun(s.pendingComparison)
	if err != nil {
		return Screen{}, err
	}
	return Screen{Comparison: &report}, nil
}
