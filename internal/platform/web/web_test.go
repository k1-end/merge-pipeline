package web_test

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/k1-end/merge-pipeline/internal/platform/web"
)

func TestHealthAndUnknownRoutes(t *testing.T) {
	tests := []struct {
		method, path string
		unavailable  bool
		wantStatus   int
		wantBody     string
		checks       int
	}{
		{http.MethodGet, "/health/live", true, 200, `"status":"ok"`, 0},
		{http.MethodGet, "/health/ready", false, 200, `"status":"ok"`, 1},
		{http.MethodGet, "/health/ready", true, 503, `"code":"not_ready"`, 1},
		{http.MethodGet, "/api/v1/not-found", false, 404, `"code":"not_found"`, 0},
		{http.MethodPost, "/webhooks/github/1/", false, 404, `"code":"not_found"`, 0},
		{http.MethodGet, "/assets/missing.js", false, 404, `"code":"not_found"`, 0},
		{http.MethodPost, "/health/ready", false, 405, `"code":"method_not_allowed"`, 0},
		{http.MethodGet, "/health/ready/", false, 404, `"code":"not_found"`, 0},
	}
	for _, tt := range tests {
		t.Run(tt.method+" "+tt.path+" "+tt.wantBody, func(t *testing.T) {
			checks := 0
			router := web.NewRouter(func(ctx context.Context) error {
				checks++
				if _, ok := ctx.Deadline(); !ok {
					t.Error("readiness has no deadline")
				}
				if tt.unavailable {
					return errors.New("private database error")
				}
				return nil
			})
			w := httptest.NewRecorder()
			router.ServeHTTP(w, httptest.NewRequest(tt.method, tt.path, nil))
			if w.Code != tt.wantStatus || !strings.Contains(w.Body.String(), tt.wantBody) {
				t.Errorf("response = %d %s, want %d containing %s", w.Code, w.Body, tt.wantStatus, tt.wantBody)
			}
			if !strings.HasPrefix(w.Header().Get("Content-Type"), "application/json") {
				t.Errorf("content type = %q, want JSON", w.Header().Get("Content-Type"))
			}
			if strings.Contains(w.Body.String(), "private database error") || checks != tt.checks {
				t.Errorf("response = %s and %d readiness calls, want safe body and %d calls", w.Body, checks, tt.checks)
			}
		})
	}
}
