package limits_test

import (
	"context"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"

	"github.com/k1-end/merge-pipeline/internal/platform/limits"
)

func TestProviderClientDoesNotFollowRedirects(t *testing.T) {
	var calls atomic.Int32
	destination := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		w.WriteHeader(http.StatusOK)
	}))
	defer destination.Close()
	origin := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, destination.URL, http.StatusTemporaryRedirect)
	}))
	defer origin.Close()
	client := limits.ProviderClient(nil)
	if client.Timeout != 2*time.Minute {
		t.Fatalf("unexpected provider timeout: %s", client.Timeout)
	}
	resp, err := client.Get(origin.URL)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusTemporaryRedirect || calls.Load() != 0 {
		t.Fatalf("provider redirect returned %d, destination calls: %d", resp.StatusCode, calls.Load())
	}
}

func TestOpenCodeContextHonorsParent(t *testing.T) {
	parent, cancelParent := context.WithTimeout(context.Background(), time.Minute)
	defer cancelParent()
	ctx, cancel := limits.OpenCodeContext(parent)
	defer cancel()
	want, _ := parent.Deadline()
	if got, ok := ctx.Deadline(); !ok || !got.Equal(want) {
		t.Fatalf("deadline = %v, want %v", got, want)
	}
	cancelParent()
	if ctx.Err() != context.Canceled {
		t.Fatalf("context error = %v, want cancellation", ctx.Err())
	}
	start := time.Now()
	standalone, cancelStandalone := limits.OpenCodeContext(context.Background())
	defer cancelStandalone()
	got, ok := standalone.Deadline()
	if !ok || got.Before(start.Add(10*time.Minute)) || got.After(time.Now().Add(10*time.Minute)) {
		t.Fatalf("unexpected OpenCode deadline: %v", got)
	}
}
