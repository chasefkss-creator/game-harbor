package social

import (
	"os"
	"regexp"
	"strings"
	"testing"
)

// The page recognises invitation failures by their wording. Rewording a message
// in Go must not silently remove its advice.
func TestInviteAdviceMatchesMessages(t *testing.T) {
	_, table, found := strings.Cut(communityUI, "const inviteHelp=[")
	if !found {
		t.Fatal("no advice table")
	}
	table, _, found = strings.Cut(table, "];")
	if !found {
		t.Fatal("unfinished advice table")
	}
	var messages strings.Builder
	for _, file := range []string{"client.go", "network.go", "service.go"} {
		raw, e := os.ReadFile(file)
		if e != nil {
			t.Fatal(e)
		}
		messages.Write(raw)
	}
	keys := regexp.MustCompile(`(?m)^\s*\['([^']+)',`).FindAllStringSubmatch(table, -1)
	if len(keys) != 10 {
		t.Fatal("advice entries", len(keys))
	}
	for _, key := range keys {
		if !regexp.MustCompile(`errors\.New\("[^"]*` + regexp.QuoteMeta(key[1])).MatchString(messages.String()) {
			t.Error("no message contains", key[1])
		}
	}
	for _, e := range []error{errUnreachable, errIdentity, denied} {
		matched := false
		for _, key := range keys {
			matched = matched || strings.Contains(e.Error(), key[1])
		}
		if !matched {
			t.Error("no advice for", e)
		}
	}
}
