package contract_test

import (
	"encoding/json"
	"os"
	"regexp"
	"strings"
	"testing"
)

func TestParityMatrixReferencesFixturesAndOwners(t *testing.T) {
	data, err := os.ReadFile("fixtures.json")
	if err != nil {
		t.Fatal(err)
	}
	var fixtures map[string]map[string]json.RawMessage
	if err := json.Unmarshal(data, &fixtures); err != nil {
		t.Fatal(err)
	}
	contract, err := os.ReadFile("contract.md")
	if err != nil {
		t.Fatal(err)
	}
	key := regexp.MustCompile("`([a-z_]+)`")
	seen := make(map[string]bool)
	for line := range strings.SplitSeq(string(contract), "\n") {
		if !strings.HasPrefix(line, "| ") || strings.HasPrefix(line, "| ---") || strings.HasPrefix(line, "| Laravel") {
			continue
		}
		cols := strings.Split(strings.Trim(line, "|"), "|")
		if len(cols) != 4 || strings.TrimSpace(cols[3]) == "" {
			t.Fatalf("parity row has no test owner: %s", line)
		}
		refs := key.FindAllStringSubmatch(cols[2], -1)
		if len(refs) == 0 {
			t.Fatalf("parity row has no fixture: %s", line)
		}
		for _, ref := range refs {
			if len(fixtures[ref[1]]) == 0 {
				t.Errorf("empty or missing fixture %q", ref[1])
			}
			seen[ref[1]] = true
		}
	}
	for name := range fixtures {
		if !seen[name] {
			t.Errorf("fixture %q isn't covered by the parity matrix", name)
		}
	}
}
