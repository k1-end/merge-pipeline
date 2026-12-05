//go:build integration

package integration_test

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/k1-end/merge-pipeline/internal/platform/database"
	"github.com/k1-end/merge-pipeline/internal/platform/jobs"
	"github.com/k1-end/merge-pipeline/internal/platform/web"
	"github.com/k1-end/merge-pipeline/internal/queueui"
	"github.com/k1-end/merge-pipeline/internal/staff"
	"github.com/riverqueue/river/rivertype"
)

func TestStaffSessionsAndReadOnlyRiverUI(t *testing.T) {
	var fixtures struct {
		Login struct {
			Request struct {
				Method string
				Path   string
				JSON   json.RawMessage
			}
			Response struct {
				Status int
				Cookie string
				JSON   struct{ User staff.User }
			}
		}
	}
	data, err := os.ReadFile("../../../docs/api/v1/fixtures.json")
	if err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(data, &fixtures); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
	defer cancel()
	pool := newDatabase(t, ctx)
	if err := database.Migrate(ctx, pool); err != nil {
		t.Fatal(err)
	}
	var logs logBuffer
	logger := slog.New(slog.NewTextHandler(&logs, nil))
	auth := staff.New(pool, true, logger)
	const password = "fixture-password-long-enough"
	if err := auth.Create(ctx, "STAFF@example.com", "Test Staff", []byte(password)); err != nil {
		t.Fatal(err)
	}
	river, err := jobs.NewClient(pool, nil, logger)
	if err != nil {
		t.Fatal(err)
	}
	probe, err := river.Insert(ctx, jobs.ProbeArgs{}, nil)
	if err != nil {
		t.Fatal(err)
	}
	ui, err := queueui.Start(ctx, river, logger)
	if err != nil {
		t.Fatal(err)
	}
	router := web.NewRouter(database.Readiness(pool))
	queueui.Mount(router, auth, ui)
	api := auth.Register(router)
	api.PATCH("/fixture-write", func(c *gin.Context) { c.Status(http.StatusNoContent) })
	request := func(method, path, body, csrf string, code int, cookies ...*http.Cookie) *httptest.ResponseRecorder {
		t.Helper()
		w := httptest.NewRecorder()
		r := httptest.NewRequestWithContext(ctx, method, path, strings.NewReader(body))
		r.Header.Set("Content-Type", "application/json")
		if csrf != "" {
			r.Header.Set("X-CSRF-Token", csrf)
		}
		for _, cookie := range cookies {
			r.AddCookie(cookie)
		}
		router.ServeHTTP(w, r)
		if w.Code != code {
			t.Fatalf("%s %s = %d %s, want %d", method, path, w.Code, w.Body, code)
		}
		return w
	}
	csrfFrom := func(w *httptest.ResponseRecorder) string {
		t.Helper()
		var response struct {
			CSRF string `json:"csrf_token"`
		}
		if err := json.Unmarshal(w.Body.Bytes(), &response); err != nil || response.CSRF == "" {
			t.Fatalf("missing CSRF response: %v", err)
		}
		return response.CSRF
	}
	getCookie := func(w *httptest.ResponseRecorder, name string) *http.Cookie {
		t.Helper()
		for _, cookie := range w.Result().Cookies() {
			if cookie.Name == name {
				if !cookie.Secure || !cookie.HttpOnly || cookie.Domain != "" || cookie.Path != "/" || cookie.SameSite != http.SameSiteLaxMode {
					t.Fatalf("incorrect cookie attributes for %s", cookie.Name)
				}
				return cookie
			}
		}
		t.Fatalf("missing %s cookie", name)
		return nil
	}
	sessionName := fixtures.Login.Response.Cookie
	const loginName = "__Host-mp_login_csrf"
	credentials := string(fixtures.Login.Request.JSON)
	request("GET", "/api/v1/session", "", "", http.StatusUnauthorized)
	for _, path := range []string{"/admin/queues", "/admin/queues/", "/admin/queues/api/jobs", "/admin/queues/assets/missing.js"} {
		request("GET", path, "", "", http.StatusUnauthorized)
	}
	request("PROPFIND", "/admin/queues/api/jobs", "", "", http.StatusUnauthorized)
	request("POST", "/api/v1/session", credentials, "", http.StatusForbidden)
	bootstrap := request("GET", "/api/v1/auth/csrf", "", "", http.StatusOK)
	preLogin := getCookie(bootstrap, loginName)
	loginCSRF := csrfFrom(bootstrap)
	login := request(fixtures.Login.Request.Method, fixtures.Login.Request.Path, credentials, loginCSRF, fixtures.Login.Response.Status, preLogin)
	first := getCookie(login, sessionName)
	csrf := csrfFrom(login)
	var loginBody struct{ User staff.User }
	if err := json.Unmarshal(login.Body.Bytes(), &loginBody); err != nil || loginBody.User != fixtures.Login.Response.JSON.User ||
		strings.Contains(login.Body.String(), first.Value) || strings.Contains(login.Body.String(), password) {
		t.Fatal("login did not produce a sanitized staff response")
	}
	var storedSessionHash []byte
	wantHash := sha256.Sum256([]byte(first.Value))
	if err := pool.QueryRow(ctx, "SELECT token_hash FROM staff_session").Scan(&storedSessionHash); err != nil || !bytes.Equal(storedSessionHash, wantHash[:]) {
		t.Fatalf("session was not stored as a digest: %v", err)
	}
	request("GET", "/api/v1/session", "", "", http.StatusOK, first)
	request("GET", "/admin/queues/", "", "", http.StatusOK, first)
	request("HEAD", "/admin/queues/api/jobs", "", "", http.StatusOK, first)
	request("GET", "/admin/queues/api/jobs", "", "", http.StatusOK, first)
	request("POST", "/admin/queues/api/jobs/cancel", `{"job_ids":["1"]}`, csrf, http.StatusMethodNotAllowed, first)
	request("PUT", "/admin/queues/api/queues/default/pause", "", csrf, http.StatusMethodNotAllowed, first)
	for _, path := range []string{"/admin/queues/api/missing", "/admin/queues/assets/missing.js"} {
		missing := request("GET", path, "", "", http.StatusNotFound, first)
		if !strings.HasPrefix(missing.Header().Get("Content-Type"), "application/json") {
			t.Fatal("unmatched queue API or asset did not return JSON")
		}
	}
	job, err := river.JobGet(ctx, probe.Job.ID)
	if err != nil || job.State != rivertype.JobStateAvailable {
		t.Fatalf("queue UI write changed the job: %+v, %v", job, err)
	}
	request("PATCH", "/api/v1/fixture-write", "", "", http.StatusForbidden, first)
	request("PATCH", "/api/v1/fixture-write", "", loginCSRF, http.StatusForbidden, first)
	request("PATCH", "/api/v1/fixture-write", "", csrf, http.StatusNoContent, first)

	secondBootstrap := request("GET", "/api/v1/auth/csrf", "", "", http.StatusOK, first)
	secondLogin := request("POST", "/api/v1/session", credentials, csrfFrom(secondBootstrap), http.StatusOK, first, getCookie(secondBootstrap, loginName))
	second := getCookie(secondLogin, sessionName)
	secondCSRF := csrfFrom(secondLogin)
	if second.Value == first.Value || secondCSRF == csrf {
		t.Fatal("login failed to rotate session and CSRF")
	}
	request("GET", "/api/v1/session", "", "", http.StatusUnauthorized, first)
	if _, err := pool.Exec(ctx, "UPDATE app_user SET is_staff = false"); err != nil {
		t.Fatal(err)
	}
	request("GET", "/api/v1/session", "", "", http.StatusForbidden, second)
	request("GET", "/admin/queues/api/jobs", "", "", http.StatusForbidden, second)
	request("GET", "/admin/queues/assets/missing.js", "", "", http.StatusForbidden, second)
	if _, err := pool.Exec(ctx, "UPDATE app_user SET is_staff = true"); err != nil {
		t.Fatal(err)
	}
	request("DELETE", "/api/v1/session", "", csrf, http.StatusForbidden, second)
	logout := request("DELETE", "/api/v1/session", "", secondCSRF, http.StatusNoContent, second)
	if getCookie(logout, sessionName).MaxAge >= 0 {
		t.Fatal("logout did not clear the session cookie")
	}
	request("GET", "/api/v1/session", "", "", http.StatusUnauthorized, second)
	request("GET", "/admin/queues/api/jobs", "", "", http.StatusUnauthorized, second)
	if strings.Contains(logs.String(), password) || strings.Contains(logs.String(), first.Value) || strings.Contains(logs.String(), second.Value) {
		t.Fatal("authentication secrets appeared in logs")
	}
}

