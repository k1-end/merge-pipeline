//go:build integration

package integration_test

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"slices"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/k1-end/merge-pipeline/internal/ai"
	"github.com/k1-end/merge-pipeline/internal/gitcatalog"
	"github.com/k1-end/merge-pipeline/internal/gitremote"
	"github.com/k1-end/merge-pipeline/internal/gitsync"
	"github.com/k1-end/merge-pipeline/internal/platform/database"
	"github.com/k1-end/merge-pipeline/internal/platform/database/dbsql"
	"github.com/k1-end/merge-pipeline/internal/platform/jobs"
	"github.com/k1-end/merge-pipeline/internal/platform/secrets"
	"github.com/k1-end/merge-pipeline/internal/platform/web"
	"github.com/k1-end/merge-pipeline/internal/repocache"
	"github.com/k1-end/merge-pipeline/internal/reviews"
	"github.com/k1-end/merge-pipeline/internal/sizelabels"
	"github.com/k1-end/merge-pipeline/internal/staff"
	"github.com/riverqueue/river"
	"github.com/riverqueue/river/riverdriver/riverpgxv5"
	"github.com/riverqueue/river/rivertype"
)

type fixtureRevisionArgs struct {
	RevisionID int64 `json:"revision_id"`
}

func (fixtureRevisionArgs) Kind() string { return "fixture_revision_intent" }

type fixtureRevisionWorker struct {
	river.WorkerDefaults[fixtureRevisionArgs]
	seen chan int64
}

type holdFixtureRetry struct{}

type fixtureReviewRecovery struct{}

func (fixtureReviewRecovery) Kind() string { return "review_recovery" }

type fixtureGitSchedule struct{}

func (fixtureGitSchedule) Kind() string { return "git_sync_schedule" }

func (holdFixtureRetry) NextRetry(*rivertype.JobRow) time.Time { return time.Now().Add(time.Hour) }

