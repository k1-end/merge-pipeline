//go:build integration

package integration_test

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"encoding/pem"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/k1-end/merge-pipeline/internal/gitcatalog"
	"github.com/k1-end/merge-pipeline/internal/gitremote"
	"github.com/k1-end/merge-pipeline/internal/platform/database"
	"github.com/k1-end/merge-pipeline/internal/platform/database/dbsql"
	"github.com/k1-end/merge-pipeline/internal/platform/jobs"
	"github.com/k1-end/merge-pipeline/internal/platform/secrets"
	"github.com/k1-end/merge-pipeline/internal/platform/web"
	"github.com/k1-end/merge-pipeline/internal/staff"
	"github.com/riverqueue/river"
	"github.com/riverqueue/river/rivertype"
)

func TestGitCatalogStaffSetupAndDiscovery(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
	defer cancel()
	pool := newDatabase(t, ctx)
	if err := database.Migrate(ctx, pool); err != nil {
		t.Fatal(err)
	}
	const token, webhookSecret = "fixture-git-token", "fixture-webhook-secret"
	var discoveryCalls atomic.Int32
	upstream := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer "+token {
			t.Error("fake GitLab did not receive the expected token")
			http.Error(w, "missing token", http.StatusUnauthorized)
			return
		}
		switch r.URL.Path {
		case "/self-hosted/api/v4/user":
			io.WriteString(w, `{"id":5}`)
		case "/self-hosted/api/v4/projects":
			discoveryCalls.Add(1)
			io.WriteString(w, `[{"id":823,"name":"Discovered","path_with_namespace":"team/service","default_branch":"trunk"}]`)
		default:
			t.Error("unexpected credentialed destination")
			http.NotFound(w, r)
		}
	}))
	defer upstream.Close()
	trustGitFixture(t, upstream)
	var logs logBuffer
	logger := slog.New(slog.NewTextHandler(&logs, nil))
	box, err := secrets.New(base64.StdEncoding.EncodeToString(make([]byte, 32)))
	if err != nil {
		t.Fatal(err)
	}
	transport, err := gitremote.NewTransport(upstream.URL + "=127.0.0.1/32")
	if err != nil {
		t.Fatal(err)
	}
	catalog := gitcatalog.New(pool, box, transport)
	router := web.NewRouter(database.Readiness(pool))
	auth := staff.New(pool, true, logger)
	if err := auth.Create(ctx, "staff@example.com", "Staff", []byte("fixture-password-long-enough")); err != nil {
		t.Fatal(err)
	}
	queue, err := jobs.NewClient(pool, nil, logger)
	if err != nil {
		t.Fatal(err)
	}
	catalog.Register(auth.Register(router), queue)
	request := func(method, path, body, csrf string, code int, cookies ...*http.Cookie) *httptest.ResponseRecorder {
		t.Helper()
		r := httptest.NewRequestWithContext(ctx, method, "/api/v1"+path, strings.NewReader(body))
		r.Header.Set("Content-Type", "application/json")
		r.Header.Set("X-CSRF-Token", csrf)
		for _, cookie := range cookies {
			r.AddCookie(cookie)
		}
		w := httptest.NewRecorder()
		router.ServeHTTP(w, r)
		if w.Code != code {
			t.Fatalf("%s %s = %d, want %d: %s", method, path, w.Code, code, w.Body)
		}
		if strings.Contains(w.Body.String(), token) || strings.Contains(w.Body.String(), webhookSecret) {
			t.Fatalf("%s %s leaked a credential", method, path)
		}
		return w
	}
	request("GET", "/sources", "", "", http.StatusUnauthorized)
	bootstrap := request("GET", "/auth/csrf", "", "", http.StatusOK)
	login := request("POST", "/session", `{"email":"staff@example.com","password":"fixture-password-long-enough"}`,
		jsonString(t, bootstrap, "csrf_token"), http.StatusOK, bootstrap.Result().Cookies()...)
	cookies := login.Result().Cookies()
	csrf := jsonString(t, login, "csrf_token")
	staffRequest := func(method, path, body string, code int) *httptest.ResponseRecorder {
		t.Helper()
		return request(method, path, body, csrf, code, cookies...)
	}
	request("POST", "/sources", `{}`, "", http.StatusForbidden, cookies...)
	if _, err := pool.Exec(ctx, "UPDATE app_user SET is_staff = false"); err != nil {
		t.Fatal(err)
	}
	staffRequest("GET", "/projects", "", http.StatusForbidden)
	if _, err := pool.Exec(ctx, "UPDATE app_user SET is_staff = true"); err != nil {
		t.Fatal(err)
	}
	staffRequest("GET", "/sources?per_page=101", "", http.StatusUnprocessableEntity)
	staffRequest("POST", "/sources", `{"name":"Invalid","source_type":"gitlab","base_url":"http://example.com"}`, http.StatusUnprocessableEntity)
	sourceInput := fmt.Sprintf(`{"name":"Team GitLab","source_type":"gitlab","base_url":%q,"access_token":%q,"webhook_secret":%q}`,
		upstream.URL+"/self-hosted/api/v4/", token, webhookSecret)
	created := staffRequest("POST", "/sources", sourceInput, http.StatusCreated)
	sourceID := jsonString(t, created, "id")
	sourcePath := "/sources/" + sourceID
	assertJSONFields(t, created, `"sync_enabled":true`, `"has_access_token":true`, `"has_webhook_secret":true`, `"webhook_path":"/webhooks/gitlab/`+sourceID+`/"`)
	staffRequest("GET", sourcePath, "", http.StatusOK)
	assertJSONFields(t, staffRequest("GET", "/sources?per_page=1", "", http.StatusOK), `"total":1`, `"size":1`)
	staffRequest("POST", sourcePath+"/test", "", http.StatusOK)
	id, err := strconv.ParseInt(sourceID, 10, 64)
	if err != nil {
		t.Fatal(err)
	}
	stored, err := dbsql.New(pool).GetGitSource(ctx, id)
	if err != nil || len(stored.AccessToken) <= len(token) || len(stored.WebhookSecret) <= len(webhookSecret) ||
		strings.Contains(string(stored.AccessToken), token) || strings.Contains(string(stored.WebhookSecret), webhookSecret) {
		t.Fatal("catalog did not store encrypted credentials")
	}
	// Rebind a source without projects. Its old credentials and queued job must
	// become unusable without sending to either the old or the new endpoint.
	staffRequest("POST", "/sources", sourceInput, http.StatusConflict)
	standby := staffRequest("POST", "/sources", strings.Replace(sourceInput, "Team GitLab", "Standby GitLab", 1), http.StatusCreated)
	standbyPath := "/sources/" + jsonString(t, standby, "id")
	stale := staffRequest("POST", standbyPath+"/discover", "", http.StatusAccepted)
	changed := staffRequest("PATCH", standbyPath, `{"base_url":"https://unrelated.example/api/v4"}`, http.StatusOK)
	assertJSONFields(t, changed, `"has_access_token":false`, `"has_webhook_secret":false`)
	staffRequest("POST", standbyPath+"/test", "", http.StatusBadGateway)
	projectBody := fmt.Sprintf(`{"source_id":%q,"external_id":"823","name":"Manual","full_name":"team/service","clone_url":"https://gitlab.example/team/service.git"}`, sourceID)
	project := staffRequest("POST", "/projects", projectBody, http.StatusCreated)
	assertJSONFields(t, project, `"auto_review_enabled":false`, `"auto_post_comments_enabled":false`, `"ai_provider_id":null`)
	projectPath := "/projects/" + jsonString(t, project, "id")
	staffRequest("POST", "/projects", projectBody, http.StatusConflict)
	staffRequest("PATCH", projectPath, `{"external_id":"824"}`, http.StatusUnprocessableEntity)
	staffRequest("PATCH", projectPath, `{"is_active":false,"auto_review_enabled":true,"review_on_draft":true}`, http.StatusOK)
	staffRequest("PATCH", sourcePath, `{"base_url":"https://unrelated.example/api/v4"}`, http.StatusConflict)
	assertJSONFields(t, staffRequest("PATCH", sourcePath, `{"sync_enabled":false}`, http.StatusOK), `"has_access_token":true`)
	workers := jobs.NewWorkers()
	catalog.RegisterWorkers(workers, nil)
	worker, err := jobs.NewClient(pool, workers, logger)
	if err != nil {
		t.Fatal(err)
	}
	events, unsubscribe := worker.Subscribe(river.EventKindJobCompleted, river.EventKindJobCancelled, river.EventKindJobFailed)
	defer unsubscribe()
	if err := worker.Start(ctx); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		stop, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		if err := worker.Stop(stop); err != nil {
			t.Errorf("stop discovery worker: %v", err)
		}
	})
	waitForJob := func(accepted *httptest.ResponseRecorder, want rivertype.JobState) {
		t.Helper()
		jobID := jsonString(t, accepted, "job_id")
		select {
		case event := <-events:
			if strconv.FormatInt(event.Job.ID, 10) != jobID || event.Job.State != want {
				t.Fatalf("unexpected discovery job %d: %s, want %s (%s): %v", event.Job.ID, event.Job.State, want, jobID, event.Job.Errors)
			}
			if strings.Contains(string(event.Job.EncodedArgs), token) || strings.Contains(string(event.Job.EncodedArgs), webhookSecret) {
				t.Fatal("River job arguments included a credential")
			}
		case <-ctx.Done():
			t.Fatalf("discovery job %s timed out: %v", jobID, ctx.Err())
		}
	}
	waitForJob(stale, rivertype.JobStateCancelled)
	for range 2 {
		waitForJob(staffRequest("POST", sourcePath+"/discover", "", http.StatusAccepted), rivertype.JobStateCompleted)
	}
	view := staffRequest("GET", projectPath, "", http.StatusOK)
	assertJSONFields(t, view, `"name":"Discovered"`, `"default_branch":"trunk"`, `"is_active":false`, `"auto_review_enabled":true`, `"review_on_draft":true`, `"clone_url":"https://gitlab.example/team/service.git"`)
	assertJSONFields(t, staffRequest("GET", "/projects", "", http.StatusOK), `"total":1`)
	if discoveryCalls.Load() != 2 || strings.Contains(logs.String(), token) || strings.Contains(logs.String(), webhookSecret) {
		t.Fatal("unexpected discovery calls or credential exposure")
	}
}

// httptest TLS servers in this package share the same fixture certificate.
// Use the normal system trust path rather than bypassing TLS verification.
func trustGitFixture(t *testing.T, upstream *httptest.Server) {
	t.Helper()
	ca := filepath.Join(t.TempDir(), "fixture-ca.pem")
	cert := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: upstream.Certificate().Raw})
	if err := os.WriteFile(ca, cert, 0600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("SSL_CERT_FILE", ca)
}

func jsonString(t *testing.T, response *httptest.ResponseRecorder, key string) string {
	t.Helper()
	var body map[string]json.RawMessage
	if err := json.Unmarshal(response.Body.Bytes(), &body); err != nil {
		t.Fatal(err)
	}
	var value string
	if err := json.Unmarshal(body[key], &value); err != nil || value == "" {
		t.Fatalf("missing string field %s", key)
	}
	return value
}

func assertJSONFields(t *testing.T, response *httptest.ResponseRecorder, snippets ...string) {
	t.Helper()
	for _, snippet := range snippets {
		if !strings.Contains(response.Body.String(), snippet) {
			t.Fatalf("expected %s in response %s", snippet, response.Body)
		}
	}
}