type logBuffer struct {
	mux sync.Mutex
	buf bytes.Buffer
}

func (b *logBuffer) Write(p []byte) (int, error) {
	b.mux.Lock()
	defer b.mux.Unlock()
	return b.buf.Write(p)
}

func (b *logBuffer) String() string {
	b.mux.Lock()
	defer b.mux.Unlock()
	return b.buf.String()
}

func TestStaffThrottleAcrossProcessesAndExpiry(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	pool := newDatabase(t, ctx)
	if err := database.Migrate(ctx, pool); err != nil {
		t.Fatal(err)
	}
	auth := staff.New(pool, false, nil)
	const password = "correct-test-fixture-password"
	if err := auth.Create(ctx, "staff@example.com", "Staff member", []byte(password)); err != nil {
		t.Fatal(err)
	}
	if err := auth.Create(ctx, "STAFF@example.com", "Duplicate", []byte(password)); err == nil {
		t.Fatal("duplicate normalized email was accepted")
	}
	first, second := web.NewRouter(database.Readiness(pool)), web.NewRouter(database.Readiness(pool))
	auth.Register(first)
	staff.New(pool, false, nil).Register(second)
	bootstrap := httptest.NewRecorder()
	first.ServeHTTP(bootstrap, httptest.NewRequestWithContext(ctx, "GET", "/api/v1/auth/csrf", nil))
	cookies := bootstrap.Result().Cookies()
	if bootstrap.Code != http.StatusOK || len(cookies) != 1 || cookies[0].Name != "mp_login_csrf" || cookies[0].Secure {
		t.Fatal("expected loopback development CSRF cookie")
	}
	loginCookie := cookies[0]
	login := func(handler http.Handler, email, credential, fetchSite string, want int) *httptest.ResponseRecorder {
		t.Helper()
		payload, err := json.Marshal(map[string]string{"email": email, "password": credential})
		if err != nil {
			t.Fatal(err)
		}
		req := httptest.NewRequestWithContext(ctx, "POST", "/api/v1/session", bytes.NewReader(payload))
		req.AddCookie(loginCookie)
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("X-CSRF-Token", loginCookie.Value)
		req.Header.Set("X-Forwarded-For", "203.0.113.123")
		if fetchSite != "" {
			req.Header.Set("Sec-Fetch-Site", fetchSite)
		}
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, req)
		if w.Code != want || strings.Contains(w.Body.String(), password) {
			t.Fatalf("sign-in status = %d, want %d", w.Code, want)
		}
		return w
	}
	login(first, "staff@example.com", password, "cross-site", http.StatusForbidden)
	login(first, "not an email", "", "", http.StatusUnprocessableEntity)
	for range 5 {
		login(first, "Staff@Example.com", "incorrect credential", "", http.StatusUnauthorized)
	}
	if got := login(second, "staff@example.com", password, "", http.StatusTooManyRequests).Header().Get("Retry-After"); got != "60" {
		t.Fatalf("missing or invalid Retry-After header: %q", got)
	}
	for range 24 {
		login(second, "Staff@Example.com", password, "", http.StatusTooManyRequests)
	}
	// The same IP can't evade the broader cap by changing accounts.
	login(second, "other@example.com", password, "", http.StatusTooManyRequests)
	if _, err := pool.Exec(ctx, "UPDATE staff_login_attempt SET expires_at = statement_timestamp() - interval '1 second'"); err != nil {
		t.Fatal(err)
	}
	loginResult := login(second, "staff@example.com", password, "", http.StatusOK)
	var expired *http.Cookie
	for _, cookie := range loginResult.Result().Cookies() {
		if cookie.Name == "mp_session" {
			expired = cookie
		}
	}
	if expired == nil {
		t.Fatal("expected new session after throttle expiry")
	}
	if _, err := pool.Exec(ctx, `UPDATE staff_session SET created_at = statement_timestamp() - interval '2 days',
		expires_at = statement_timestamp() - interval '1 day'`); err != nil {
		t.Fatal(err)
	}
	req := httptest.NewRequestWithContext(ctx, "GET", "/api/v1/session", nil)
	req.AddCookie(expired)
	w := httptest.NewRecorder()
	first.ServeHTTP(w, req)
	if w.Code != http.StatusUnauthorized {
		t.Fatalf("expired session returned %d, want unauthorized", w.Code)
	}
}