func (w fixtureRevisionWorker) Work(ctx context.Context, job *river.Job[fixtureRevisionArgs]) error {
	select {
	case w.seen <- job.Args.RevisionID:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

func TestWebhookIntakeAndPinnedImport(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 50*time.Second)
	defer cancel()
	pool := newDatabase(t, ctx)
	if err := database.Migrate(ctx, pool); err != nil {
		t.Fatal(err)
	}
	// Fail at COMMIT, after the delivery and River job insert both succeeded.
	if _, err := pool.Exec(ctx, `
		CREATE FUNCTION fail_fixture_delivery_commit() RETURNS trigger LANGUAGE plpgsql AS $$
		BEGIN RAISE EXCEPTION 'fixture commit failure'; END $$;
		CREATE CONSTRAINT TRIGGER fail_fixture_delivery_commit
		AFTER INSERT ON git_webhook_deliveries DEFERRABLE INITIALLY DEFERRED
		FOR EACH ROW WHEN (NEW.dedup_key = 'id:commit-failure')
		EXECUTE FUNCTION fail_fixture_delivery_commit();`); err != nil {
		t.Fatal(err)
	}
	const apiToken, hookSecret, aiKey = "fixture-api-token", "fixture-hook-secret", "fixture-ai-key"
	base, head, start := strings.Repeat("a", 40), strings.Repeat("b", 40), strings.Repeat("c", 40)
	var githubClosed, commentDeleted, gapCommentCreated atomic.Bool
	var stateWrites atomic.Int32
	var labelWrites atomic.Int32
	var newLabel, removedLabel atomic.Bool
	var published atomic.Value
	var publicationWrites atomic.Int32
	var headMoved atomic.Bool
	var aiStatus atomic.Int32
	var aiCalls atomic.Int32
	var blockAI atomic.Bool
	aiStarted := make(chan struct{}, 1)
	aiStatus.Store(http.StatusServiceUnavailable)
	upstream := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/anthropic/v1/messages" || r.URL.Path == "/rebound/v1/messages" {
			wantKey := aiKey
			if strings.HasPrefix(r.URL.Path, "/rebound/") {
				wantKey = ""
			}
			if r.Header.Get("x-api-key") != wantKey || r.Header.Get("Authorization") != "" || r.Header.Get("anthropic-version") != "2023-06-01" {
				t.Error("Anthropic credential or version is inconsistent with the configured endpoint")
			}
			var payload struct {
				Model     string                           `json:"model"`
				System    string                           `json:"system"`
				MaxTokens int                              `json:"max_tokens"`
				Messages  []struct{ Role, Content string } `json:"messages"`
			}
			if err := json.NewDecoder(r.Body).Decode(&payload); err != nil || payload.Model != "fixture-anthropic" || payload.MaxTokens != 32 || payload.System != "This is a connection test." ||
				len(payload.Messages) != 1 || payload.Messages[0].Role != "user" || payload.Messages[0].Content != "Reply with a short acknowledgement." {
				t.Error("connection test did not send the expected repository-free request")
			}
			io.WriteString(w, `{"content":[{"type":"text","text":"OK"}],"usage":{"input_tokens":10,"output_tokens":1},"stop_reason":"end_turn"}`)
			return
		}
		if r.URL.Path == "/ai/v1/chat/completions" {
			aiCalls.Add(1)
			if r.Header.Get("Authorization") != "Bearer "+aiKey {
				t.Error("AI provider did not receive its bound credential")
			}
			body, err := io.ReadAll(r.Body)
			if err != nil || !strings.Contains(string(body), "settings.go") || !strings.Contains(string(body), "review-model") {
				t.Error("review did not include the pinned file and configured model")
			}
			if blockAI.Load() {
				aiStarted <- struct{}{}
				<-r.Context().Done()
				return
			}
			if status := int(aiStatus.Load()); status != http.StatusOK {
				http.Error(w, aiKey, status)
				return
			}
			result := fmt.Sprintf(`{"summary":"One finding. %s","findings":[{"file":"settings.go","line":1,"side":"new","type":"bug","severity":"medium","message":"Validate before use."}]}`, aiKey)
			fmt.Fprintf(w, `{"choices":[{"message":{"content":%q}}],"usage":{"prompt_tokens":400,"completion_tokens":120}}`, result)
			return
		}
		if r.Header.Get("Authorization") != "Bearer "+apiToken {
			t.Error("fake Git provider did not receive expected authorization")
		}
		switch r.URL.Path {
		case "/github/api/v3/repos/team/service/labels/size/S":
			io.WriteString(w, `{"name":"size/S"}`)
		case "/github/api/v3/repos/team/service/issues/9/labels":
			if r.Method == http.MethodPost {
				var payload struct{ Labels []string }
				if err := json.NewDecoder(r.Body).Decode(&payload); err != nil || !slices.Equal(payload.Labels, []string{"size/S"}) {
					t.Error("size write did not preserve unrelated labels")
				}
				labelWrites.Add(1)
				newLabel.Store(true)
				io.WriteString(w, `[]`)
			} else {
				names := []map[string]string{{"name": "keep"}}
				if !removedLabel.Load() {
					names = append(names, map[string]string{"name": "size/XL"})
				}
				if newLabel.Load() {
					names = append(names, map[string]string{"name": "size/S"})
				}
				_ = json.NewEncoder(w).Encode(names)
			}
		case "/github/api/v3/repos/team/service/issues/9/labels/size/XL":
			if r.Method != http.MethodDelete || !strings.HasSuffix(r.URL.EscapedPath(), "size%2FXL") {
				t.Error("size label was not removed by exact name")
			}
			labelWrites.Add(1)
			removedLabel.Store(true)
			w.WriteHeader(http.StatusNoContent)
		case "/github/api/v3/repos/team/service/pulls":
			if r.URL.Query().Get("state") == "all" {
				io.WriteString(w, `[{"number":11,"created_at":"2026-05-01T08:00:00Z","updated_at":"2026-05-01T11:00:00Z"},
					{"number":10,"created_at":"2026-05-01T09:05:00Z","closed_at":"2026-05-01T09:20:00Z","updated_at":"2026-05-01T10:30:00Z"},
					{"number":9,"created_at":"2026-05-01T09:00:00Z","updated_at":"2026-05-01T09:30:00Z"}]`)
			} else if githubClosed.Load() {
				io.WriteString(w, `[]`)
			} else {
				io.WriteString(w, `[{"number":12,"created_at":"2026-05-01T09:00:00Z","updated_at":"2026-05-01T09:30:00Z"},{"number":9,"updated_at":"2026-05-01T09:30:00Z"}]`)
			}
		case "/github/api/v3/repos/team/service/pulls/9":
			if r.Method == http.MethodPatch {
				var payload struct{ State string }
				if err := json.NewDecoder(r.Body).Decode(&payload); err != nil || (payload.State != "open" && payload.State != "closed") {
					t.Error("unexpected state mutation payload")
				}
				stateWrites.Add(1)
				githubClosed.Store(payload.State == "closed")
			}
			state := "open"
			if githubClosed.Load() {
				state = "closed"
			}
			remoteHead := head
			if headMoved.Load() {
				remoteHead = start
			}
			fmt.Fprintf(w, `{"id":789,"number":9,"title":"Validate configuration","body":"Adds a check.","state":%q,"changed_files":1,"additions":15,"deletions":1,
				"created_at":"2026-05-01T09:00:00Z","updated_at":"2026-05-01T09:30:00Z","user":{"login":"dev"},
				"html_url":"https://github.example/team/service/pull/9","head":{"sha":%q,"ref":"config-check"},
				"base":{"sha":%q,"ref":"main","repo":{"id":823}}}`, state, remoteHead, base)
		case "/github/api/v3/repos/team/service/pulls/10", "/github/api/v3/repos/team/service/pulls/12":
			number := strings.TrimPrefix(r.URL.Path, "/github/api/v3/repos/team/service/pulls/")
			state := "closed"
			if number == "12" && !githubClosed.Load() {
				state = "open"
			}
			fmt.Fprintf(w, `{"id":99%s,"number":%s,"title":"Missed delivery","state":%q,"changed_files":0,
				"created_at":"2026-05-01T09:05:00Z","updated_at":"2026-05-01T10:30:00Z",
				"head":{"sha":%q,"ref":"topic"},"base":{"sha":%q,"ref":"main","repo":{"id":823}}}`, number, number, state, head, base)
		case "/github/api/v3/repos/team/service/pulls/9/files":
			io.WriteString(w, `[{"filename":"settings.go","status":"modified","patch":"@@ -1 +1 @@\n-old\n+new\n"}]`)
		case "/github/api/v3/repos/team/service/issues/9/comments":
			if commentDeleted.Load() {
				io.WriteString(w, `[]`)
			} else {
				io.WriteString(w, `[{"id":42,"user":{"login":"reviewer"},"body":"Check this value."}]`)
			}
		case "/github/api/v3/repos/team/service/issues/10/comments":
			if gapCommentCreated.Load() {
				io.WriteString(w, `[{"id":43,"user":{"login":"reviewer"},"body":"Discussion changed during handoff."}]`)
			} else {
				io.WriteString(w, `[]`)
			}
		case "/github/api/v3/repos/team/service/pulls/9/comments":
			if r.Method == http.MethodPost {
				var comment struct {
					Body, Path, Side string
					Line             int
					Commit           string `json:"commit_id"`
				}
				if err := json.NewDecoder(r.Body).Decode(&comment); err != nil || comment.Path != "settings.go" || comment.Line != 1 || comment.Side != "RIGHT" || comment.Commit != head || !strings.Contains(comment.Body, "<!-- merge-pipeline: ") {
					t.Error("invalid pinned comment payload")
				}
				publicationWrites.Add(1)
				published.Store(comment.Body)
				io.WriteString(w, `{"id":12345}`)
			} else if body, ok := published.Load().(string); ok {
				fmt.Fprintf(w, `[{"id":12345,"path":"settings.go","line":1,"side":"RIGHT","commit_id":%q,"body":%s}]`, head, mustJSON(body))
			} else {
				io.WriteString(w, `[]`)
			}
		case "/github/api/v3/repos/team/service/pulls/9/reviews",
			"/github/api/v3/repos/team/service/pulls/10/files", "/github/api/v3/repos/team/service/pulls/10/comments", "/github/api/v3/repos/team/service/pulls/10/reviews",
			"/github/api/v3/repos/team/service/pulls/12/files", "/github/api/v3/repos/team/service/pulls/12/comments", "/github/api/v3/repos/team/service/pulls/12/reviews", "/github/api/v3/repos/team/service/issues/12/comments",
			"/self-managed/api/v4/projects/761/merge_requests/27/discussions", "/self-managed/api/v4/projects/761/merge_requests":
			io.WriteString(w, `[]`)
		case "/self-managed/api/v4/projects/761/merge_requests/27":
			fmt.Fprintf(w, `{"id":790,"iid":27,"project_id":761,"target_project_id":761,"title":"Draft change","state":"opened","draft":true,
				"created_at":"2026-05-01T10:00:00Z","updated_at":"2026-05-01T10:05:00Z","author":{"username":"dev"},
				"source_branch":"draft-change","target_branch":"main","diff_refs":{"base_sha":%q,"start_sha":%q,"head_sha":%q}}`, base, start, head)
		case "/self-managed/api/v4/projects/761/merge_requests/27/changes":
			if r.URL.Query().Get("access_raw_diffs") != "true" {
				t.Error("GitLab diff did not request the raw diff")
			}
			fmt.Fprintf(w, `{"overflow":false,"diff_refs":{"base_sha":%q,"start_sha":%q,"head_sha":%q},
				"changes":[{"new_path":"new.go","old_path":"old.go","renamed_file":true,"diff":"@@ -1 +1 @@\n-old\n+new\n"}]}`, base, start, head)
		default:
			t.Errorf("unexpected upstream route %s", r.URL.Path)
			http.NotFound(w, r)
		}
	}))
	defer upstream.Close()
	trustGitFixture(t, upstream)
	box, err := secrets.New(base64.StdEncoding.EncodeToString(make([]byte, 32)))
	if err != nil {
		t.Fatal(err)
	}
	transport, err := gitremote.NewTransport(upstream.URL + "=127.0.0.1/32")
	if err != nil {
		t.Fatal(err)
	}
	queue, err := jobs.NewClient(pool, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	catalog := gitcatalog.New(pool, box, transport)
	providerService := ai.New(pool, box, transport, 10)
	reviewService := reviews.New(pool, providerService, catalog, reviews.PublicationIntent(queue))
	repositoryCache := repocache.New(pool, catalog, t.TempDir())
	sizes := sizelabels.New(pool, catalog)
	var failIntent atomic.Bool
	failIntent.Store(true)
	gitSync := gitsync.New(pool, catalog, func(ctx context.Context, tx pgx.Tx, _ dbsql.GitProject, _ dbsql.GitMergeRequest, revision dbsql.GitRevision) error {
		if _, err := queue.InsertTx(ctx, tx, fixtureRevisionArgs{RevisionID: revision.ID}, nil); err != nil {
			return err
		}
		if failIntent.Swap(false) {
			return errors.New("fixture failure after enqueue")
		}
		return nil
	})
	auth := staff.New(pool, true, nil)
	if err := auth.Create(ctx, "staff@example.com", "Staff", []byte("fixture-password-long-enough")); err != nil {
		t.Fatal(err)
	}
	router := web.NewRouter(database.Readiness(pool))
	api := auth.Register(router)
	catalog.Register(api, queue)
	providerService.Register(api, queue)
	reviewService.Register(api, queue)
	repositoryCache.Register(api, queue)
	sizes.Register(api, queue)
	gitSync.Register(api, queue)
	gitSync.RegisterWebhooks(router, queue)
	serve := func(method, path, body string, headers http.Header, cookies ...*http.Cookie) *httptest.ResponseRecorder {
		r := httptest.NewRequestWithContext(ctx, method, path, strings.NewReader(body))
		for name, values := range headers {
			for _, value := range values {
				r.Header.Add(name, value)
			}
		}
		for _, cookie := range cookies {
			r.AddCookie(cookie)
		}
		w := httptest.NewRecorder()
		router.ServeHTTP(w, r)
		return w
	}
	check := func(response *httptest.ResponseRecorder, want int) *httptest.ResponseRecorder {
		t.Helper()
		if response.Code != want {
			t.Fatalf("HTTP %d, want %d: %s", response.Code, want, response.Body)
		}
		if strings.Contains(response.Body.String(), apiToken) || strings.Contains(response.Body.String(), hookSecret) || strings.Contains(response.Body.String(), aiKey) {
			t.Fatal("HTTP response leaked a credential")
		}
		return response
	}
	bootstrap := check(serve("GET", "/api/v1/auth/csrf", "", nil), http.StatusOK)
	staffHeaders := http.Header{}
	staffHeaders.Set("Content-Type", "application/json")
	staffHeaders.Set("X-CSRF-Token", jsonString(t, bootstrap, "csrf_token"))
	login := check(serve("POST", "/api/v1/session", `{"email":"staff@example.com","password":"fixture-password-long-enough"}`, staffHeaders, bootstrap.Result().Cookies()...), http.StatusOK)
	staffHeaders.Set("X-CSRF-Token", jsonString(t, login, "csrf_token"))
	cookies := login.Result().Cookies()
	createSource := func(kind, baseURL, external, name string) string {
		t.Helper()
		sourceBody := fmt.Sprintf(`{"name":%q,"source_type":%q,"base_url":%q,"access_token":%q,"webhook_secret":%q,"sync_enabled":false}`, kind, kind, baseURL, apiToken, hookSecret)
		sourceID := jsonString(t, check(serve("POST", "/api/v1/sources", sourceBody, staffHeaders, cookies...), http.StatusCreated), "id")
		projectBody := fmt.Sprintf(`{"source_id":%q,"external_id":%q,"name":%q,"full_name":%q}`, sourceID, external, name, name)
		check(serve("POST", "/api/v1/projects", projectBody, staffHeaders, cookies...), http.StatusCreated)
		return "/webhooks/" + kind + "/" + sourceID
	}
	github := createSource("github", upstream.URL+"/github/api/v3", "823", "team/service")
	gitlab := createSource("gitlab", upstream.URL+"/self-managed/api/v4", "761", "team/gitlab")
	fixtures := readWebhookFixtures(t)
	gh := fixtures["github_webhook"].Request
	gl := fixtures["gitlab_webhook"].Request
	ghSign := func(body string, delivery string) http.Header {
		mac := hmac.New(sha256.New, []byte(hookSecret))
		io.WriteString(mac, body)
		header := http.Header{}
		header.Set("X-Hub-Signature-256", "sha256="+hex.EncodeToString(mac.Sum(nil)))
		header.Set("X-Github-Event", gh.Headers["X-GitHub-Event"])
		if delivery != "" {
			header.Set("X-Github-Delivery", delivery)
		}
		return header
	}
	githubBody := string(gh.JSON)
	// The signature covers raw bytes, including insignificant JSON whitespace.
	check(serve("POST", github+"/", githubBody+" ", ghSign(githubBody, "mismatch")), http.StatusUnauthorized)
	check(serve("POST", github, "{", nil), http.StatusUnauthorized)
	check(serve("POST", github, "{", ghSign("{", "invalid")), http.StatusBadRequest)
	check(serve("POST", github, strings.Repeat(" ", (2<<20)+1), nil), http.StatusRequestEntityTooLarge)
	badCommit := check(serve("POST", github, githubBody, ghSign(githubBody, "commit-failure")), http.StatusServiceUnavailable)
	if strings.Contains(badCommit.Body.String(), "job_id") {
		t.Fatal("failed commit acknowledged the job")
	}
	check(serve("GET", "/api/v1/merge-requests/1", "", nil), http.StatusUnauthorized)
	const duplicates = 8
	responses := make(chan *httptest.ResponseRecorder, duplicates)
	for range duplicates {
		go func() { responses <- serve("POST", github+"/", githubBody, ghSign(githubBody, "same-delivery")) }()
	}
	jobID := jsonString(t, check(<-responses, http.StatusAccepted), "job_id")
	for range duplicates - 1 {
		if other := jsonString(t, check(<-responses, http.StatusAccepted), "job_id"); other != jobID {
			t.Fatal("concurrent duplicate booked a second job")
		}
	}
	count := func(query string, want int) {
		t.Helper()
		var got int
		if err := pool.QueryRow(ctx, query).Scan(&got); err != nil || got != want {
			t.Fatalf("%s returned %d, want %d: %v", query, got, want, err)
		}
	}
	count("SELECT count(*) FROM git_webhook_deliveries", 1)
	count("SELECT count(*) FROM river_job", 1)
	workers := jobs.NewWorkers()
	gitSync.RegisterWorkers(workers)
	providerService.RegisterWorkers(workers)
	reviewService.RegisterWorkers(workers)
	repositoryCache.RegisterWorkers(workers)
	sizes.RegisterWorkers(workers)
	seen := make(chan int64, 4)
	river.AddWorker(workers, fixtureRevisionWorker{seen: seen})
	worker, err := river.NewClient(riverpgxv5.New(pool), &river.Config{
		Workers: workers, Queues: map[string]river.QueueConfig{jobs.DefaultQueue: {MaxWorkers: 1}, jobs.SizeQueue: {MaxWorkers: 1}},
		RetryPolicy: holdFixtureRetry{},
	})
	if err != nil {
		t.Fatal(err)
	}
	gitsync.RegisterSchedule(worker)
	events, unsubscribe := worker.Subscribe(river.EventKindJobCompleted, river.EventKindJobCancelled, river.EventKindJobFailed)
	defer unsubscribe()
	if err := worker.Start(ctx); err != nil {
		t.Fatal(err)
	}
	defer func() {
		stop, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		if err := worker.Stop(stop); err != nil {
			t.Errorf("stop importer: %v", err)
		}
	}()
	waitIngest := func(id string, want rivertype.JobState) {
		t.Helper()
		for {
			select {
			case event := <-events:
				if event.Job.Kind != "git_ingest_webhook" {
					continue
				}
				if strconv.FormatInt(event.Job.ID, 10) != id || event.Job.State != want {
					t.Fatalf("ingest job %d state %s, want %s for %s; %v", event.Job.ID, event.Job.State, want, id, event.Job.Errors)
				}
				if strings.Contains(string(event.Job.EncodedArgs), apiToken) || strings.Contains(string(event.Job.EncodedArgs), hookSecret) {
					t.Fatal("ingest job leaked a credential")
				}
				return
			case <-ctx.Done():
				t.Fatalf("waiting for ingest %s: %v", id, ctx.Err())
			}
		}
	}
	waitIngest(jobID, rivertype.JobStateRetryable)
	count("SELECT count(*) FROM git_merge_requests", 0)
	count("SELECT count(*) FROM git_webhook_deliveries WHERE processed_at IS NOT NULL", 0)
	count("SELECT count(*) FROM river_job WHERE kind = 'fixture_revision_intent'", 0)
	retryID, err := strconv.ParseInt(jobID, 10, 64)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := worker.JobRetry(ctx, retryID); err != nil {
		t.Fatal(err)
	}
	waitIngest(jobID, rivertype.JobStateCompleted)
	noID := jsonString(t, check(serve("POST", github, githubBody, ghSign(githubBody, "")), http.StatusAccepted), "job_id")
	if repeated := jsonString(t, check(serve("POST", github+"/", githubBody, ghSign(githubBody, "")), http.StatusAccepted), "job_id"); repeated != noID {
		t.Fatal("same no-ID request queued twice")
	}
	waitIngest(noID, rivertype.JobStateCompleted)
	count("SELECT count(*) FROM git_revisions", 1)
	count("SELECT count(*) FROM river_job WHERE kind = 'fixture_revision_intent'", 1)
	getDetail := func(iid int64) *httptest.ResponseRecorder {
		t.Helper()
		var id int64
		if err := pool.QueryRow(ctx, "SELECT id FROM git_merge_requests WHERE external_iid = $1", iid).Scan(&id); err != nil {
			t.Fatal(err)
		}
		return check(serve("GET", fmt.Sprintf("/api/v1/merge-requests/%d", id), "", staffHeaders, cookies...), http.StatusOK)
	}
	assertJSONFields(t, getDetail(9), `"title":"Validate configuration"`, `"file_path":"settings.go"`, `"state":"opened"`)
	glHeaders := http.Header{}
	glHeaders.Set("X-Gitlab-Event", gl.Headers["X-Gitlab-Event"])
	glHeaders.Set("X-Gitlab-Event-UUID", gl.Headers["X-Gitlab-Event-UUID"])
	glHeaders.Set("X-Gitlab-Token", "invalid")
	check(serve("POST", gitlab, string(gl.JSON), glHeaders), http.StatusUnauthorized)
	glHeaders.Set("X-Gitlab-Token", hookSecret)
	glJob := jsonString(t, check(serve("POST", gitlab+"/", string(gl.JSON), glHeaders), http.StatusAccepted), "job_id")
	waitIngest(glJob, rivertype.JobStateCompleted)
	assertJSONFields(t, getDetail(27), `"external_iid":"27"`, `"state":"draft"`, `"change_type":"renamed"`, `"old_path":"old.go"`)
	count("SELECT count(*) FROM git_webhook_deliveries WHERE processed_at IS NOT NULL", 3)
	count("SELECT count(*) FROM git_revisions WHERE length(start_sha) = 40", 1)
	var observed []int64
	for range 2 {
		select {
		case revision := <-seen:
			observed = append(observed, revision)
		case <-ctx.Done():
			t.Fatal("revision intent did not reach its worker")
		}
	}
	if observed[0] == observed[1] {
		t.Fatal("same revision produced more than one intent")
	}
	assertJSONFields(t, getDetail(9), `"body":"Check this value."`)
	commentDeleted.Store(true)
	commentEvent := `{"repository":{"id":823},"issue":{"number":9,"pull_request":{}}}`
	headers := ghSign(commentEvent, "discussion-deleted")
	headers.Set("X-GitHub-Event", "issue_comment")
	commentJob := jsonString(t, check(serve("POST", github, commentEvent, headers), http.StatusAccepted), "job_id")
	waitIngest(commentJob, rivertype.JobStateCompleted)
	assertJSONFields(t, getDetail(9), `"discussions":[]`)
	count("SELECT count(*) FROM git_discussions WHERE deleted_at IS NOT NULL", 1)
	var projectID int64
	if err := pool.QueryRow(ctx, `SELECT id FROM git_projects WHERE external_id = 823`).Scan(&projectID); err != nil {
		t.Fatal(err)
	}
	pollPath := fmt.Sprintf("/api/v1/projects/%d/sync", projectID)
	check(serve("POST", pollPath, "", nil, cookies...), http.StatusForbidden)
	pollID := jsonString(t, check(serve("POST", pollPath, "", staffHeaders, cookies...), http.StatusAccepted), "job_id")
	for {
		select {
		case event := <-events:
			if strconv.FormatInt(event.Job.ID, 10) != pollID {
				continue
			}
			if event.Job.State != rivertype.JobStateCompleted {
				t.Fatalf("poll job %s: %v", event.Job.State, event.Job.Errors)
			}
		case <-ctx.Done():
			t.Fatal(ctx.Err())
		}
		break
	}
	assertJSONFields(t, getDetail(12), `"title":"Missed delivery"`)
	count("SELECT count(*) FROM git_projects WHERE last_synced_at IS NOT NULL", 1)
	githubClosed.Store(true)
	dry, err := gitSync.Reconcile(ctx, projectID, true)
	if err != nil || len(dry.Projects) != 1 || len(dry.Projects[0].WouldRefresh) != 2 {
		t.Fatalf("dry-run: %+v: %v", dry, err)
	}
	count("SELECT count(*) FROM git_merge_requests WHERE state = 'closed'", 0)
	count("SELECT count(*) FROM git_sync_logs WHERE operation = 'reconcile'", 0)
	result, err := gitSync.Reconcile(ctx, projectID, false)
	if err != nil || result.Projects[0].Updated != 2 {
		t.Fatalf("reconcile: %+v: %v", result, err)
	}
	parseTime := func(value string) time.Time { parsed, _ := time.Parse(time.RFC3339, value); return parsed }
	replay, err := gitSync.Replay(ctx, parseTime("2026-05-01T09:01:00Z"), parseTime("2026-05-01T10:00:00Z"))
	if err != nil || replay.Failed != 0 {
		t.Fatalf("replay: %+v: %v", replay, err)
	}
	assertJSONFields(t, getDetail(10), `"state":"closed"`)
	count("SELECT count(*) FROM git_merge_requests WHERE external_iid = 11", 0)
	assertJSONFields(t, check(serve("GET", "/api/v1/sync-logs", "", staffHeaders, cookies...), http.StatusOK), `"operation":"replay"`, `"status":"completed"`)
	// A discussion-only change can arrive after all-state replay picked up the
	// closed request. Redelivery must update it while the write fence is closed.
	gapCommentCreated.Store(true)
	gapEvent := `{"repository":{"id":823},"issue":{"number":10,"pull_request":{}}}`
	gapHeaders := ghSign(gapEvent, "handoff-discussion")
	gapHeaders.Set("X-GitHub-Event", "issue_comment")
	gapJob := jsonString(t, check(serve("POST", github, gapEvent, gapHeaders), http.StatusAccepted), "job_id")
	waitIngest(gapJob, rivertype.JobStateCompleted)
	assertJSONFields(t, getDetail(10), `"state":"closed"`, `"body":"Discussion changed during handoff."`)
	count("SELECT count(*) FROM git_webhook_deliveries WHERE dedup_key = 'id:handoff-discussion'", 1)
	if stateWrites.Load() != 0 || publicationWrites.Load() != 0 || labelWrites.Load() != 0 {
		t.Fatal("handoff replay and redelivery must not write upstream")
	}
	schedule, err := worker.Insert(ctx, fixtureGitSchedule{}, nil)
	if err != nil {
		t.Fatal(err)
	}
	waitForEvent(t, ctx, events, schedule.Job.ID, rivertype.JobStateCompleted)
	count("SELECT count(*) FROM git_sync_checkpoints", 3)
	count("SELECT count(*) FROM river_job WHERE kind = 'git_sync_project' AND args->>'automatic' = 'true'", 0)
	if _, err := pool.Exec(ctx, `UPDATE git_webhook_deliveries SET processed_at = now() - interval '31 days' WHERE dedup_key = 'id:discussion-deleted'`); err != nil {
		t.Fatal(err)
	}
	if deleted, err := gitSync.Prune(ctx); err != nil || deleted != 1 {
		t.Fatalf("prune: %d: %v", deleted, err)
	}
	providerBody := fmt.Sprintf(`{"name":"Fixture AI","provider_type":"openai","api_base_url":%q,"api_key":%q,"model_name":"review-model","input_cost_per_million":10,"output_cost_per_million":10}`, upstream.URL+"/ai/v1", aiKey)
	provider := check(serve("POST", "/api/v1/providers", providerBody, staffHeaders, cookies...), http.StatusCreated)
	providerID := jsonString(t, provider, "id")
	assertJSONFields(t, provider, `"has_api_key":true`)
	projectPath := fmt.Sprintf("/api/v1/projects/%d", projectID)
	project := check(serve("PATCH", projectPath, fmt.Sprintf(`{"ai_provider_id":%q}`, providerID), staffHeaders, cookies...), http.StatusOK)
	assertJSONFields(t, project, `"provider":"Fixture AI"`)
	requestID := jsonString(t, getDetail(9), "id")
	reviewPath := "/api/v1/merge-requests/" + requestID + "/review"
	check(serve("POST", reviewPath, "", nil, cookies...), http.StatusForbidden)
	reserve := func() (int64, string) {
		accepted := check(serve("POST", reviewPath, "", staffHeaders, cookies...), http.StatusAccepted)
		id, err := strconv.ParseInt(jsonString(t, accepted, "job_id"), 10, 64)
		if err != nil {
			t.Fatal(err)
		}
		return id, "/api/v1/reviews/" + jsonString(t, accepted, "review_id")
	}
	waitReview := func(id int64, state rivertype.JobState) {
		t.Helper()
		for {
			select {
			case event := <-events:
				if event.Job.ID != id {
					continue
				}
				if event.Job.State != state || strings.Contains(fmt.Sprint(event.Job.Errors), aiKey) || strings.Contains(string(event.Job.EncodedArgs), aiKey) {
					t.Fatalf("unexpected review job: %d %s %v", id, event.Job.State, event.Job.Errors)
				}
				return
			case <-ctx.Done():
				t.Fatal(ctx.Err())
			}
		}
	}
	actionID, detailPath := reserve()
	completedPath := detailPath
	check(serve("POST", reviewPath, "", staffHeaders, cookies...), http.StatusConflict)
	waitReview(actionID, rivertype.JobStateRetryable)
	count("SELECT count(*) FROM git_review_findings", 0)
	aiStatus.Store(http.StatusOK)
	if _, err := worker.JobRetry(ctx, actionID); err != nil {
		t.Fatal(err)
	}
	waitReview(actionID, rivertype.JobStateCompleted)
	assertJSONFields(t, check(serve("GET", detailPath, "", staffHeaders, cookies...), http.StatusOK), `"status":"completed"`, `"input_tokens":400`, `"cost_usd":0.0052`, `"file_path":"settings.go"`, `"summary":"One finding. [redacted]"`)
	logs := check(serve("GET", detailPath+"/execution-log", "", staffHeaders, cookies...), http.StatusOK)
	assertJSONFields(t, logs, `AI provider returned HTTP 503.`, `Review completed.`)
	if strings.Index(logs.Body.String(), "AI provider returned HTTP 503.") > strings.Index(logs.Body.String(), "Review completed.") {
		t.Fatal("logs out of order")
	}
	aiStatus.Store(http.StatusUnauthorized)
	actionID, detailPath = reserve()
	waitReview(actionID, rivertype.JobStateCancelled)
	assertJSONFields(t, check(serve("GET", detailPath, "", staffHeaders, cookies...), http.StatusOK), `"status":"failed"`, `AI provider returned HTTP 401.`)
	aiStatus.Store(http.StatusServiceUnavailable)
	actionID, detailPath = reserve()
	for range 2 {
		waitReview(actionID, rivertype.JobStateRetryable)
		if _, err := worker.JobRetry(ctx, actionID); err != nil {
			t.Fatal(err)
		}
	}
	waitReview(actionID, rivertype.JobStateDiscarded)
	assertJSONFields(t, check(serve("GET", detailPath, "", staffHeaders, cookies...), http.StatusOK), `"status":"failed"`, `AI provider returned HTTP 503.`)
	aiStatus.Store(http.StatusOK)
	blockAI.Store(true)
	rerun := check(serve("POST", detailPath+"/rerun", "", staffHeaders, cookies...), http.StatusAccepted)
	runID := jsonString(t, rerun, "job_id")
	runPath := "/api/v1/jobs/" + runID
	select {
	case <-aiStarted:
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
	assertJSONFields(t, check(serve("GET", runPath, "", staffHeaders, cookies...), http.StatusOK), `"state":"running"`, `"cancellable":true`)
	check(serve("POST", runPath+"/cancel", "", nil, cookies...), http.StatusForbidden)
	assertJSONFields(t, check(serve("POST", runPath+"/cancel", "", staffHeaders, cookies...), http.StatusOK), `"state":"cancelled"`)
	cancelledID, _ := strconv.ParseInt(runID, 10, 64)
	waitReview(cancelledID, rivertype.JobStateCancelled)
	blockAI.Store(false)
	count("SELECT count(*) FROM git_reviews WHERE status = 'cancelled'", 1)
	count("SELECT count(*) FROM git_review_findings", 1)
	assertJSONFields(t, getDetail(9), `"reviews":[{`, `"status":"cancelled"`)
	assertJSONFields(t, check(serve("GET", "/api/v1/dashboard", "", staffHeaders, cookies...), http.StatusOK), `"unresolved":1`)
	check(serve("GET", "/api/v1/jobs", "", staffHeaders, cookies...), http.StatusOK)
	check(serve("GET", "/api/v1/reviews", "", staffHeaders, cookies...), http.StatusOK)
	filters := "?status=closed&author=dev&name=configuration&review_status=cancelled"
	assertJSONFields(t, check(serve("GET", "/api/v1/merge-requests"+filters, "", staffHeaders, cookies...), http.StatusOK), `"total":1`, `"title":"Validate configuration"`)
	batch := check(serve("POST", "/api/v1/merge-requests/review-filtered", `{"status":"closed","author":"dev","name":"configuration","review_status":"cancelled"}`, staffHeaders, cookies...), http.StatusAccepted)
	batchID, _ := strconv.ParseInt(jsonString(t, batch, "job_id"), 10, 64)
	waitReview(batchID, rivertype.JobStateCompleted)
	var batchReviewJob int64
	if err := pool.QueryRow(ctx, `SELECT job_id FROM git_reviews ORDER BY id DESC LIMIT 1`).Scan(&batchReviewJob); err != nil {
		t.Fatal(err)
	}
	waitReview(batchReviewJob, rivertype.JobStateCompleted)
	count("SELECT count(*) FROM git_reviews WHERE status = 'completed'", 2)
	count("SELECT count(*) FROM git_review_batches", 0)
	if _, err := pool.Exec(ctx, `UPDATE git_reviews SET status='running', completed_at=NULL WHERE job_id=$1`, batchReviewJob); err != nil {
		t.Fatal(err)
	}
	recovery, err := worker.Insert(ctx, fixtureReviewRecovery{}, nil)
	if err != nil {
		t.Fatal(err)
	}
	waitReview(recovery.Job.ID, rivertype.JobStateCompleted)
	count("SELECT count(*) FROM git_reviews WHERE error_message = 'Review job ended without a result.'", 1)
	count("SELECT count(*) FROM git_reviews WHERE status IN ('running','queued')", 0)
	if _, err := pool.Exec(ctx, `UPDATE git_merge_requests SET state='draft' WHERE project_id=$1 AND external_iid=9`, projectID); err != nil {
		t.Fatal(err)
	}
	check(serve("PATCH", projectPath, `{"auto_review_enabled":true}`, staffHeaders, cookies...), http.StatusOK)
	intent := reviews.AutomaticIntent(queue)
	enqueueIntent := func(stale bool) {
		t.Helper()
		err := pgx.BeginFunc(ctx, pool, func(tx pgx.Tx) error {
			q := dbsql.New(tx)
			id, _ := strconv.ParseInt(requestID, 10, 64)
			request, err := q.LockGitMergeRequest(ctx, id)
			if err != nil {
				return err
			}
			project, err := q.GetGitProject(ctx, projectID)
			if err != nil {
				return err
			}
			revision, err := q.GetGitRevision(ctx, request.CurrentRevisionID.Int64)
			if err != nil {
				return err
			}
			if stale {
				revision.ID++
			}
			return intent(ctx, tx, project.GitProject, request, revision)
		})
		if err != nil {
			t.Fatal(err)
		}
	}
	enqueueIntent(false)
	count("SELECT count(*) FROM river_job WHERE kind = 'review_automatic'", 0)
	check(serve("PATCH", projectPath, `{"review_on_draft":true}`, staffHeaders, cookies...), http.StatusOK)
	autoJobID := func() int64 {
		t.Helper()
		var id int64
		if err := pool.QueryRow(ctx, `SELECT max(id) FROM river_job WHERE kind = 'review_automatic'`).Scan(&id); err != nil {
			t.Fatal(err)
		}
		return id
	}
	calls := aiCalls.Load()
	enqueueIntent(true)
	waitReview(autoJobID(), rivertype.JobStateCompleted)
	count("SELECT count(*) FROM git_reviews WHERE automatic", 0)
	if aiCalls.Load() != calls {
		t.Fatal("stale revision called the provider")
	}
	enqueueIntent(false)
	waitReview(autoJobID(), rivertype.JobStateCompleted)
	var autoReviewJob int64
	if err := pool.QueryRow(ctx, `SELECT job_id FROM git_reviews WHERE automatic`).Scan(&autoReviewJob); err != nil {
		t.Fatal(err)
	}
	waitReview(autoReviewJob, rivertype.JobStateCompleted)
	enqueueIntent(false)
	waitReview(autoJobID(), rivertype.JobStateCompleted)
	count("SELECT count(*) FROM git_reviews WHERE automatic AND status = 'completed'", 1)
	if aiCalls.Load() != calls+1 {
		t.Fatal("automatic review did not run exactly once")
	}
	assertJSONFields(t, check(serve("GET", "/api/v1/providers/options", "", staffHeaders, cookies...), http.StatusOK), `"anthropic"`, `"ollama"`, `"vllm"`, `"custom"`)
	body := fmt.Sprintf(`{"name":"Fixture Anthropic","provider_type":"anthropic","api_base_url":%q,"api_key":%q,"model_name":"fixture-anthropic"}`, upstream.URL+"/anthropic/v1", aiKey)
	selected := check(serve("POST", "/api/v1/providers", body, staffHeaders, cookies...), http.StatusCreated)
	providerPath := "/api/v1/providers/" + jsonString(t, selected, "id")
	testProvider := func() {
		t.Helper()
		accepted := check(serve("POST", providerPath+"/test", "", staffHeaders, cookies...), http.StatusAccepted)
		id := jsonString(t, accepted, "job_id")
		numericID, _ := strconv.ParseInt(id, 10, 64)
		waitReview(numericID, rivertype.JobStateCompleted)
		assertJSONFields(t, check(serve("GET", providerPath, "", staffHeaders, cookies...), http.StatusOK), `"last_test":{`, `"status":"completed"`)
		assertJSONFields(t, check(serve("GET", "/api/v1/jobs/"+id, "", staffHeaders, cookies...), http.StatusOK), `"kind":"ai_provider_test"`, `"cancellable":false`)
	}
	testProvider()
	assertJSONFields(t, check(serve("PATCH", providerPath, fmt.Sprintf(`{"api_base_url":%q}`, upstream.URL+"/rebound/v1"), staffHeaders, cookies...), http.StatusOK), `"has_api_key":false`, `"last_test":null`)
	testProvider()
	updated := check(serve("PATCH", projectPath, fmt.Sprintf(`{"clone_url":%q}`, upstream.URL+"/wrong/path.git"), staffHeaders, cookies...), http.StatusOK)
	assertJSONFields(t, updated, `"cache_status":"missing"`)
	cachePath := projectPath + "/clone-cache"
	check(serve("POST", cachePath, "", nil, cookies...), http.StatusForbidden)
	cache := check(serve("POST", cachePath, "", staffHeaders, cookies...), http.StatusAccepted)
	cacheID, _ := strconv.ParseInt(jsonString(t, cache, "job_id"), 10, 64)
	waitReview(cacheID, rivertype.JobStateCancelled)
	assertJSONFields(t, check(serve("GET", projectPath, "", staffHeaders, cookies...), http.StatusOK), `"cache_status":"failed"`, `Clone URL must match the configured Git host and repository.`)
	statePath := "/api/v1/merge-requests/" + requestID + "/state"
	check(serve("POST", statePath, `{"action":"reopen"}`, nil, cookies...), http.StatusForbidden)
	assertJSONFields(t, check(serve("POST", statePath, `{"action":"reopen"}`, staffHeaders, cookies...), http.StatusConflict), `"code":"upstream_writes_fenced"`)
	q := dbsql.New(pool)
	for _, enabled := range []bool{true, false, true} {
		if err := q.SetUpstreamWriteFence(ctx, enabled); err != nil {
			t.Fatal(err)
		}
	}
	err = pgx.BeginFunc(ctx, pool, func(tx pgx.Tx) error {
		return database.GuardUpstreamWrite(tx, 2)(ctx, func() error {
			t.Error("a stale write epoch survived a close and reopen")
			return nil
		})
	})
	if !errors.Is(err, database.ErrWriteFenceClosed) || stateWrites.Load() != 0 {
		t.Fatalf("write fence: %v, remote writes: %d", err, stateWrites.Load())
	}
	if _, err := pool.Exec(ctx, `UPDATE git_merge_requests SET state='closed' WHERE project_id=$1 AND external_iid=9`, projectID); err != nil {
		t.Fatal(err)
	}
	state := check(serve("POST", statePath, `{"action":"reopen"}`, staffHeaders, cookies...), http.StatusAccepted)
	stateID, _ := strconv.ParseInt(jsonString(t, state, "job_id"), 10, 64)
	waitReview(stateID, rivertype.JobStateCompleted)
	assertJSONFields(t, check(serve("GET", "/api/v1/merge-requests/"+requestID, "", staffHeaders, cookies...), http.StatusOK), `"state":"opened"`)
	if stateWrites.Load() != 1 {
		t.Fatalf("expected a single remote state mutation, got %d", stateWrites.Load())
	}
	if err := q.SetUpstreamWriteFence(ctx, false); err != nil {
		t.Fatal(err)
	}
	assertJSONFields(t, check(serve("POST", completedPath+"/comments", "", staffHeaders, cookies...), http.StatusConflict), `"code":"upstream_writes_fenced"`)
	var finding int64
	if err := pool.QueryRow(ctx, `SELECT min(id) FROM git_review_findings`).Scan(&finding); err != nil {
		t.Fatal(err)
	}
	resolutionPath := completedPath + "/findings/" + strconv.FormatInt(finding, 10) + "/resolution"
	assertJSONFields(t, check(serve("PATCH", resolutionPath, `{"resolved":true}`, staffHeaders, cookies...), http.StatusOK), `"resolved":true`)
	if publicationWrites.Load() != 0 {
		t.Fatal("local resolution or fenced publication wrote upstream")
	}
	if err := q.SetUpstreamWriteFence(ctx, true); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `
		CREATE FUNCTION fail_fixture_publication() RETURNS trigger LANGUAGE plpgsql AS $$
		BEGIN RAISE EXCEPTION 'fixture commit failure'; END $$;
		CREATE CONSTRAINT TRIGGER fail_fixture_publication AFTER UPDATE ON git_review_findings DEFERRABLE INITIALLY DEFERRED
		FOR EACH ROW WHEN (NEW.publication_status = 'posted') EXECUTE FUNCTION fail_fixture_publication();`); err != nil {
		t.Fatal(err)
	}
	queuePublication := func(path string) int64 {
		response := check(serve("POST", path, "", staffHeaders, cookies...), http.StatusAccepted)
		id, _ := strconv.ParseInt(jsonString(t, response, "job_id"), 10, 64)
		return id
	}
	pubID := queuePublication(completedPath + "/comments")
	waitReview(pubID, rivertype.JobStateRetryable)
	count(`SELECT count(*) FROM git_review_findings WHERE publication_status='posted'`, 0)
	if _, err := pool.Exec(ctx, `DROP TRIGGER fail_fixture_publication ON git_review_findings`); err != nil {
		t.Fatal(err)
	}
	if _, err := worker.JobRetry(ctx, pubID); err != nil {
		t.Fatal(err)
	}
	waitReview(pubID, rivertype.JobStateCompleted)
	assertJSONFields(t, check(serve("GET", completedPath, "", staffHeaders, cookies...), http.StatusOK), `"publication_status":"posted"`, `"fallback":false`, `"resolved":true`)
	if publicationWrites.Load() != 1 {
		t.Fatalf("recovery duplicated a remote comment: %d", publicationWrites.Load())
	}
	check(serve("PATCH", projectPath, `{"auto_post_comments_enabled":true}`, staffHeaders, cookies...), http.StatusOK)
	if _, err := pool.Exec(ctx, `
		CREATE FUNCTION fail_fixture_publication_intent() RETURNS trigger LANGUAGE plpgsql AS $$
		BEGIN RAISE EXCEPTION 'fixture intent commit failure'; END $$;
		CREATE CONSTRAINT TRIGGER fail_fixture_publication_intent AFTER INSERT ON river_job DEFERRABLE INITIALLY DEFERRED
		FOR EACH ROW WHEN (NEW.kind = 'review_publish') EXECUTE FUNCTION fail_fixture_publication_intent();`); err != nil {
		t.Fatal(err)
	}
	autoPublishReview, _ := reserve()
	waitReview(autoPublishReview, rivertype.JobStateRetryable)
	count(fmt.Sprintf(`SELECT count(*) FROM git_reviews WHERE job_id=%d AND status='completed'`, autoPublishReview), 0)
	count(`SELECT count(*) FROM river_job WHERE kind='review_publish'`, 1)
	if _, err := pool.Exec(ctx, `DROP TRIGGER fail_fixture_publication_intent ON river_job`); err != nil {
		t.Fatal(err)
	}
	headMoved.Store(true)
	if _, err := worker.JobRetry(ctx, autoPublishReview); err != nil {
		t.Fatal(err)
	}
	waitReview(autoPublishReview, rivertype.JobStateCompleted)
	var automaticPublicationID int64
	if err := pool.QueryRow(ctx, `SELECT max(id) FROM river_job WHERE kind='review_publish'`).Scan(&automaticPublicationID); err != nil {
		t.Fatal(err)
	}
	waitReview(automaticPublicationID, rivertype.JobStateCompleted)
	latestPub := queuePublication("/api/v1/merge-requests/" + requestID + "/comments")
	waitReview(latestPub, rivertype.JobStateCompleted)
	count(`SELECT count(*) FROM git_review_findings WHERE publication_status='blocked' AND publication_error LIKE 'The reviewed diff is stale%'`, 1)
	if publicationWrites.Load() != 1 {
		t.Fatal("publication wrote to a moved revision")
	}
	headMoved.Store(false)
	blockAI.Store(true)
	longReview, _ := reserve()
	select {
	case <-aiStarted:
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
	if err := q.SetUpstreamWriteFence(ctx, false); err != nil {
		t.Fatal(err)
	}
	const relabel = "/api/v1/size-labels/relabel"
	assertJSONFields(t, check(serve("POST", relabel, "", staffHeaders, cookies...), http.StatusConflict), `"code":"upstream_writes_fenced"`)
	if err := q.SetUpstreamWriteFence(ctx, true); err != nil {
		t.Fatal(err)
	}
	if err := worker.QueuePause(ctx, jobs.SizeQueue, nil); err != nil {
		t.Fatal(err)
	}
	staleSize := queuePublication(relabel)
	assertJSONFields(t, check(serve("PATCH", "/api/v1/size-labels", `{"xs_max":11}`, staffHeaders, cookies...), http.StatusOK), `"revision":"2"`)
	if err := worker.QueueResume(ctx, jobs.SizeQueue, nil); err != nil {
		t.Fatal(err)
	}
	var sizeBackfill int64
	if err := pool.QueryRow(ctx, `SELECT max(id) FROM river_job WHERE kind='size_backfill'`).Scan(&sizeBackfill); err != nil {
		t.Fatal(err)
	}
	waitReview(staleSize, rivertype.JobStateCompleted)
	waitReview(sizeBackfill, rivertype.JobStateCompleted)
	var labelID int64
	if err := pool.QueryRow(ctx, `SELECT id FROM river_job WHERE kind='size_label' AND args->>'merge_request_id'=$1`, requestID).Scan(&labelID); err != nil {
		t.Fatal(err)
	}
	waitReview(labelID, rivertype.JobStateCompleted)
	count(`SELECT count(*) FROM river_job WHERE kind='size_label' AND args->>'policy_revision'='1'`, 0)
	assertJSONFields(t, getDetail(9), `"size":"size/S"`)
	if labelWrites.Load() != 2 || !removedLabel.Load() {
		t.Fatal("size label was not replaced while the review was running")
	}
	check(serve("POST", fmt.Sprintf("/api/v1/jobs/%d/cancel", longReview), "", staffHeaders, cookies...), http.StatusOK)
	waitReview(longReview, rivertype.JobStateCancelled)
}

func mustJSON(value string) []byte {
	data, _ := json.Marshal(value)
	return data
}

func waitForEvent(t *testing.T, ctx context.Context, events <-chan *river.Event, id int64, state rivertype.JobState) {
	t.Helper()
	for {
		select {
		case event := <-events:
			if event.Job.ID == id {
				if event.Job.State != state {
					t.Fatalf("unexpected job state: %d %s %v", id, event.Job.State, event.Job.Errors)
				}
				return
			}
		case <-ctx.Done():
			t.Fatal(ctx.Err())
		}
	}
}

type webhookFixture struct {
	Request struct {
		Headers map[string]string
		JSON    json.RawMessage
	}
}

func readWebhookFixtures(t *testing.T) map[string]webhookFixture {
	t.Helper()
	data, err := os.ReadFile("../../../docs/api/v1/fixtures.json")
	if err != nil {
		t.Fatal(err)
	}
	var fixtures map[string]webhookFixture
	if err := json.Unmarshal(data, &fixtures); err != nil {
		t.Fatal(err)
	}
	return fixtures
}
