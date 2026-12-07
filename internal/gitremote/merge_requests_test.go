package gitremote

import (
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
)

func TestGitHubSnapshotRejectsMovingOrIncompleteDiff(t *testing.T) {
	for _, scenario := range []string{"stable", "moving", "incomplete", "truncated patch"} {
		t.Run(scenario, func(t *testing.T) {
			var observations atomic.Int32
			const path = "/repos/team/service/pulls/9"
			server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				switch r.URL.Path {
				case path:
					head := strings.Repeat("a", 40)
					if observations.Add(1) > 1 && scenario == "moving" {
						head = strings.Repeat("b", 40)
					}
					fmt.Fprintf(w, `{"id":321,"number":9,"title":"Draft","state":"open","draft":true,"changed_files":1,
						"created_at":"2026-05-01T09:00:00Z","updated_at":"2026-05-01T09:01:00Z",
						"head":{"sha":%q,"ref":"topic"},"base":{"sha":%q,"ref":"main","repo":{"id":823}}}`, head, strings.Repeat("c", 40))
				case path + "/files":
					files := `[{"filename":"new.go","previous_filename":"old.go","status":"renamed","patch":"@@ -1 +1 @@\n-old\n+new"}]`
					if scenario == "incomplete" {
						files = "[]"
					}
					if scenario == "truncated patch" {
						files = `[{"filename":"new.go","status":"modified","additions":2,"deletions":1,"patch":"@@ -1 +1,2 @@\n-old\n+new"}]`
					}
					io.WriteString(w, files)
				default:
					http.NotFound(w, r)
				}
			}))
			defer server.Close()
			got, err := fixtureClient(t, "github", server, "").MergeRequestSnapshot(t.Context(), 823, "team/service", 9)
			if scenario != "stable" {
				var failure *Failure
				if !errors.As(err, &failure) || failure.Retryable != (scenario != "truncated patch") || got.Request.ID != 0 || len(got.Changes) != 0 {
					t.Fatalf("returned a snapshot from an incomplete or moving diff: %+v, %v", got, err)
				}
				return
			}
			if err != nil || got.Request.State != "draft" || got.Refs.Head != strings.Repeat("a", 40) || len(got.Changes) != 1 ||
				got.Changes[0].Kind != "renamed" || got.Changes[0].OldPath != "old.go" {
				t.Fatalf("unexpected stable snapshot: %+v, %v", got, err)
			}
		})
	}
}
