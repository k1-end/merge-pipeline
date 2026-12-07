package reviews

import (
	"testing"

	"github.com/k1-end/merge-pipeline/internal/gitremote"
)

func TestCommentAnchorUsesCompleteHunks(t *testing.T) {
	changes := []gitremote.Change{
		{Path: "truncated.go", OldPath: "truncated.go", Diff: "@@ -8,2 +9,2 @@\n context\n-missing-addition"},
		{Path: "new.go", OldPath: "old.go", Diff: "@@ -20,2 +30,2 @@ function\n-deleted\n+inserted\n context\n\\ No newline at end of file"},
	}
	for _, want := range []struct {
		file, side             string
		line, oldLine, newLine int
		fallback               bool
	}{
		{"old.go", "old", 20, 20, 0, false},
		{"new.go", "new", 30, 0, 30, false},
		{"new.go", "old", 21, 21, 31, false},
		{"new.go", "new", 0, 0, 30, true},
		{"truncated.go", "new", 9, 0, 30, true},
	} {
		got, ok := findAnchor(changes, want.file, want.line, want.side)
		if !ok || got.NewPath != "new.go" || got.OldPath != "old.go" || got.Side != want.side || got.OldLine != want.oldLine || got.NewLine != want.newLine || got.Fallback != want.fallback {
			t.Errorf("anchor for %s:%d %s = %+v (%t)", want.file, want.line, want.side, got, ok)
		}
	}
	if _, ok := findAnchor(changes[:1], "truncated.go", 9, "new"); ok {
		t.Fatal("incomplete hunk provided an anchor")
	}
}
