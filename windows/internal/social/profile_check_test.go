package social

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestProfileCheckRequestBoundaries(t *testing.T) {
	dir := comparisonHome(t)
	fixture829(t, dir, "Local profile", "1.20.1", "net.minecraftforge", "47.2.17", "")
	for _, req := range []string{
		"null", "[]",
		"{\"Profile\":\"../../escape\"}", "{\"Profile\":\"\",\"Archive\":\"!\"}",
		"{\"Profile\":\"\",\"url\":\"unsafe\"}", "{\"Profile\":\"\"}{}",
		"{\"Profile\":\"\",\"Archive\":\"\"}", strings.Repeat(" ", MaxProfileRequest) + "{}",
	} {
		if _, err := InspectLocalProfile([]byte(req)); err == nil {
			t.Fatal("accepted invalid input", len(req))
		}
	}
	list, err := InspectLocalProfile([]byte("{\"Profile\":\"\"}"))
	if err != nil || len(list.Profiles) != 1 || list.State != "choose" {
		t.Fatal(err, list)
	}
	id := list.Profiles[0].ID
	req, err := json.Marshal(map[string]string{"Profile": id})
	if err != nil {
		t.Fatal(err)
	}
	r, err := InspectLocalProfile(req)
	if err != nil || r.Selected.Loader != "forge" || r.Selected.Version != "1.20.1" || r.State == "match" {
		t.Fatal(err, r)
	}
}

func TestProfileComparisonRepliesAreLocal(t *testing.T) {
	a := Screen{Connection: "backup"}
	a.Alerts = 5
	a.pendingComparison = func() (ModComparison, error) { return ModComparison{State: "unknown", Note: "private test file"}, nil }
	body, err := json.Marshal(a)
	if err != nil || strings.Contains(string(body), "private test file") {
		t.Fatal(err)
	}
	out, err := a.FinishProfileCheck()
	if err != nil || out.Comparison == nil || out.Comparison.Note != "private test file" || out.Alerts != 0 || out.Connection != "" || out.pendingComparison != nil {
		t.Fatal(err, out)
	}
}
