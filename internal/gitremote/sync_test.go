package gitremote

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"slices"
	"testing"
	"time"
)

func TestUpdatedListingRecoversRequestMovedToAnEarlierPage(t *testing.T) {
	const beforeUpdate = "2026-05-01T09:30:00Z"
	const afterUpdate = "2026-05-01T09:40:00Z"
	type item struct {
		Number  int64  `json:"number"`
		Updated string `json:"updated_at"`
	}
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var page []item
		switch r.URL.Query().Get("page") {
		case "1":
			for id := int64(1); id <= pageSize; id++ {
				page = append(page, item{Number: id, Updated: beforeUpdate})
			}
		case "2":
			// #101 moved to the front after page one was returned. The
			// former last row on page one moves to page two in its place.
			page = []item{{Number: pageSize, Updated: beforeUpdate}, {Number: 102, Updated: beforeUpdate}}
		default:
			t.Error("unexpected extra page")
		}
		json.NewEncoder(w).Encode(page)
	}))
	defer server.Close()
	client := fixtureClient(t, "github", server, "")
	var seen []int64
	for summary, err := range client.Requests(t.Context(), 1, "team/service", time.Date(2026, 5, 1, 9, 0, 0, 0, time.UTC)) {
		if err != nil {
			t.Fatal(err)
		}
		seen = append(seen, summary.IID)
	}
	if slices.Contains(seen, 101) || !slices.Contains(seen, 102) {
		t.Fatalf("unexpected first poll: %v", seen)
	}
	catchup := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		json.NewEncoder(w).Encode([]item{{Number: 101, Updated: afterUpdate}, {Number: 102, Updated: beforeUpdate}})
	}))
	defer catchup.Close()
	seen = nil
	for summary, err := range fixtureClient(t, "github", catchup, "").Requests(t.Context(), 1, "team/service", time.Date(2026, 5, 1, 9, 39, 0, 0, time.UTC)) {
		if err != nil {
			t.Fatal(err)
		}
		seen = append(seen, summary.IID)
	}
	if !slices.Equal(seen, []int64{101}) {
		t.Fatalf("missing moved request in catch-up poll: %v", seen)
	}
}
